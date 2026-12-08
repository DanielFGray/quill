#!/usr/bin/env bash
# Builds the spike and runs every measurement in doc/research/beam-runtime.md.
# Usage: spike/beam-runtime/run.sh <out-dir>
# Needs erl/erlc (OTP 29), node, go and hyperfine. The node baselines are built into
# <out-dir> from this checkout. Run it through `heavy` on a quiet machine.
set -euo pipefail
here=$(cd "$(dirname "$0")" && pwd)
repo=$(cd "$here/../.." && pwd)
out=${1:?usage: run.sh <out-dir>}
mkdir -p "$out/ebin" "$out/node/src"
erlc -o "$out/ebin" "$here"/src/*.erl
cases="$repo/runtime/conformance/cases.json"
fx="$repo/program/file_fanout/fixtures"
erl_run() { echo "erl $1 -noshell -pa $out/ebin -run ${*:2}"; }
tuned='+S 1 +A 0 +SDcpu 1 +SDio 1 +P 1024 +Q 1024 +t 65536'

# 1. Conformance: one pass with the classification, then 1000 rounds under each
#    scheduler setting.
erl -noshell -pa "$out/ebin" -run qcase main "$cases" | tee "$out/conformance.log" | tail -20
for s in '' '+S 1'; do
  erl $s -noshell -pa "$out/ebin" -run qcase repeat "$cases" 1000
done | tee "$out/repeat.log"

# 2. The BEAM's own order, with no Quill run queue.
for s in '' '+S 1'; do erl $s -noshell -pa "$out/ebin" -run qfree main 10000; done | tee "$out/free.log"

# 3. In-process step medians.
for s in '' '+S 1'; do echo "flags: ${s:-default}"; erl $s -noshell -pa "$out/ebin" -run qbench steps; done | tee "$out/steps.log"
erl -noshell -pa "$out/ebin" -run qbench fold_split 10000000 | tee "$out/fold-split.log"
erl +P 2000000 -noshell -pa "$out/ebin" -run qbench parked 100000 | tee "$out/parked.log"
erl -noshell -pa "$out/ebin" -run qbench killed | tee "$out/killed.log"

# 4. Node baselines: emitted file_fanout, emitted fold-generic, and the JS runtime's
#    qChain and qConcurrent.
(cd "$repo" && go run ./cmd/quill build -runtime "$repo/runtime/js/index.js" -o "$out/node/fanout" program/file_fanout/fanout.quill)
cp "$repo/program/file_fanout/host.mjs" "$repo/program/file_fanout/fs_runtime.mjs" "$out/node/fanout/"
# bench/fold-generic.quill calls a foreign range from an exported pure function,
# which the checker now refuses (S31); this copy takes the array as an argument.
sed -e '/^import foreign/d' -e 's/^pub fold : int -> int/pub fold : Array<int> -> int/' \
    -e 's/^fold = n -> \(.*\)range(n))$/fold = values -> \1values)/' \
    "$repo/bench/fold-generic.quill" > "$out/node/src/fold-generic.quill"
(cd "$repo" && go run ./cmd/quill build -runtime "$repo/runtime/js/index.js" -o "$out/node/fold-generic" "$out/node/src/fold-generic.quill")
cat > "$out/node/run-fold-generic.mjs" <<EOF
const { fold } = await import("$out/node/fold-generic/fold-generic.js");
const n = 10000000;
const xs = new Array(n); for (let i = 0; i < n; i++) xs[i] = i + 1;
if (fold(xs) !== n * (n + 1) / 2) process.exit(1);
EOF
echo 'process.stdout.write("hello\n")' > "$out/node/hello.mjs"
cat > "$out/node/js-bench.mjs" <<EOF
import * as Q from "$repo/runtime/js/index.js";
const qChain = (n) => { let e = Q.Succeed(0); for (let i = 0; i < n; i++) e = Q.FlatMap(e, (x) => Q.Succeed(x + 1)); return e; };
const qConcurrent = () => { const s = new Q.Scheduler(); const fs = Array.from({ length: 256 }, () => s.Fork(qChain(256))); s.Run(); return fs.reduce((a, f) => a + f.exit()[0].value()[0], 0); };
const qYield = (n) => { let e = Q.Succeed(0); for (let i = 0; i < n; i++) e = Q.FlatMap(e, () => Q.YieldNow); return e; };
const qPingPong = () => { const s = new Q.Scheduler(); const a = s.Fork(qYield(50000)); const b = s.Fork(qYield(50000)); s.Run(); return [a, b].length; };
const time = async (name, f, want) => {
  const xs = [];
  for (let i = 0; i < 18; i++) { const t = process.hrtime.bigint(); const v = await f(); const d = Number(process.hrtime.bigint() - t) / 1e6; if (v !== want) throw new Error(name + " " + v); if (i >= 3) xs.push(d); }
  xs.sort((a, b) => a - b);
  console.log(name.padEnd(40), "median", xs[7].toFixed(3), "ms  min", xs[0].toFixed(3), " max", xs[14].toFixed(3));
};
await time("chain 100k", async () => (await Q.Run(qChain(100000))).value()[0], 100000);
await time("256 fibers x 256 steps", async () => qConcurrent(), 65536);
await time("2 fibers x 50k YieldNow", async () => qPingPong(), 2);
EOF
node "$out/node/js-bench.mjs" | tee "$out/js-steps.log"
cat > "$out/node/fold-split.mjs" <<'EOF'
const { fold } = await import(process.argv[2]);
const n = 10000000;
let t = performance.now();
const xs = new Array(n); for (let i = 0; i < n; i++) xs[i] = i + 1;
const build = performance.now() - t;
const ts = [];
for (let k = 0; k < 5; k++) { t = performance.now(); fold(xs); ts.push(performance.now() - t); }
ts.sort((a, b) => a - b);
console.log("node: build the range " + build.toFixed(1) + " ms, fold alone median of 5 " + ts[2].toFixed(1) + " ms");
EOF
node "$out/node/fold-split.mjs" "$out/node/fold-generic/fold-generic.js" | tee -a "$out/fold-split.log"

# 5. Whole-process runs: start time, peak RSS and instructions.
hyperfine -N -w 5 -r 30 --export-json "$out/hello.json" \
  "node $out/node/hello.mjs" "$(erl_run '' qbench hello)" "$(erl_run "$tuned" qbench hello)"
hyperfine -N -w 5 -r 30 --export-json "$out/fanout.json" \
  "node $out/node/fanout/host.mjs $fx/good $fx/cache 2" \
  "$(erl_run '' qfanout main $fx/good $fx/cache 2)" \
  "$(erl_run "$tuned" qfanout main $fx/good $fx/cache 2)"
hyperfine -N -w 2 -r 10 --export-json "$out/fold.json" \
  "node $out/node/run-fold-generic.mjs" \
  "$(erl_run '' qbench fold tuple 10000000)" "$(erl_run '' qbench fold list 10000000)" \
  "$(erl_run '' qbench fold array 10000000)"
hyperfine -N -w 1 -r 5 --export-json "$out/deep.json" "$(erl_run '' qbench deep 10000000)" \
  "$(erl_run "$tuned" qbench deep 10000000)" "$(erl_run "$tuned" qbench deep 1000)"

# Columns: command, median wall ms, min wall ms, median peak RSS MiB, median instructions (M).
for f in hello fanout fold deep; do
  jq -r '.results[] | .summary as $s | [.command,
         ($s.time_wall_clock.median * 1000 * 10 | round / 10), ($s.time_wall_clock.min * 1000 * 10 | round / 10),
         (($s.memory_peak_resident.median // 0) / 1048576 * 10 | round / 10),
         (($s.instructions.median // 0) / 1e6 | round)] | @tsv' "$out/$f.json"
done | tee "$out/summary.tsv"
