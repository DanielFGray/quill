package main

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"quill/internal/testutil"
)

// TestPublicForeignExportRunsUnderNode is the owner-boundary proof of
// design.md#foreign-export: a bindings module declares foreign members once with
// pub import foreign, and an app imports Quill values (including a reserved
// export name), not a second host binding. The fixture sits beside the bindings
// output only, so a direct host import from the app would fail to resolve.
func TestPublicForeignExportRunsUnderNode(t *testing.T) {
	src := t.TempDir()
	bindingsDir := filepath.Join(src, "bindings")
	if err := os.MkdirAll(bindingsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	runtime, err := filepath.Abs("../../runtime/js/index.js")
	if err != nil {
		t.Fatal(err)
	}
	writeFixture(t, filepath.Join(bindingsDir, "lib.quill"), `
pub import foreign js "./foreign-fixture.mjs" {
  type Bag,
  newBag : int -> Bag,
  method bump : Bag -> Effect<{}, never, int>,
  property size : Bag -> Effect<{}, never, int>,
  add : (int, int) -> int,
  readText : string -> Effect<{}, (JsError), string>,
  record : string -> Effect<{}, never, unit>,
  watchAwait : (string -> Effect<{}, never, unit>) -> Effect<{}, (JsError), int>
}
pub import foreign js `+strconv.Quote(runtime)+` {
  type Concurrency,
  Sequential : Concurrency,
  effect ForEach : (Concurrency, Array<a>, ((a, int) -> Effect<r, e, b>)) -> Effect<r, e, Array<b>>
}
pub import foreign js global {
  public : int -> int as "Math.abs",
  Perform : int -> Effect<{}, never, int> as "Math.abs",
  run : int -> int as "Math.abs",
  Error : int -> int as "Math.abs",
  pi : float as "Math.PI",
  parseInt : int -> int as "Math.abs",
  parseValue : string -> Effect<{}, never, int> as "parseInt",
  globalThis : int -> int as "Math.abs"
}
pub import foreign js "./foreign-fixture.mjs" {
  default greet : string -> string
}
import foreign js "./foreign-fixture.mjs" {
  Math : (int, int) -> int as "add"
}
pub mixed : int -> int = n -> Math(n, 3) + div(n, 2)
`)
	writeFixture(t, filepath.Join(src, "app.quill"), `
import "bindings/lib.quill" {
  Bag, newBag, bump, size, add, readText, record, watchAwait,
  Concurrency, Sequential, ForEach, public, Perform, run, Error, pi, greet, mixed,
  parseInt, parseValue, globalThis
}
service out : { print: int -> unit }
error StepFailed { at: int }
bag : Bag = newBag(0)
step : (int, int) -> Effect<{}, never, int> = (item, index) -> ok(item + index)
failing : (int, int) -> Effect<{}, (StepFailed), int> = (item, index) -> err(StepFailed { at: index })
note : string -> Effect<{}, never, unit> = tag -> record(tag)
storedBump : Bag -> Effect<{}, never, int> = bump
storedSize : Bag -> Effect<{}, never, int> = size
storedForEach = ForEach
read : string -> Effect<{}, never, string> = path -> match readText(path) {
  JsError { name: failure, message: why } -> ok(failure ++ ": " ++ why)
}
main = do {
  once <- storedBump(bag),
  twice <- bump(bag),
  n <- storedSize(bag),
  present <- read("quill.txt"),
  absent <- read("missing"),
  summed <- storedForEach(Sequential, [10, 20], step),
  failed <- match ForEach(Sequential, [9], failing) {
    StepFailed { at: at } -> ok([at])
  },
  count <- match watchAwait(note) { JsError { message: why } -> ok(0) },
  abs <- Perform(-7),
  parsed <- parseValue("42tail"),
  out.print(abs),
  ok(if present == "text:quill.txt"
      and absent == "ENOENT: no such file: missing"
      and once == 1
      and twice == 2
      and n == 2
      and public(-5) == 5
      and add(2, 3) == 5
      and count == 2
      and abs == 7
      and run(-4) == 4
      and Error(-3) == 3
      and pi > 3.0
      and greet("quill") == "hello quill"
      and mixed(10) == 18
      and parsed == 42
      and parseInt(-6) == 6
      and globalThis(-8) == 8
    then { summed, failed }
    else { summed: [], failed: [] })
}
`)
	fixture, err := os.ReadFile("../../regress/foreign-fixture.mjs")
	if err != nil {
		t.Fatal(err)
	}
	writeFixture(t, filepath.Join(bindingsDir, "foreign-fixture.mjs"), string(fixture))
	out := t.TempDir()
	if err := build(filepath.Join(src, "app.quill"), runtime, out, false, false); err != nil {
		t.Fatalf("build refused: %v", err)
	}
	if err := os.MkdirAll(filepath.Join(out, "bindings"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(out, "bindings", "foreign-fixture.mjs"), fixture, 0o644); err != nil {
		t.Fatal(err)
	}
	writeDriveModule(t, out)
	if _, err := testutil.NodeCommand(nil, "node", "--version").Output(); err != nil {
		t.Skip("node is not on the PATH")
	}
	driver := `import { $run } from "./app.js";
import { ran } from "./bindings/foreign-fixture.mjs";
let missing = false;
try { await $run(); } catch (error) {
  missing = error instanceof Error && error.message === "run: the host did not supply out";
}
const printed = [];
const exit = await $run(new Map([["out", {print: (value) => printed.push(value)}]]));
const [value, ok] = exit.value();
if (!ok) { console.error(String(exit.cause()[0])); process.exit(1); }
process.stdout.write(JSON.stringify({value, callbacks: ran, missing, printed}));
`
	writeFixture(t, filepath.Join(out, "drive.mjs"), driver)
	stdout, err := testutil.NodeCommand(nil, "node", filepath.Join(out, "drive.mjs")).CombinedOutput()
	if err != nil {
		t.Fatalf("node: %v\n%s", err, stdout)
	}
	want := `{"value":{"failed":[0],"summed":[10,21]},"callbacks":["first","second"],"missing":true,"printed":[7]}`
	if got := strings.TrimSpace(string(stdout)); got != want {
		t.Fatalf("settled on %s, want %s", got, want)
	}
}
