#!/usr/bin/env bash
# Holds every case to the status its first line declares, in both languages.
#
#   // scoped-reads: rejects <substring>   (Gleam; Quill writes `--`)
#   // scoped-reads-errors: <n>            (Gleam rejects cases: the error count)
#   // scoped-reads: compiles
#   // scoped-reads: not-caught <finding>
#
# A rejects case must fail with exactly <n> errors, each containing <substring>.
# A compiles case must check with no error and no warning. A not-caught case
# must check too, so a language change that starts catching it fails here.
#
# Gleam: the base project (src/) must check clean; then each cases/<name>.gleam
# is checked alone, as src/under_test.gleam beside a copy of the base modules
# and of cases/helpers/. Then forge/forge_run.gleam runs, and must print the
# lines at its end.
# Quill: each case of program/scoped_reads/ and each quill-probes/ file with a
# declaration is checked in a copy of program/scoped_reads/ and quill-probes/.
# The Go test TestScopedReads owns the Quill case error counts; this script
# checks the declaration and the substring.
#
# Usage: spike/scoped-reads-gleam/check.sh [gleam binary]
# Needs: the Go toolchain (to build quill) and gleam with erl on PATH.
set -uo pipefail
here=$(cd "$(dirname "$0")" && pwd)
repo=$(cd "$here/../.." && pwd)
gleam=${1:-gleam}
work=$(mktemp -d)
trap 'command rm -rf "${work:?}"' EXIT
failed=0

report() { # lang name declared verdict errors warnings detail
  printf '%-6s %-34s %-10s %-4s errors=%-2s warnings=%-2s %s\n' "$@"
  [ "$4" = ok ] || failed=1
}

# declared <file> <comment>: prints "kind<TAB>rest" from the first line.
declared() {
  head -1 "$1" | sed -E "s#^$2 scoped-reads: ([a-z-]+) ?(.*)\$#\1\t\2#"
}

# judge kind substring want_errors code errors warnings blocks_file -> ok|FAIL
judge() {
  local kind=$1 sub=$2 want=$3 code=$4 errors=$5 warnings=$6 blocks=$7
  case $kind in
    compiles) [ "$code" -eq 0 ] && [ "$errors" -eq 0 ] && [ "$warnings" -eq 0 ] ;;
    not-caught) [ "$code" -eq 0 ] && [ "$errors" -eq 0 ] ;;
    rejects)
      [ "$code" -ne 0 ] && [ "$errors" -gt 0 ] &&
        { [ -z "$want" ] || [ "$errors" -eq "$want" ]; } &&
        [ "$(grep -cF -- "$sub" "$blocks")" -eq "$errors" ] ;;
    *) false ;;
  esac && echo ok || echo FAIL
}

# --- Gleam -----------------------------------------------------------------
base="$work/gleam-base"
mkdir -p "$base"
command cp -r "$here/gleam.toml" "$here/manifest.toml" "$here/src" "$base/"
out=$(cd "$base" && "$gleam" check 2>&1); code=$?
errors=$(grep -c '^error' <<<"$out"); warnings=$(grep -c '^warning' <<<"$out")
if [ "$code" -eq 0 ] && [ "$warnings" -eq 0 ]; then v=ok; else v=FAIL; fi
report gleam base compiles "$v" "$errors" "$warnings" ""
# The helper modules that cross-module cases import sit beside every case.
command cp -r "$here/cases/helpers" "$base/src/helpers"

for file in "$here"/cases/*.gleam; do
  name=$(basename "$file" .gleam)
  IFS=$'\t' read -r kind sub < <(declared "$file" '//')
  want=$(sed -nE '2s#^// scoped-reads-errors: ([0-9]+)$#\1#p' "$file")
  [ "$kind" = rejects ] && [ -z "$want" ] && { echo "$name: rejects needs a scoped-reads-errors line" >&2; failed=1; }
  # One project for every case, with only this case beside the base modules,
  # so Gleam's incremental build recompiles only the case.
  dir=$base
  command rm -f "${dir:?}/src/under_test.gleam" "${dir:?}/blocks"
  command cp "$file" "$dir/src/under_test.gleam"
  out=$(cd "$dir" && "$gleam" check 2>&1); code=$?
  # One block per diagnostic, joined onto one line, so a substring that sits on
  # the block's "Found type" line still belongs to its own error.
  awk '/^(error|warning)/ { if (b) print b; b = $0; next } { b = b " " $0 } END { if (b) print b }' \
    <<<"$out" | grep '^error' >"$dir/blocks"
  errors=$(grep -c '^error' <<<"$out"); warnings=$(grep -c '^warning' <<<"$out")
  title=$(grep -m1 '^error' <<<"$out" | sed 's/^error: //')
  report gleam "$name" "$kind" "$(judge "$kind" "$sub" "$want" "$code" "$errors" "$warnings" "$dir/blocks")" \
    "$errors" "$warnings" "$title"
done

# The forgeries run: forge/forge_run.gleam ends with the lines it must print.
command rm -f "${base:?}/src/under_test.gleam"
command cp "$here/forge/forge_run.gleam" "$base/src/under_test.gleam"
out=$(cd "$base" && "$gleam" run -m under_test 2>&1); code=$?
expected=$(sed -n '/^\/\/ Expected:$/,$p' "$here/forge/forge_run.gleam" | tail -n +2 | sed 's#^// ##')
got=$(tail -n "$(wc -l <<<"$expected")" <<<"$out")
if [ "$code" -eq 0 ] && [ "$got" = "$expected" ]; then v=ok; else v=FAIL; fi
report gleam forge_run runs "$v" - - "$(paste -sd ';' <<<"$got")"

# --- Quill -----------------------------------------------------------------
(cd "$repo" && go build -o "$work/quill" ./cmd/quill) || { echo "check.sh: quill does not build" >&2; exit 2; }
qdir="$work/quill-program"
mkdir -p "$qdir"
command cp "$repo"/program/scoped_reads/*.quill "$here"/quill-probes/*.quill "$qdir/"
for file in "$repo"/program/scoped_reads/*.quill "$here"/quill-probes/*.quill; do
  head -1 "$file" | grep -q '^-- scoped-reads: ' || continue
  name=$(basename "$file" .quill)
  IFS=$'\t' read -r kind sub < <(declared "$file" '--')
  out=$("$work/quill" check "$qdir/$name.quill" 2>&1); code=$?
  grep -E '\.quill:[0-9]+:[0-9]+: ' <<<"$out" | grep -v ': assumed: ' >"$work/$name.blocks"
  errors=$(wc -l <"$work/$name.blocks")
  title=$(head -1 "$work/$name.blocks" | sed -E 's#^[^ ]+\.quill:[0-9]+:[0-9]+: ##; s# \(declared at [^)]*\)##' | cut -c1-90)
  report quill "$name" "$kind" "$(judge "$kind" "$sub" "" "$code" "$errors" 0 "$work/$name.blocks")" \
    "$errors" 0 "$title"
done

[ "$failed" -eq 0 ] && echo "check.sh: every declaration holds" || echo "check.sh: FAILED"
exit "$failed"
