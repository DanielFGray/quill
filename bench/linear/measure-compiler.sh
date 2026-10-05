#!/usr/bin/env bash
# Measurement A from the brief: three alternating runs of the self-hosted
# compiler test in each tree, each run's wall time and the load average beside
# it. Alternating means neither tree owns a quiet period.
set -uo pipefail

log=${1:?pass the results file}
: > "$log"
for round in 1 2 3; do
  for tree in /tmp/quill-rest-head /home/dan/build/quill; do
    label=HEAD
    [ "$tree" = /home/dan/build/quill ] && label=AFTER
    load=$(cut -d' ' -f1-3 /proc/loadavg)
    start=$(date +%s.%N)
    (cd "$tree" && GOCACHE=/tmp/quill-go-cache ./script/safe-go-test.sh ./program/ -run 'Compiler|Types' -count=1 > "$log.$label.$round.txt" 2>&1)
    status=$?
    end=$(date +%s.%N)
    elapsed=$(awk -v a="$start" -v b="$end" 'BEGIN { printf "%.1f", b - a }')
    printf 'round=%s tree=%s seconds=%s load=%s exit=%s\n' "$round" "$label" "$elapsed" "$load" "$status" >> "$log"
  done
done
cat "$log"