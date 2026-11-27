package emit

import (
	"strconv"
	"strings"
	"testing"
)

// TestResourceModulesRunUnderNode runs a program of resource modules: tally's build
// reads counter once, in the build step counter <- Counter, so a call of tally's
// member needs only Tally (design.md#build-captures); config's build fails, and main handles the error at the
// provide that builds it (design.md#build-failure); and each test builds its own
// defaults, so the two tests see the same fresh count (design.md#test-is-an-effect).
func TestResourceModulesRunUnderNode(t *testing.T) {
	_, run := emitCheckIntModules(t,
		quillModule{"counter.quill", `count <- ok(Ref.new(0))

pub bump : unit -> Effect<never, never, int>
pub bump = u -> do {
  n <- ok(Ref.get(count)),
  ok(Ref.set(count, n + 1)),
  ok(n + 1)
}
`},
		quillModule{"tally.quill", `import "counter.quill" as Counter

counter <- Counter
start <- counter.bump(())

pub next : unit -> Effect<never, never, int>
pub next = u -> do {
  n <- counter.bump(()),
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
port = match (provide { Config: Config.layer } in Config.current(())) {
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

// TestModulesWithOneBaseNameRunApart runs two modules whose files are both named
// store. A label is the module's identity, not its name, so the two are two labels,
// each with its own runtime key and its own state (design.md#module-label,
// design.md#service-keys).
func TestModulesWithOneBaseNameRunApart(t *testing.T) {
	store := func(first int) string {
		return `cell <- ok(Ref.new(` + strconv.Itoa(first) + `))

pub take : unit -> Effect<never, never, int>
pub take = u -> do {
  n <- ok(Ref.get(cell)),
  ok(Ref.set(cell, n + 1)),
  ok(n)
}
`
	}
	js, run := emitCheckIntModules(t,
		quillModule{"a/store.quill", store(1)},
		quillModule{"b/store.quill", store(100)},
		quillModule{"main.quill", `import "./a/store.quill" as Left
import "./b/store.quill" as Right

main = do {
  a <- Left.take(()),
  b <- Right.take(()),
  c <- Left.take(()),
  ok(a * 10000 + b * 10 + c)
}
`})
	assertContains(t, js["main.quill"], `$Service("a/store.quill")`)
	assertContains(t, js["main.quill"], `$Service("b/store.quill")`)
	output := run(`import { $run } from './main.js';
const exit = await $run();
process.stdout.write(exit.isSuccess() ? String(exit.value()[0]) : 'failed ' + exit.cause());`)
	if want := "11002"; output != want {
		t.Fatalf("output = %q, want %q", output, want)
	}
}

// TestBuildStepRunsAtEachOwnBuild runs a module whose state is `cell <-
// ok(Ref.new(0))`, read by its own main and tests. The step runs at each build and
// not when the module loads, so main and each test, which builds the module's default
// as an importer does, start from a fresh cell (design.md#build-steps,
// design.md#test-is-an-effect).
func TestBuildStepRunsAtEachOwnBuild(t *testing.T) {
	js, run := emitCheckIntModules(t, quillModule{"count.quill", `cell <- ok(Ref.new(0))

pub bump : unit -> Effect<never, never, int>
pub bump = u -> do {
  ok(Ref.set(cell, Ref.get(cell) + 1)),
  ok(Ref.get(cell))
}

test "a first test starts from a fresh cell" = do {
  n <- bump(()),
  expect(n == 1)
}

test "a second test starts from its own cell" = do {
  n <- bump(()),
  expect(n == 1)
}

pick : int -> int = n -> n * 10

main = do {
  a <- bump(()),
  b <- bump(()),
  ok(pick(a) + b)
}
`})
	// The build selects a builder by its parameter, and the builders read the
	// module's values by their source names, so that parameter must not shadow
	// a source value named pick.
	assertContains(t, js["count.quill"], "const $build = ")
	output := run(`import { Run } from ` + strconv.Quote(absRuntime(t)) + `;
import { $run, $tests } from './count.js';
const exit = await $run();
const lines = [exit.isSuccess() ? 'main ' + exit.value()[0] : 'main failed ' + exit.cause()];
for (const test of $tests) {
  const result = await Run(test.effect, new Map());
  lines.push(test.name + ': ' + (result.isSuccess() ? 'ok' : 'failed ' + result.cause()));
}
process.stdout.write(lines.join('\n'));`)
	want := "main 12\na first test starts from a fresh cell: ok\na second test starts from its own cell: ok"
	if output != want {
		t.Fatalf("output = %q, want %q", output, want)
	}
}

// TestProvideBuildsAModuleOnceForEveryLabelItSupplies runs a provide whose two
// capital keys name one module: the wider counter supplies its own label and the
// counter's, and one build serves both, so peek reads the count bump moved
// (design.md#provide-a-module). Two builds would give peek a second Ref at 0.
func TestProvideBuildsAModuleOnceForEveryLabelItSupplies(t *testing.T) {
	_, run := emitCheckIntModules(t,
		quillModule{"counter.quill", `count <- ok(Ref.new(0))

pub bump : unit -> Effect<never, never, int>
pub bump = u -> do {
  n <- ok(Ref.get(count)),
  ok(Ref.set(count, n + 1)),
  ok(n + 1)
}
`},
		quillModule{"wider.quill", `count <- ok(Ref.new(0))

pub bump : unit -> Effect<never, never, int>
pub bump = u -> do {
  n <- ok(Ref.get(count)),
  ok(Ref.set(count, n + 10)),
  ok(n + 10)
}

pub peek : unit -> Effect<never, never, int>
pub peek = u -> ok(Ref.get(count))
`},
		quillModule{"main.quill", `import "counter.quill" as Counter
import "wider.quill" as Wider

read : unit -> Effect<Counter, never, int>
read = u -> Counter.bump(())

test "one build for both labels" = provide { Counter: Wider.layer, Wider: Wider.layer } in do {
  n <- read(()),
  m <- Wider.peek(()),
  expect(n == 10 and m == 10)
}
`})
	output := run(`import { Run } from ` + strconv.Quote(absRuntime(t)) + `;
import { $tests } from './main.js';
const lines = [];
for (const test of $tests) {
  const result = await Run(test.effect, new Map());
  lines.push(test.name + ': ' + (result.isSuccess() ? 'ok' : 'failed ' + result.cause()));
}
process.stdout.write(lines.join('\n'));`)
	if want := "one build for both labels: ok"; output != want {
		t.Fatalf("output = %q, want %q", output, want)
	}
}

// TestValueOverLabelRunsOverEachBuilder runs a value over the label: twice calls its
// own module's member bump, so it reads bump through the module's label. The module's
// own main supplies that label from the build it runs, with a build step (tally) and
// without one (size), and with a default that captures another module's label (stamp
// reads Source), which then joins main's R. An own test reads the label as an
// importer does: it builds tally's default fresh, which reaches no host, and size,
// which reaches the host, provides its own default. An importer's provide of a fake
// that supplies bump alone runs the real twice over the fake (design.md#module-members,
// design.md#test-is-an-effect).
func TestValueOverLabelRunsOverEachBuilder(t *testing.T) {
	js, run := emitCheckIntModules(t,
		quillModule{"tally.quill", `import "quill/layer" as Layer

count <- ok(Ref.new(0))

pub bump : unit -> Effect<never, never, int>
pub bump = u -> do {
  ok(Ref.set(count, Ref.get(count) + 1)),
  ok(Ref.get(count))
}

pub twice = u -> do {
  a <- bump(()),
  b <- bump(()),
  ok(a * 10 + b)
}

pub fake : int -> Layer<never, never, Self>
fake = k -> Layer.succeed({ bump: u -> ok(k) })

test "an own test runs twice over a fresh build" = do {
  n <- twice(()),
  expect(n == 12)
}

main = do {
  a <- twice(()),
  b <- bump(()),
  ok(a * 10 + b)
}
`},
		quillModule{"size.quill", `import foreign js global {
  absolute : int -> int as "Math.abs"
}

pub size : int -> Effect<never, never, int>
pub size = n -> sync(() -> absolute(n))

pub sizePlus = n -> do {
  s <- size(n),
  ok(s + 1)
}

test "an own test runs sizePlus over its provided default" = provide { Self: Self.layer } in do {
  n <- sizePlus(0 - 4),
  expect(n == 5)
}

main = sizePlus(0 - 6)
`},
		quillModule{"source.quill", `seed <- ok(Ref.new(5))

pub now : unit -> Effect<never, never, int>
pub now = u -> ok(Ref.get(seed))
`},
		quillModule{"stamp.quill", `import "source.quill" as Source

count <- ok(Ref.new(0))

pub tick : unit -> Effect<{ Source }, never, int>
pub tick = u -> do {
  t <- Source.now(()),
  ok(Ref.set(count, Ref.get(count) + 1)),
  ok(Ref.get(count))
}

pub twice = u -> do {
  a <- tick(()),
  b <- tick(()),
  ok(a * 10 + b)
}

main = twice(())
`},
		quillModule{"app.quill", `import "tally.quill" as Tally

test "a fake that supplies bump alone runs the real twice" = provide { Tally: Tally.fake(3) } in do {
  n <- Tally.twice(()),
  expect(n == 33)
}

test "the default runs the real twice" = provide { Tally: Tally.layer } in do {
  n <- Tally.twice(()),
  expect(n == 12)
}
`})
	assertContains(t, js["tally.quill"], `$Service("tally.quill")`)
	output := run(`import { Run } from ` + strconv.Quote(absRuntime(t)) + `;
import * as tally from './tally.js';
import * as size from './size.js';
import * as stamp from './stamp.js';
import * as app from './app.js';
const lines = [];
for (const [name, module] of [['tally', tally], ['size', size], ['stamp', stamp]]) {
  const exit = await module.$run();
  lines.push(name + ' main ' + (exit.isSuccess() ? exit.value()[0] : 'failed ' + exit.cause()));
}
for (const test of [...tally.$tests, ...size.$tests, ...app.$tests]) {
  const result = await Run(test.effect, new Map());
  lines.push(test.name + ': ' + (result.isSuccess() ? 'ok' : 'failed ' + result.cause()));
}
process.stdout.write(lines.join('\n'));`)
	want := strings.Join([]string{
		"tally main 123",
		"size main 7",
		"stamp main 12",
		"an own test runs twice over a fresh build: ok",
		"an own test runs sizePlus over its provided default: ok",
		"a fake that supplies bump alone runs the real twice: ok",
		"the default runs the real twice: ok",
	}, "\n")
	if output != want {
		t.Fatalf("output = %q, want %q", output, want)
	}
}
