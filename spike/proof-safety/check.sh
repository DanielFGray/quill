#!/usr/bin/env bash
# These probes challenge stronger guarantees than the current design provides.
# They intentionally fail on the current compiler. They are separate from the
# regular gate until the map, integer, and permission contracts are decided.
set -euo pipefail
cd "$(dirname "$0")/../.."
scratch=$(mktemp -d /tmp/quill-proof-safety.XXXXXX)
trap 'rm -rf "$scratch"' EXIT
go build -o "$scratch/quill" ./cmd/quill
for name in map overflow permission; do
  "$scratch/quill" build -runtime "$PWD/runtime/js/index.js" \
    -o "$scratch/$name" "spike/proof-safety/$name.quill"
done
node spike/proof-safety/check.mjs "$scratch"
