#!/bin/sh
# Everything WORKAROUNDS.md claims, in one place. Fails loudly.
#
#   sh verify.sh [path-to-tsc]
#
# The default `tsc` is whatever is on PATH; the reference checkout of Effect has no
# node_modules, so this expects a `tsc` installed elsewhere. typescript@7.0.2, the
# version the reference checkout itself pins, is what the claims were checked with.

set -e
cd "$(dirname "$0")"

TSC="${1:-tsc}"

echo "== type checking (every claim in probes/ is a build-time assertion) =="
"$TSC" -p tsconfig.json
echo "   clean"

echo
echo "== server host: file + render =="
bun src/main-server.ts data/run.json > /tmp/quill-spike-server.txt
head -3 /tmp/quill-spike-server.txt

echo
echo "== browser host: net + render, and the two agree byte for byte =="
bun tools/serve.ts > /tmp/quill-spike-serve.log 2>&1 &
serve=$!
sleep 1
bun src/main-browser.ts http://localhost:8787/run.json > /tmp/quill-spike-browser.txt
kill "$serve" 2>/dev/null || true
diff /tmp/quill-spike-server.txt /tmp/quill-spike-browser.txt
echo "   identical"

echo
echo "== all four failure kinds, each reported and each exit 1 =="
for args in \
  "src/main-server.ts data/bad-syntax.json" \
  "src/main-server.ts data/bad-validation.json" \
  "src/main-server.ts data/nope.json" \
  "src/main-browser.ts http://localhost:9/run.json"
do
  # shellcheck disable=SC2086
  set +e
  bun $args 2>&1 >/dev/null
  code=$?
  set -e
  echo "   (exit $code)"
  if [ "$code" -ne 1 ]; then
    echo "   EXPECTED EXIT 1"; exit 1
  fi
done

echo
echo "== recursion is load-bearing: 25 levels deep =="
bun tools/mkdeep.ts 25 > data/deep.json
bun src/main-server.ts data/deep.json | tail -1

echo
echo "== the probes =="
bun probes/run.ts
bun probes/e-erased.ts

echo
echo "all checks passed"