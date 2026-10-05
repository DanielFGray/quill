#!/usr/bin/env bash
# Reduce the interleaved bench log to one median per (size, mode, tree), plus
# the count of failed trials. A trial that failed, aborted or timed out prints no
# number, so it is counted separately and never folded into a median.
set -euo pipefail
file=${1:?pass the results file}
awk '
  function median(n,   a, i, k, tmp) {
    if (n == 0) return "-"
    for (i = 2; i <= n; i++) { tmp = a[i]; k = i - 1; while (k >= 1 && a[k] > tmp) { a[k+1] = a[k]; k-- } a[k+1] = tmp }
    return a[int((n + 1) / 2)]
  }
  /^size=/ {
    line = $0; sub(/^size=/, "", line); split(line, f, " ")
    size = f[1]; mode = f[2]; sub(/^mode=/, "", mode)
    next
  }
  /load average:/ { load = $NF; next }
  /^HEAD |^AFTER / {
    tree = ($1 == "HEAD") ? "HEAD" : "AFTER"
    value = $2
    key = size " " mode " " tree
    if (value ~ /^[0-9.]+$/) { ok[key]++; samples[key] = samples[key] " " value }
    else { failed[key]++ }
    loads[size " " mode] = load
    next
  }
  END {
    for (key in loads) {
      split(key, parts, " ")
      size = parts[1]; mode = parts[2]
      hk = size " " mode " HEAD"
      ak = size " " mode " AFTER"
      hn = ok[hk] + 0; an = ok[ak] + 0
      nh = (hn > 0) ? split(samples[hk], arrH, " ") : 0
      na = (an > 0) ? split(samples[ak], arrA, " ") : 0
      printf "%7s %-7s HEAD=%-10s (%2d ok, %2d failed)   AFTER=%-10s (%2d ok, %2d failed)   load=%s\n",
        size, mode, median(nh, arrH), hn, failed[hk] + 0, median(na, arrA), an, failed[ak] + 0, loads[size " " mode]
    }
  }
' "$file" | sort -k1,1n -k2,2