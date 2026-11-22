package main

import (
	"path/filepath"
	"quill/internal/inspect"
	"quill/internal/testutil"
	"strings"
	"testing"
)

func TestBuildAcceptsGuardedMatchPatterns(t *testing.T) {
	entry := filepath.Join(t.TempDir(), "main.quill")
	writeFixture(t, entry, "value = match true { true if true -> 1, _ -> 0 }\nmain = ok(value)\n")
	if err := build(entry, inspect.Input{Runtime: "./runtime.js"}, t.TempDir()); err != nil {
		t.Fatalf("build should lower guarded match arms, got %v", err)
	}
}

func TestBuildAcceptsLiteralPatterns(t *testing.T) {
	entry := filepath.Join(t.TempDir(), "main.quill")
	source := `imageType = value -> match value {
  "jpg" -> 1,
  "png" -> 2,
  _ -> 3
}
integer = value -> match value { 7 -> 70, other -> other }
floatZero = value -> match value { -0.0 -> 1, _ -> 2 }
main = ok(imageType("jpg") + integer(9) + floatZero(0.0))
`
	writeFixture(t, entry, source)
	if err := build(entry, inspect.Input{Runtime: "./runtime.js"}, t.TempDir()); err != nil {
		t.Fatalf("build should lower literal patterns, got %v", err)
	}
}

func TestBuildAcceptsNestedConstructorPatterns(t *testing.T) {
	entry := filepath.Join(t.TempDir(), "main.quill")
	source := `type MatchToken = | TokenValue {value: int}
type MatchWrapper = | WrapItem {item: MatchToken}
value = match WrapItem {item: TokenValue {value: 1}} {
  WrapItem {item: TokenValue {value: item}} -> item
}
main = ok(value)
`
	writeFixture(t, entry, source)
	if err := build(entry, inspect.Input{Runtime: "./runtime.js"}, t.TempDir()); err != nil {
		t.Fatalf("build should lower nested constructor patterns, got %v", err)
	}
}

// An or-pattern of literals is one literal arm with several values; each shape
// picks the right arm when it runs.
func TestBuildRunsLiteralOrPatterns(t *testing.T) {
	src := t.TempDir()
	writeFixture(t, filepath.Join(src, "main.quill"), `type Bracket = | Open { kind: string }

classify : string -> int
classify = c -> match c { ")" -> 0, "(" | "[" -> 1, _ -> 2 }

small : int -> int
small = n -> match n { 0 -> 0, 1 | 2 -> 1, _ -> 2 }

field : Bracket -> int
field = b -> match b { Open { kind: "(" | "[" } -> 1, Open { kind: _ } -> 0 }

matching : Array<string> -> int
matching = cs -> match cs {
  [] -> 0,
  [c, ...rest] -> match c {
    "(" | "[" | "{" -> 1 + matching(rest),
    ")" -> match rest { [] -> 100, _ -> matching(rest) },
    _ -> matching(rest)
  }
}

main = ok({
  classify: [classify(")"), classify("("), classify("["), classify("x")],
  small: [small(0), small(1), small(2), small(3)],
  field: [field(Open { kind: "(" }), field(Open { kind: "[" }), field(Open { kind: "{" })],
  matching: [matching(["(", "[", "x"]), matching(["{", ")"])]
})`)
	out := buildChecked(t, filepath.Join(src, "main.quill"))
	writeDriveModule(t, out)
	writeFixture(t, filepath.Join(out, "drive.mjs"), `import { $run } from './main.js';
const [value, ok] = (await $run()).value();
if (!ok) throw new Error('program failed');
console.log(JSON.stringify(value));`)
	output, err := testutil.NodeCommand(nil, "node", filepath.Join(out, "drive.mjs")).CombinedOutput()
	if err != nil {
		t.Fatalf("node: %v, output %s", err, output)
	}
	const want = `{"classify":[0,1,1,2],"field":[1,1,0],"matching":[2,101],"small":[0,1,1,2]}`
	if got := strings.TrimSpace(string(output)); got != want {
		t.Fatalf("literal or-pattern results = %s, want %s", got, want)
	}
}
