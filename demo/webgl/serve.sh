#!/usr/bin/env bash
set -euo pipefail

DEMO_DIR="$(cd -- "$(dirname -- "$0")" && pwd)"
REPO_ROOT="$(cd -- "$DEMO_DIR/../.." && pwd)"
cd "$REPO_ROOT"
GOCACHE="${GOCACHE:-/tmp/quill-webgl-gocache}" go run ./cmd/quill build \
  -runtime ../../runtime/js/index.js \
  -o "$DEMO_DIR" \
  "$DEMO_DIR/webgl.quill"
node "$DEMO_DIR/serve.mjs"
