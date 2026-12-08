#!/usr/bin/env bash
# Gleam layouts beyond the main program: a store several modules share, the
# store in its own package, and the grant rule split into stages. Prints one
# line per probe: the name, the exit code of the build, and the first error or
# warning.
# Usage: spike/visibility/probes/run.sh <gleam binary>
set -uo pipefail
here=$(cd "$(dirname "$0")" && pwd)
gleam=${1:?usage: run.sh <gleam binary>}
work=$(mktemp -d)
trap 'rm -rf "${work:?}"' EXIT

# The first error, or the first warning when there is no error.
first() { local t; t=$(cat); { grep -m1 '^error: ' <<<"$t" || grep -m1 '^warning: ' <<<"$t"; } | cut -c1-120; }

# One project, with src/<file> replaced by a variant (or left as it is).
probe() { # name project file variant [build flags...]
  local name=$1 project=$2 file=$3 variant=$4; shift 4
  local dir="$work/$name"
  cp -r "$here/$project" "$dir"
  rm -rf "${dir:?}/build" "${dir:?}/variants"
  [ "$variant" = - ] || cp "$here/$project/variants/$variant" "$dir/src/$file"
  out=$(cd "$dir" && "$gleam" build "$@" 2>&1); code=$?
  printf '%s\texit %s\t%s\n' "$name" "$code" "$(printf '%s\n' "$out" | first)"
}

probe shared-correct gleam-shared shared/web.gleam -
probe shared-handle gleam-shared shared/web.gleam handle.gleam
probe shared-open gleam-shared shared/web.gleam open.gleam
probe staged-correct gleam-staged staged.gleam -
probe staged-stage-dropped gleam-staged staged.gleam stage-dropped.gleam
probe staged-stage-incomplete gleam-staged staged.gleam stage-incomplete.gleam

# The package probe builds web, which pulls in chat and store by path.
cp -r "$here/gleam-packages" "$work/packages"
web="$work/packages/web"
out=$(cd "$web" && "$gleam" build 2>&1); code=$?
printf 'packages\texit %s\t%s\n' "$code" "$(printf '%s\n' "$out" | grep -E '^warning: ' | sort | uniq -c | tr -s ' ' | paste -sd ';' -)"
rm -rf "${web:?}/build"
out=$(cd "$web" && "$gleam" build --warnings-as-errors 2>&1); code=$?
printf 'packages-strict-clean\texit %s\t%s\n' "$code" "$(printf '%s\n' "$out" | first)"
out=$(cd "$web" && "$gleam" build --warnings-as-errors 2>&1); code=$?
printf 'packages-strict-cached\texit %s\t%s\n' "$code" "$(printf '%s\n' "$out" | first)"
