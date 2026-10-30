// design.md#type-directed-emission measurement: a pure loop's cost under plain-JS emission against the old
// trampoline, and the unifier oracle's wall time. Run with:
//
//	go run ./bench/cmd/emitloop
//
// The emitted loop is the shape a person would write for design.md#type-directed-emission: a tail call that
// becomes a JavaScript while loop.
package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"time"
)

func main() {
	const steps = 20_000_000
	// The bound reaches the loop as an Effect value, so V8 cannot fold the
	// count away: a literal bound makes the whole loop constant.
	// The step count lives in the host, so the emitted loop cannot be folded:
	// a literal bound makes V8 constant-fold the whole thing away.
	source := `
let rec loop = (remaining, total) -> match remaining == 0 {
  true -> total,
  false -> loop(remaining - 1, total + 1)
}
service clock : { now: unit -> int }
main = do {
  bound <- clock.now(()),
  ok(loop(bound, 0))
}
`
	dir, err := os.MkdirTemp("", "quill-emitloop-")
	if err != nil {
		panic(err)
	}
	defer os.RemoveAll(dir)
	path := filepath.Join(dir, "pure-loop-source.quill")
	if err := os.WriteFile(path, []byte(source), 0o600); err != nil {
		panic(err)
	}
	runtime, err := absolute("runtime/js/index.js")
	if err != nil {
		panic(err)
	}
	module := filepath.Join(dir, "pure-loop.mjs")
	compile := exec.Command("go", "run", "./bench/cmd/emit", path, module, runtime)
	if out, err := compile.CombinedOutput(); err != nil {
		panic(fmt.Sprintf("%v\n%s", err, out))
	}
	runner := fmt.Sprintf(`
import { $run } from %q;
const host = new Map([["clock", { now() { return %d; } }]]);
const start = process.hrtime.bigint();
const exit = $run(host);
const [value, ok] = exit.value();
if (!ok) throw new Error("loop failed");
const elapsed = Number(process.hrtime.bigint() - start) / 1e9;
if (value !== %d) throw new Error("loop returned " + value);
console.log(JSON.stringify({ steps: %d, seconds: elapsed, perSecond: %d / elapsed }));
`, module, steps, steps, steps, steps)
	runnerPath := filepath.Join(dir, "pure-loop-run.mjs")
	if err := os.WriteFile(runnerPath, []byte(runner), 0o600); err != nil {
		panic(err)
	}
	for run := 0; run < 5; run++ {
		out, err := exec.Command("node", runnerPath).CombinedOutput()
		if err != nil {
			panic(fmt.Sprintf("%v\n%s", err, out))
		}
		if run == 4 {
			fmt.Printf("node %s: %s", nodeVersion(), out)
		}
	}
}

func nodeVersion() string {
	out, err := exec.Command("node", "--version").Output()
	if err != nil {
		return "unknown"
	}
	return string(out[:len(out)-1])
}

func absolute(path string) (string, error) {
	if len(path) > 0 && path[0] == '/' {
		return path, nil
	}
	wd, err := os.Getwd()
	if err != nil {
		return "", err
	}
	return wd + "/" + path, nil
}

var _ = time.Second
var _ = strconv.Itoa
