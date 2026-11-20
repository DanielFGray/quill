package emit

import (
	"strconv"
	"testing"
)

// TestResourceModulesRunUnderNode runs a program of resource modules: tally's build
// and member read counter, so tally's default captures counter's label
// (design.md#build-captures); config's build fails, and main handles the error at the
// provide that builds it (design.md#build-failure); and each test builds its own
// defaults, so the two tests see the same fresh count (design.md#test-is-an-effect).
func TestResourceModulesRunUnderNode(t *testing.T) {
	js, run := emitCheckIntModules(t,
		quillModule{"counter.quill", `count <- ok(Ref.new(0))

pub bump : unit -> Effect<never, never, int>
pub bump = u -> do {
  n <- ok(Ref.get(count)),
  ok(Ref.set(count, n + 1)),
  ok(n + 1)
}
`},
		quillModule{"tally.quill", `import "counter.quill" as Counter

start <- Counter.bump(())

pub next : unit -> Effect<Counter, never, int>
pub next = u -> do {
  n <- Counter.bump(()),
  ok(n * 10 + start)
}
`},
		quillModule{"config.quill", `pub error Missing { key: string }

pub read : string -> Effect<never, (Missing), int>
pub read = key -> if key == "port" then ok(80) else err(Missing { key: key })

port <- read("host")

pub current : unit -> Effect<never, never, int>
pub current = u -> ok(port)
`},
		quillModule{"main.quill", `import "tally.quill" as Tally
import "config.quill" as Config

twice : unit -> Effect<Tally, never, int>
twice = u -> do {
  a <- Tally.next(()),
  b <- Tally.next(()),
  ok(a + b)
}

port : Effect<never, never, int>
port = match (provide { Config: Config } in Config.current(())) {
  Config.Missing { key: k } -> ok(0)
}

test "a first test builds a fresh counter" = do {
  n <- twice(()),
  expect(n == 52)
}

test "a second test builds its own counter" = do {
  n <- twice(()),
  expect(n == 52)
}

main = do {
  n <- twice(()),
  p <- port,
  ok(n * 1000 + p)
}
`})
	assertContains(t, js["tally.quill"], `"counter.quill", $captured0)`)
	output := run(`import { Run } from ` + strconv.Quote(absRuntime(t)) + `;
import { $run, $tests } from './main.js';
const exit = await $run();
const lines = [exit.isSuccess() ? 'main ' + exit.value()[0] : 'main failed ' + exit.cause()];
for (const test of $tests) {
  const result = await Run(test.effect, new Map());
  lines.push(test.name + ': ' + (result.isSuccess() ? 'ok' : 'failed ' + result.cause()));
}
process.stdout.write(lines.join('\n'));`)
	want := "main 52000\na first test builds a fresh counter: ok\na second test builds its own counter: ok"
	if output != want {
		t.Fatalf("output = %q, want %q", output, want)
	}
}
