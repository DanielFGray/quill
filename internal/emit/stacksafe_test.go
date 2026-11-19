package emit

import (
	"fmt"
	"strings"
	"testing"
)

// stacksafePair is a mutual pair whose work comes after the recursive call returns,
// so every level of the recursion waits for its callee's value. `run` is unmarked
// and enters the group at depth 0.
const stacksafePair = `pub run : int -> int
let stacksafe down = (n) -> if n == 0 then 0 else 1 + up(n - 1)
let stacksafe up = (n) -> if n == 0 then 0 else 2 + down(n - 1)
pub down : int -> int
pub up : int -> int
run = (n) -> down(n)
`

// stacksafeUnmarked is the same pair without the keyword.
var stacksafeUnmarked = strings.ReplaceAll(stacksafePair, "let stacksafe ", "let rec ")

func emitBoth(t *testing.T, source string) map[string]string {
	t.Helper()
	program := checkSource(t, "app.quill", source)
	origin := Origin{Name: "app.quill", Source: source}
	return map[string]string{
		"release": EmitModule(program, absRuntime(t), origin, Options{}).JS,
		"checked": EmitModule(program, absRuntime(t), origin, Options{Checked: true}).JS,
	}
}

// expectedPair is what the pair returns for n: down adds 1 and up adds 2, so the
// total is 1 + 2 + 1 + ... over n levels.
func expectedPair(n int) int {
	total := 0
	for i := n; i > 0; i-- {
		if (n-i)%2 == 0 {
			total++
		} else {
			total += 2
		}
	}
	return total
}

// TestStacksafePairRunsAtDepthOnTheDefaultStack runs the pair at depths around
// LIMIT and far past it in a release and a checked build, and checks the value:
// a parent that resumed with the wrong value, or twice, would change the sum.
func TestStacksafePairRunsAtDepthOnTheDefaultStack(t *testing.T) {
	for build, js := range emitBoth(t, stacksafePair) {
		t.Run(build, func(t *testing.T) {
			var runner strings.Builder
			runner.WriteString("import { run } from \"./program.mjs\";\n")
			for _, n := range []int{0, 1, 999, 1000, 1001, 2000, 100000} {
				fmt.Fprintf(&runner, "console.log(%d, run(%d));\n", n, n)
			}
			out, err := runNodeOn(t, js, runner.String())
			if err != nil {
				t.Fatalf("node: %v\n%s\n%s", err, out, js)
			}
			var want strings.Builder
			for _, n := range []int{0, 1, 999, 1000, 1001, 2000, 100000} {
				fmt.Fprintf(&want, "%d %d\n", n, expectedPair(n))
			}
			if string(out) != want.String() {
				t.Fatalf("got:\n%s\nwant:\n%s\n%s", out, want.String(), js)
			}
		})
	}
}

// TestUnmarkedPairOverflowsAtTheSameDepth is the negative control: without the
// keyword the same program is today's plain recursion, so the passing run above
// is the mechanism's doing and not the machine's.
func TestUnmarkedPairOverflowsAtTheSameDepth(t *testing.T) {
	js := emitBoth(t, stacksafeUnmarked)["release"]
	out, err := runNodeOn(t, js, "import { run } from \"./program.mjs\";\nconsole.log(run(100000));\n")
	if err == nil || !strings.Contains(string(out), "Maximum call stack size exceeded") {
		t.Fatalf("an unmarked pair at depth 100000 should overflow the stack; err=%v\n%s", err, out)
	}
}

// TestStacksafeFormsComeFromOneBody checks the shape the two forms share: the
// prologue, the deep call in the plain form and the yield in the copy.
func TestStacksafeFormsComeFromOneBody(t *testing.T) {
	js := emitBoth(t, stacksafePair)["release"]
	for _, want := range []string{
		"export const down = (n, $d) => {",
		"if ($d > 1000) return $d === $S ? down$g(n) : $deep(down$g(n));",
		"1 + up(n - 1, $d + 1 | 0)",
		"const down$g = $deepGen(function* (n) {",
		"1 + (yield up$g(n - 1))",
		"export const run = (n) => down(n, 0);",
	} {
		if !strings.Contains(js, want) {
			t.Errorf("emitted module lacks %q\n%s", want, js)
		}
	}
}

// TestStacksafeCheckedCopyKeepsTheDemand: a requires clause is written in both
// forms, so a call that arrives through the driver is checked too. The checker
// discharges every demand this program makes, so the run proves the copy's check
// executes and passes at depth 100000; the count proves it is written twice.
func TestStacksafeCheckedCopyKeepsTheDemand(t *testing.T) {
	source := `pub run : (n: int) -> int requires n >= 0
pub count : (n: int) -> int requires n >= 0
let stacksafe count = (n) -> if n > 0 then 1 + count(n - 1) else 0
run = (n) -> count(n)
`
	built := emitBoth(t, source)
	check := "count requires n >= 0"
	if got := strings.Count(built["checked"], check); got != 2 {
		t.Errorf("checked build writes the demand %d times, want 2 (plain form and copy)\n%s", got, built["checked"])
	}
	if strings.Contains(built["release"], check) {
		t.Errorf("release build writes a demand check\n%s", built["release"])
	}
	out, err := runNodeOn(t, built["checked"], "import { run } from \"./program.mjs\";\nconsole.log(run(100000));\n")
	if err != nil || string(out) != "100000\n" {
		t.Fatalf("checked run(100000) = %q, err %v\n%s", out, err, built["checked"])
	}
}

// stacksafeShapes holds marked functions whose recursive call sits in a position
// that is an arrow in the plain form: a match and a let used as an operand. The
// copy cannot yield inside an arrow, so it delegates to a generator instead.
var stacksafeShapes = map[string]string{
	"match as an operand": `type Chain = End | Link { rest: Chain }
pub run : int -> int
let stacksafe build = (n) -> if n == 0 then End else Link { rest: build(n - 1) }
let stacksafe size = (c) -> 1 + (match c { End -> 0, Link { rest: r } -> size(r) + 1 })
run = (n) -> size(build(n))
`,
	"let as an operand": `type Chain = End | Link { rest: Chain }
pub run : int -> int
let stacksafe build = (n) -> if n == 0 then End else Link { rest: build(n - 1) }
let stacksafe size = (c) -> 1 + (match c { End -> 0, Link { rest: r } -> (let m = size(r) in m + 1) })
run = (n) -> size(build(n))
`,
}

func TestStacksafeCallInsideAnArrowTheEmitterMade(t *testing.T) {
	for name, source := range stacksafeShapes {
		t.Run(name, func(t *testing.T) {
			for build, js := range emitBoth(t, source) {
				out, err := runNodeOn(t, js, "import { run } from \"./program.mjs\";\nconsole.log(run(5), run(100000));\n")
				if err != nil || string(out) != "11 200001\n" {
					t.Fatalf("%s: got %q, err %v\n%s", build, out, err, js)
				}
			}
		})
	}
}

// TestStacksafeRefusesWhatItCannotCarry: a marked function used as a value needs
// the export slice. The emitter says so rather than writing a call that restarts
// the depth count.
func TestStacksafeRefusesWhatItCannotCarry(t *testing.T) {
	cases := map[string]struct{ source, want string }{
		"value": {
			`pub run : int -> int
let stacksafe f = (n) -> if n == 0 then 0 else 1 + f(n - 1)
apply = (g, x) -> g(x)
run = (n) -> apply(f, n)
`, "used as a value"},
		"native with a callback named as a value": {
			`type Tree = Leaf | Branch { kids: Array<Tree> }
pub run : int -> int
let stacksafe depth = t -> match t { Leaf -> 0, Branch { kids: ks } -> 1 + (let f = Array.fold in f(ks, 0, (acc, k) -> acc + depth(k))) }
run = n -> depth(Leaf)
`, "named as a value in a marked function"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			if reason := emitRefusal(t, tc.source, Options{}); !strings.Contains(reason, tc.want) {
				t.Errorf("refusal = %q, want it to mention %q", reason, tc.want)
			}
		})
	}
}

// TestStacksafeSelfTailCallStaysALoop: a self call in tail position is a loop in
// both forms, so the depth does not grow and the prologue runs once, before it.
func TestStacksafeSelfTailCallStaysALoop(t *testing.T) {
	source := `pub run : int -> bool
let stacksafe same = (a, b, n) -> if n == 0 then a == b else same(a, b, n - 1)
run = (n) -> same(1, 1, n)
`
	for build, js := range emitBoth(t, source) {
		out, err := runNodeOn(t, js, "import { run } from \"./program.mjs\";\nconsole.log(run(100000));\n")
		if err != nil || string(out) != "true\n" {
			t.Fatalf("%s: got %q, err %v\n%s", build, out, err, js)
		}
	}
}

// stacksafeLinear holds marked array recursions the linear plan lowers: a worker
// recursing without a tail call, a building worker, and a tail loop that calls
// another marked function.
var stacksafeLinear = map[string]struct{ source, call, want string }{
	"non-tail consume": {`pub run : Array<int> -> int
pub total : Array<int> -> int
let stacksafe total = xs -> match xs { [] -> 0, [x, ...rest] -> x + total(rest) }
run = xs -> total(xs)
`, "run(xs)", "5000050000"},
	"building worker": {`pub run : Array<int> -> Array<int>
pub twice : Array<int> -> Array<int>
let stacksafe twice = xs -> match xs { [] -> [], [x, ...rest] -> [x * 2, ...twice(rest)] }
run = xs -> twice(xs)
`, "run(xs).reduce((a, b) => a + b, 0) + \":\" + run(xs).length", "10000100000:100000"},
	"tail loop calling a marked function": {`pub run : Array<int> -> int
pub bump : int -> int
pub total : (Array<int>, int) -> int
let stacksafe bump = n -> n + 1
let stacksafe total = (xs, acc) -> match xs { [] -> acc, [x, ...rest] -> total(rest, acc + bump(x)) }
run = xs -> total(xs, 0)
`, "run(xs)", "5000150000"},
}

// TestStacksafeKeepsTheLinearPlan: a marked array recursion still runs as a
// linear worker (no slice of the rest), has its own depth argument and copy, and
// passes depth 100000 in a release and a checked build.
func TestStacksafeKeepsTheLinearPlan(t *testing.T) {
	for name, tc := range stacksafeLinear {
		t.Run(name, func(t *testing.T) {
			for build, js := range emitBoth(t, tc.source) {
				if strings.Contains(js, ".slice(") {
					t.Errorf("%s: a marked array recursion copies the rest of the array\n%s", build, js)
				}
				runner := "import { run } from \"./program.mjs\";\n" +
					"const xs = Array.from({ length: 100000 }, (_, i) => i + 1);\n" +
					"console.log(String(" + tc.call + "));\n"
				out, err := runNodeOn(t, js, runner)
				if err != nil || strings.TrimSpace(string(out)) != tc.want {
					t.Fatalf("%s: got %q, err %v, want %s\n%s", build, out, err, tc.want, js)
				}
			}
		})
	}
}

// TestStacksafeLinearWorkerMatchesTheUnmarkedWorker: the marked worker is the
// unmarked worker plus a trailing $d, a prologue and a copy, so the loop body and
// the offsets the linear plan chose are the same text.
func TestStacksafeLinearWorkerMatchesTheUnmarkedWorker(t *testing.T) {
	marked := stacksafeLinear["non-tail consume"].source
	unmarked := strings.ReplaceAll(marked, "let stacksafe ", "let rec ")
	got := emitBoth(t, marked)["release"]
	base := emitBoth(t, unmarked)["release"]
	for _, want := range []string{
		"const $linear0 = (xs, $offset1, $d) => {",
		"if ($d > 1000) return $d === $S ? $linear0$g(xs, $offset1) : $deep($linear0$g(xs, $offset1));",
		"const $linear0$g = $deepGen(function* (xs, $offset1) {",
		"export const total = (xs, $d) => $linear0(xs, 0, $d);",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("marked output lacks %q\n%s", want, got)
		}
	}
	if !strings.Contains(base, "const $linear0 = (xs, $offset1) =>") {
		t.Errorf("the unmarked program is not a linear worker, so the comparison proves nothing\n%s", base)
	}
}

// stacksafeValues holds recursion that goes through values: a closure made at each
// nesting level (the shape of a recursive-descent parser's continuations), a fold
// over a deep tree, a map and a flatMap whose callback recurses, and a call through
// a record field.
var stacksafeValues = map[string]struct{ source, call, want string }{
	"closure per level": {`pub run : int -> int
let stacksafe nest = (n, k) -> if n == 0 then k(0) else nest(n - 1, (v) -> k(v + 1)) + 0
run = n -> nest(n, (v) -> v)
`, "run(100000)", "100000"},
	"fold over a deep tree": {`type Tree = Leaf | Branch { kids: Array<Tree> }
pub run : int -> int
let stacksafe build = n -> if n == 0 then Leaf else Branch { kids: [build(n - 1)] }
let stacksafe depth = t -> match t { Leaf -> 0, Branch { kids: ks } -> 1 + Array.fold(ks, 0, (acc, k) -> acc + depth(k)) }
run = n -> depth(build(n))
`, "run(100000)", "100000"},
	"map over a deep tree": {`type Tree = Leaf | Branch { kids: Array<Tree> }
pub run : int -> int
let stacksafe build = n -> if n == 0 then Leaf else Branch { kids: [build(n - 1)] }
let stacksafe depth = t -> match t { Leaf -> 0, Branch { kids: ks } -> 1 + Array.fold(Array.map(ks, k -> depth(k)), 0, (a, b) -> a + b) }
run = n -> depth(build(n))
`, "run(100000)", "100000"},
	"flatMap over a deep tree": {`type Tree = Leaf | Branch { kids: Array<Tree> }
pub run : int -> int
let stacksafe build = n -> if n == 0 then Leaf else Branch { kids: [build(n - 1)] }
let stacksafe depth = t -> match t { Leaf -> 0, Branch { kids: ks } -> 1 + Array.fold(Array.flatMap(ks, (k, i) -> [depth(k)]), 0, (a, b) -> a + b) }
run = n -> depth(build(n))
`, "run(100000)", "100000"},
	"filter over a deep tree": {`type Tree = Leaf | Branch { kids: Array<Tree> }
pub run : int -> bool
let stacksafe build = n -> if n == 0 then Leaf else Branch { kids: [build(n - 1)] }
let stacksafe ok = t -> match t { Leaf -> true, Branch { kids: ks } -> Array.length(Array.filter(ks, k -> ok(k))) == Array.length(ks) }
run = n -> ok(build(n))
`, "run(100000)", "true"},
	"find over a deep tree": {`import "quill/prelude"
type Tree = Leaf | Branch { kids: Array<Tree> }
pub run : int -> bool
let stacksafe build = n -> if n == 0 then Leaf else Branch { kids: [build(n - 1)] }
let stacksafe ok = t -> match t { Leaf -> true, Branch { kids: ks } -> Option.isSome(Array.find(ks, k -> ok(k))) }
run = n -> ok(build(n))
`, "run(100000)", "true"},
	"any over a deep tree": {`type Tree = Leaf | Branch { kids: Array<Tree> }
pub run : int -> bool
let stacksafe build = n -> if n == 0 then Leaf else Branch { kids: [build(n - 1)] }
let stacksafe ok = t -> match t { Leaf -> true, Branch { kids: ks } -> Array.any(ks, k -> ok(k)) }
run = n -> ok(build(n))
`, "run(100000)", "true"},
	"all over a deep tree": {`type Tree = Leaf | Branch { kids: Array<Tree> }
pub run : int -> bool
let stacksafe build = n -> if n == 0 then Leaf else Branch { kids: [build(n - 1)] }
let stacksafe ok = t -> match t { Leaf -> true, Branch { kids: ks } -> Array.all(ks, k -> ok(k)) }
run = n -> ok(build(n))
`, "run(100000)", "true"},
	"local polymorphic function by name": {`pub run : int -> int
let stacksafe walk = n -> let plus = (a, b) -> a + b in if n == 0 then 0 else plus(1, walk(n - 1))
run = n -> walk(n)
`, "run(100000)", "100000"},
	"returned nested lambdas": {`pub run : int -> int
let stacksafe adder = n -> (a) -> (b) -> a + b + n
let stacksafe walk = n -> if n == 0 then 0 else adder(n)(1)(0) - n + 1 + walk(n - 1)
run = n -> walk(n)
`, "run(100000)", "200000"},
	"call through a field": {`type Stepper = Go { go: int -> int }
pub run : int -> int
let stacksafe down = (s, n) -> if n == 0 then 0 else 1 + s.go(n - 1)
let stacksafe start = n -> down(Go { go: (m) -> start(m) }, n)
run = n -> start(n)
`, "run(100000)", "100000"},
	"returned lambda that recurses": {`pub run : int -> int
let stacksafe chain = (n) -> (a) -> if n == 0 then a else chain(n - 1)(a + 1)
run = n -> chain(n)(0)
`, "run(100000)", "100000"},
	"Option.map over a deep chain": {`import "quill/prelude"
type Chain = End | Link { next: Option<Chain> }
pub run : int -> int
let stacksafe build = n -> if n == 0 then End else Link { next: Some { value: build(n - 1) } }
let stacksafe depth = t -> match t { End -> 0, Link { next: k } -> 1 + Option.getOrElse(Option.map(k, c -> depth(c)), 0) }
run = n -> depth(build(n))
`, "run(100000)", "100000"},
	"Option.andThen over a deep chain": {`import "quill/prelude"
type Chain = End | Link { next: Option<Chain> }
pub run : int -> int
let stacksafe build = n -> if n == 0 then End else Link { next: Some { value: build(n - 1) } }
let stacksafe depth = t -> match t { End -> 0, Link { next: k } -> 1 + Option.getOrElse(Option.andThen(k, c -> Some { value: depth(c) }), 0) }
run = n -> depth(build(n))
`, "run(100000)", "100000"},
}

// TestStacksafeRecursionThroughValuesRunsAtDepth runs each shape past LIMIT in a
// release and a checked build on the default stack.
func TestStacksafeRecursionThroughValuesRunsAtDepth(t *testing.T) {
	for name, tc := range stacksafeValues {
		t.Run(name, func(t *testing.T) {
			for build, js := range emitBoth(t, tc.source) {
				out, err := runNodeOn(t, js, "import { run } from \"./program.mjs\";\nconsole.log(String("+tc.call+"));\n")
				if err != nil || strings.TrimSpace(string(out)) != tc.want {
					t.Fatalf("%s: got %q, err %v, want %s\n%s", build, out, err, tc.want, js)
				}
			}
		})
	}
}

// TestStacksafeForeignFunctionInARecordNeverReceivesTheDepth: a foreign member used
// as a value is wrapped in an arrow of its declared arity, so the call through the
// record field passes `$d` to the arrow and the arrow drops it. A function a foreign
// call returns (a Host value) is rejected by the checker instead
// (regress/stacksafe-host-record-rejected.quill).
func TestStacksafeForeignFunctionInARecordNeverReceivesTheDepth(t *testing.T) {
	source := `import foreign js "host-kit" {
  parse : string -> int
}
type R = { p: string -> int }
pub run : int -> int
let stacksafe walk = (n) -> let r = R { p: parse } in if n == 0 then 0 else r.p("1") + walk(n - 1)
run = n -> walk(n)
`
	for build, js := range emitBoth(t, source) {
		if !strings.Contains(js, "{ p: ($p1) => parse($p1) }") || strings.Contains(js, "parse($p1,") {
			t.Errorf("%s: the foreign member is not wrapped at its declared arity\n%s", build, js)
		}
	}
}
