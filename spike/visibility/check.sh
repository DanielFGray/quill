#!/usr/bin/env bash
# Checks the correct program in each language, then each bug variant in
# bugs/<lang>/<id>.patch, applied to a fresh copy. Prints one line per variant:
# language, id, the checker's verdict, and its first diagnostic line.
# Usage: spike/visibility/check.sh <gleam binary>
# Needs: the Go toolchain (for quill) and a gleam binary with erl on PATH.
set -uo pipefail
here=$(cd "$(dirname "$0")" && pwd)
repo=$(cd "$here/../.." && pwd)
gleam=${1:?usage: check.sh <gleam binary>}
work=$(mktemp -d)
trap 'rm -rf "${work:?}"' EXIT
(cd "$repo" && go build -o "$work/quill" ./cmd/quill)

check_gleam() { (cd "$1" && "$gleam" check 2>&1); }
check_quill() { "$work/quill" check "$1/web.quill" 2>&1 | grep -v 'assumed:'; return "${PIPESTATUS[0]}"; }
# The first error, with its location; Quill prints both on one line.
first_error() {
  sed -E "s#$work/[a-z]+-[A-Za-z0-9]+/##g" | awk '
    /^error: / { title = $0; getline; sub(/^ *┌─ */, ""); print title " at " $0; exit }
    /\.quill:[0-9]+:[0-9]+: / && !/assumed:/ {
      sub(/ \(declared at [^)]*\)/, ""); sub(/: Effect<.* at R: /, ": ... at R: "); print; exit }' | cut -c1-170
}
warnings() { grep -E '^warning: ' | sed 's/^warning: //' | paste -sd ';' -; }

for lang in gleam quill; do
  base="$work/$lang-base"
  cp -r "$here/$lang" "$base"
  rm -rf "${base:?}/build"
  out=$(check_"$lang" "$base"); code=$?
  warns=$(printf '%s\n' "$out" | grep -c '^warning' || true)
  printf '%s\tcorrect\t%s\twarnings=%s\n' "$lang" "$([ "$code" -eq 0 ] && echo clean || echo FAILS)" "$warns"
  for p in "$here/bugs/$lang"/*.patch; do
    id=$(basename "$p" .patch)
    dir="$work/$lang-$id"
    cp -r "$base" "$dir"
    (cd "$dir" && patch -s -p1 < "$p") || { echo "check.sh: $p does not apply" >&2; exit 2; }
    out=$(check_"$lang" "$dir"); code=$?
    if [ "$code" -eq 0 ]; then verdict=accepted; else verdict=rejected; fi
    printf '%s\t%s\t%s\t%s\twarnings: %s\n' "$lang" "$id" "$verdict" \
      "$(printf '%s\n' "$out" | first_error)" "$(printf '%s\n' "$out" | warnings)"
  done
done
