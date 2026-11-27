package checker

import (
	"strings"
	"testing"

	"quill/internal/syntax"
	"quill/internal/types"
)

// The element type of a literal is the annotation's when one is written, and a
// fresh variable when none is: an empty literal takes the type it is given, and a
// mixed one has no element type at all.
func TestArrayLiteralElementType(t *testing.T) {
	_, diagnostics := checkSource(t, `
numbers : Array<int> = [1, 2, 3]
empty : Array<int> = []
words : Array<string> = ["a", "b"]
nested : Array<Array<int>> = [[1], [2, 3]]
`)
	if len(diagnostics) != 0 {
		t.Fatalf("an annotated literal was refused: %v", diagnostics)
	}
	_, diagnostics = checkSource(t, `
mixed : Array<int> = [1, "two"]
`)
	if !hasDiagnosticContaining(diagnostics, `array element expects int, but "two" has type string`) {
		t.Fatalf("a string beside an int was accepted: %v", diagnostics)
	}
	_, diagnostics = checkSource(t, `
nested : Array<Array<int>> = [[1], ["two"]]
`)
	if !hasDiagnostic(diagnostics, "array element", `expects int, but "two" has type string`) {
		t.Fatalf("a mixed inner literal was accepted: %v", diagnostics)
	}
}

func TestArraySpreadRequiresArrayAndMatchingElements(t *testing.T) {
	_, diagnostics := checkSource(t, `
values : Array<int> = [1, ...[2, 3]]
`)
	if len(diagnostics) != 0 {
		t.Fatalf("an array spread was refused: %v", diagnostics)
	}
	_, diagnostics = checkSource(t, `
words : Array<string> = ["two"]
values : Array<int> = [1, ...words]
`)
	if !hasDiagnostic(diagnostics, "array spread", "do not unify") {
		t.Fatalf("a spread with the wrong element type was accepted: %v", diagnostics)
	}
}

// A literal with no annotation is polymorphic in its element, so the same binding
// can be read at two element types.
func TestUnannotatedArrayLiteralIsPolymorphic(t *testing.T) {
	_, diagnostics := checkSource(t, `
empty = []
one = [1]
`)
	if len(diagnostics) != 0 {
		t.Fatalf("two literals of different element types were refused: %v", diagnostics)
	}
}

func TestArrayIsReserved(t *testing.T) {
	_, diagnostics := checkSource(t, `type Array<a> = Empty`)
	if !hasDiagnostic(diagnostics, "Array", "S7") {
		t.Fatalf("declaring Array was not a duplicate: %v", diagnostics)
	}
}

func TestArrayFunctionTypes(t *testing.T) {
	_, diagnostics := checkSource(t, `
import "quill/prelude"
xs : Array<int> = [1, 2, 3]
total : int = Array.fold(xs, 0, (a, x) -> a + x)
joined : string = Array.fold(xs, "", (a, x) -> a ++ "!")
doubled : Array<int> = Array.map(xs, x -> x * 2)
labels : Array<string> = Array.map(xs, x -> "n")
size : int = Array.length(xs)
first : Option<int> = Array.get(xs, 0)
past : Option<int> = Array.get(xs, 99)
`)
	if len(diagnostics) != 0 {
		t.Fatalf("the four Array functions were refused: %v", diagnostics)
	}
	// Array.get is in the prelude, so the sources that name it import the prelude.
	prelude := "import \"quill/prelude\"\n"
	for _, c := range []struct{ source, part string }{
		{`bad = Array.fold([1, 2], "", (a, x) -> a ++ x)`, "string and int do not unify"},
		// The declared type is the call's expected type, so it reaches the arguments
		// (design.md#expected-type-into-a-call): the lambda's body is refused, and an
		// array literal's elements name the result the call must give.
		{`bad : Array<string> = Array.map([1, 2], x -> x + 1)`, "string and int do not unify"},
		{`bad : string = Array.length([1, 2])`, "is declared string"},
		{prelude + `bad : Option<string> = Array.get([1, 2], 0)`, "get expects Array<string> for argument 1 to give Option<string>"},
		{prelude + `bad : Array<int> = Array.get([1, 2], 0)`, "is declared Array<int>"},
	} {
		if _, diagnostics := checkSource(t, c.source); !checkDiagHas(diagnostics, c.part) {
			t.Errorf("%s was accepted", c.source)
		}
	}
}

// The rest binding is an array of the element type, and a copy: its length is the
// scrutinee's length minus the fixed elements the pattern names.
func TestArrayRestBindingType(t *testing.T) {
	_, diagnostics := checkSource(t, `
tail : Array<int> -> Array<int> = xs -> match xs { [x, ...rest] -> rest, [] -> [] }
head : Array<int> -> int = xs -> match xs { [x, ...rest] -> x, [] -> 0 }
`)
	if len(diagnostics) != 0 {
		t.Fatalf("a rest binding was refused: %v", diagnostics)
	}
	if _, diagnostics := checkSource(t, `
bad : Array<int> -> int = xs -> match xs { [x, ...rest] -> rest, [] -> 0 }
`); !hasDiagnosticContaining(diagnostics, "do not unify") || !hasDiagnosticContaining(diagnostics, "branches: Array from") {
		t.Fatalf("a rest binding used as an element was accepted: %v", diagnostics)
	}
}

func TestArrayMatchExhaustiveness(t *testing.T) {
	_, diagnostics := checkSource(t, `
one : Array<int> -> int = xs -> match xs { [] -> 0, [x, ...rest] -> x }
two : Array<int> -> int = xs -> match xs { [] -> 0, [x] -> x, [x, y, ...rest] -> y }
`)
	if len(diagnostics) != 0 {
		t.Fatalf("an exhaustive array match was refused: %v", diagnostics)
	}
	// `[]` and `[x]` leave every array of two or more uncovered, and the witness is
	// one of them.
	if _, diagnostics := checkSource(t, `
short : Array<int> -> int = xs -> match xs { [] -> 0, [x] -> x }
`); !checkDiagHas(diagnostics, "non-exhaustive match: missing [_, _]") {
		t.Fatalf("a match leaving length 2 uncovered was accepted: %v", diagnostics)
	}
	if _, diagnostics := checkSource(t, `
short : Array<int> -> int = xs -> match xs { [x] -> x, [] -> 0 }
`); !checkDiagHas(diagnostics, "non-exhaustive match: missing [_, _]") {
		t.Fatalf("the same arms in the other order were accepted: %v", diagnostics)
	}
	// A rest pattern with two fixed elements leaves length 1 uncovered.
	if _, diagnostics := checkSource(t, `
short : Array<int> -> int = xs -> match xs { [] -> 0, [x, y, ...rest] -> y }
`); !checkDiagHas(diagnostics, "non-exhaustive match: missing [_]") {
		t.Fatalf("a match leaving length 1 uncovered was accepted: %v", diagnostics)
	}
	// Two arms of the same fixed length are the same case, and the second one adds
	// nothing.
	if _, diagnostics := checkSource(t, `
twice : Array<int> -> int = xs -> match xs { [] -> 0, [x] -> x, [y] -> y, [x, ...rest] -> x }
`); !checkDiagHas(diagnostics, "unreachable arm") {
		t.Fatalf("two arms of length 1 were accepted: %v", diagnostics)
	}
}

// An element pattern that is a constructor does not cover its whole length: the
// case it misses is named by the witness, element by element.
func TestArrayMatchOnRefutableElements(t *testing.T) {
	_, diagnostics := checkSource(t, `
import "quill/prelude"
pick : Array<Option<int>> -> int = xs -> match xs {
  [] -> 0,
  [None] -> 1,
  [Some { value: v }] -> v,
  [a, b, ...rest] -> 2
}
`)
	if len(diagnostics) != 0 {
		t.Fatalf("splitting one length by the element was refused: %v", diagnostics)
	}
	// One constructor is not both.
	if _, diagnostics := checkSource(t, `
import "quill/prelude"
first : Array<Option<int>> -> int = xs -> match xs {
  [] -> 0,
  [Some { value: v }] -> v,
  [a, b, ...rest] -> 2
}
`); !checkDiagHas(diagnostics, "non-exhaustive match: missing [None]") {
		t.Fatalf("a match that misses one constructor was accepted: %v", diagnostics)
	}
	// A rest pattern covers every length above its own, so an arm after one is
	// unreachable however its shape reads.
	if _, diagnostics := checkSource(t, `
shadowed : Array<int> -> int = xs -> match xs {
  [x, ...rest] -> x,
  [a, b] -> a + b,
  [] -> 0
}
`); !checkDiagHas(diagnostics, "unreachable arm") {
		t.Fatalf("an arm no length reaches was accepted: %v", diagnostics)
	}
	// A nested array pattern constrains the element's own length, so a rest on the
	// inner array is what makes the outer match exhaustive.
	if _, diagnostics := checkSource(t, `
summed : Array<Array<int>> -> int = ys -> match ys {
  [] -> 0,
  [[], ...rest] -> 0,
  [[a], ...rest] -> a,
  [[a, b], ...rest] -> a + b
}
`); !checkDiagHas(diagnostics, "non-exhaustive match: missing [[_, _, _]]") {
		t.Fatalf("a nested pattern with no inner rest was accepted: %v", diagnostics)
	}
	_, diagnostics = checkSource(t, `
summed : Array<Array<int>> -> int = ys -> match ys {
  [] -> 0,
  [[], ...rest] -> 0,
  [[a], ...rest] -> a,
  [[a, b, ...more], ...rest] -> a + b
}
`)
	if len(diagnostics) != 0 {
		t.Fatalf("a rest on the inner array was refused: %v", diagnostics)
	}
}

// Coverage is decided column by column, so an arm that covers a length with names
// covers every element of it, and an arm that refutes one element leaves the rest of
// that length open however many lengths the match covers.
func TestArrayCoverageDescendsIntoLaterColumns(t *testing.T) {
	// Two boolean element columns. `[true, true]` and `[false, b]` cover three of
	// the four pairs of length two, and the rest arm does not reach the fourth.
	if _, diagnostics := checkSource(t, `
pick = xs -> match xs {
  [] -> 0,
  [a] -> 1,
  [true, true] -> 2,
  [false, b] -> 3,
  [a, b, c, ...rest] -> 4
}
`); !checkDiagHas(diagnostics, "non-exhaustive match: missing [true, false]") {
		t.Fatalf("an open second element column was accepted: %v", diagnostics)
	}
	// Two constructor element columns: the arms cover a None first element with a
	// None second element and a Some first element with anything, so one pair of the
	// four is left.
	if _, diagnostics := checkSource(t, `
import "quill/prelude"
gaps = xs -> match xs {
  [] -> 0,
  [None, None] -> 1,
  [Some { value: v }, a] -> 2,
  [a, b, c, ...rest] -> 3
}
`); !checkDiagHas(diagnostics, "non-exhaustive match: missing [None, Some]") {
		t.Fatalf("an open second constructor column was accepted: %v", diagnostics)
	}
	// A nested array pattern decides its own length, and the column beside it is
	// decided on its own: an outer array of two whose first element is empty is
	// covered for a second element of [true] and for nothing else.
	if _, diagnostics := checkSource(t, `
nested = xs -> match xs {
  [] -> 0,
  [a] -> 1,
  [[], [true]] -> 2,
  [[a, ...r], b] -> 3,
  [a, b, c, ...rest] -> 4
}
`); !checkDiagHas(diagnostics, "non-exhaustive match: missing [[], [false]]") {
		t.Fatalf("a gap beside a nested array pattern was accepted: %v", diagnostics)
	}
}

// A name in an element position covers that element and nothing else, so the walk
// continues on the columns beside it and the row's tail decides them. A match whose
// length two is covered by a name and `true` is missing every pair whose second
// element is false, and the witness names the name's column with a wildcard.
func TestArrayNameElementCoversOnlyItsOwnColumn(t *testing.T) {
	_, diagnostics := checkSource(t, `
pick = xs -> match xs {
  [] -> 0,
  [a] -> 1,
  [a, true] -> 2,
  [a, b, c, ...rest] -> 3
}
`)
	if !checkDiagHas(diagnostics, "non-exhaustive match: missing [_, false]") {
		t.Fatalf("a name in the first element column swallowed the second: %v", diagnostics)
	}
	// A name beside both booleans covers length two, and neither arm is shadowed by
	// the other: they share the first column and split the second.
	_, diagnostics = checkSource(t, `
both = xs -> match xs {
  [] -> 0,
  [x] -> 1,
  [a, true] -> 2,
  [a, false] -> 3,
  [a, b, c, ...rest] -> 4
}
`)
	if len(diagnostics) != 0 {
		t.Fatalf("a name beside both booleans was refused: %v", diagnostics)
	}
	// The same two arms twice: the second states nothing the first does not.
	_, diagnostics = checkSource(t, `
repeated = xs -> match xs {
  [] -> 0,
  [x] -> 1,
  [a, true] -> 2,
  [a, true] -> 3,
  [a, false] -> 4,
  [a, b, c, ...rest] -> 5
}
`)
	if !checkDiagHas(diagnostics, "unreachable arm") {
		t.Fatalf("a repeated arm of a covered column was accepted: %v", diagnostics)
	}
	// An int column beside a bool column is not writable - one array's elements share
	// one type - so the walk itself is the test: the case-less column decides nothing
	// and the bool column beside it is still decided.
	watched := &syntax.Pattern{Kind: syntax.VariablePattern, Binding: &syntax.Binding{Name: "n"}}
	yes := &syntax.Pattern{Kind: syntax.ConstructorPattern, Name: "true"}
	witness, missing := newChecker("walk.quill").useful(
		[]matchRow{{watched, yes}},
		[]*syntax.Pattern{nil, nil},
		[]matchColumn{{typ: types.Int}, {typ: types.Bool}})
	if !missing {
		t.Fatal("a bool column beside an int column was read as covered")
	}
	// One entry per column, so the same value the program above names as `[_, false]`
	// reads `_ false` here: two columns rather than one array pattern.
	if got := witnessText(witness); got != "_ false" {
		t.Fatalf("got witness %s, want _ false", got)
	}
}

// Reachability is the same walk with the arm as the query, so an arm whose first
// column an earlier arm covers can still be reached through a column the earlier arm
// refutes, and one whose every column an earlier arm covers cannot.
func TestArrayReachabilityDescendsIntoLaterColumns(t *testing.T) {
	const source = `
import "quill/prelude"
both = xs -> match xs {
  [a] -> 0,
  [Some { value: v }, a] -> 1,
  [Some { value: v }, Some { value: w }] -> 2,
  [] -> 3,
  [None, None] -> 4,
  [None, Some { value: w }] -> 5,
  [a, b, c, ...rest] -> 6
}
`
	// Only the arm that repeats what `[Some { value: v }, a]` already takes is
	// unreachable. The two None arms share their first column and split the second,
	// so both are reached.
	repeated := strings.Index(source, "[Some { value: v }, Some")
	repeatedLine := strings.Count(source[:repeated], "\n") + 1
	_, diagnostics := checkSource(t, source)
	unreachable := 0
	for _, d := range diagnostics {
		if strings.Contains(d.Message, "unreachable arm") {
			unreachable++
			if d.Span.Start.Line != repeatedLine {
				t.Fatalf("the wrong arm was called unreachable: %v", diagnostics)
			}
		}
	}
	if unreachable != 1 {
		t.Fatalf("want one unreachable arm, got %d: %v", unreachable, diagnostics)
	}
}

// A match on a scrutinee whose type is not known yet takes the shape its arms
// state, the way a constructor pattern takes the type of its constructor.
func TestArrayMatchOnAnUnknownScrutinee(t *testing.T) {
	_, diagnostics := checkSource(t, `
head = xs -> match xs { [] -> 0, [x, ...rest] -> x }
tail = xs -> match xs { [] -> [], [x, ...rest] -> rest }
`)
	if len(diagnostics) != 0 {
		t.Fatalf("a match on an unannotated parameter was refused: %v", diagnostics)
	}
	program, diagnostics := checkSource(t, `head = xs -> match xs { [] -> 0, [x, ...rest] -> x }`)
	if len(diagnostics) != 0 {
		t.Fatal(diagnostics)
	}
	head, ok := program.Bindings[0].Type.(types.Func)
	if !ok {
		t.Fatalf("head is not a function: %s", types.Print(program.Bindings[0].Type))
	}
	parameter, ok := types.ArrayElement(head.Parameters()[0])
	if !ok || !types.Equal(parameter, types.Int) {
		t.Fatalf("the parameter did not become an Array of int: %s", types.Print(head.Parameters()[0]))
	}
}

func TestArrayPatternNeedsAnArray(t *testing.T) {
	// A nested array pattern says the element it matches is an array, so an int
	// element cannot be matched by one.
	if _, diagnostics := checkSource(t, `
bad : Array<int> -> int = xs -> match xs { [[a, b], ...rest] -> a, [] -> 0 }
`); !hasDiagnostic(diagnostics, "Array", "an array pattern needs an Array") {
		t.Fatalf("an array pattern over int elements was accepted: %v", diagnostics)
	}
	// A constructor arm cannot match an array, and the reverse.
	if _, diagnostics := checkSource(t, `
import "quill/prelude"
xs : Array<int> = [1]
bad : Array<int> -> int = xs -> match xs { [] -> 0, None -> 1, [x, ...rest] -> x }
`); !hasDiagnostic(diagnostics, "Array", "every arm must be an array pattern") {
		t.Fatalf("a constructor arm over an Array was accepted: %v", diagnostics)
	}
	if _, diagnostics := checkSource(t, `
type Colour = Red | Green
bad : Colour -> int = xs -> match xs { Red -> 0, Green -> 1, [] -> 2, [x, ...rest] -> 3 }
`); !hasDiagnostic(diagnostics, "Array", "an array pattern needs an Array") {
		t.Fatalf("an array pattern over an ADT was accepted: %v", diagnostics)
	}
}

// A match on an Effect takes failure tags, so an array pattern has nothing to
// catch there.
func TestArrayPatternOnAnEffect(t *testing.T) {
	if _, diagnostics := checkSource(t, `
error Stop { message: string }
work : Effect<never, (Stop), Array<int>> = ok([1])
bad : Array<int> = match work { Stop { message: m } -> [], [] -> [], [x, ...rest] -> [x] }
`); !hasDiagnostic(diagnostics, "Array", "not array patterns") {
		t.Fatalf("an array pattern on an Effect was accepted: %v", diagnostics)
	}
}

// An element pattern is checked as an arm's own pattern is, one type down: a
// constructor element binds its fields, and a boolean element must be a bool.
func TestArrayElementPatterns(t *testing.T) {
	_, diagnostics := checkSource(t, `
import "quill/prelude"
cells : Array<Option<int>> = [Some { value: 1 }]
heads : Array<Option<int>> -> Array<int> = xs -> match xs {
  [] -> [],
  [None, ...rest] -> [],
  [Some { value: h }, ...rest] -> [h]
}
flags : Array<bool> -> int = xs -> match xs { [true, ...rest] -> 1, [] -> -1, [false, ...rest] -> 0 }
`)
	if len(diagnostics) != 0 {
		t.Fatalf("a constructor or boolean element pattern was refused: %v", diagnostics)
	}
	// One constructor of a two-case type is not the other.
	if _, diagnostics := checkSource(t, `
import "quill/prelude"
cells : Array<Option<int>> -> int = xs -> match xs { [] -> 0, [Some { value: h }, ...rest] -> h }
`); !checkDiagHas(diagnostics, "non-exhaustive match: missing [None]") {
		t.Fatalf("a match missing the other constructor was accepted: %v", diagnostics)
	}
	// A boolean pattern says the element is a bool, so an int element cannot match.
	if _, diagnostics := checkSource(t, `
flags : Array<int> -> int = xs -> match xs { [true, ...rest] -> 1, [] -> -1 }
`); !checkDiagHas(diagnostics, "do not unify") {
		t.Fatalf("a boolean pattern over int elements was accepted: %v", diagnostics)
	}
	if _, diagnostics := checkSource(t, `
import "quill/prelude"
heads : Array<Option<int>> -> Array<int> = xs -> match xs { [Some { first: h }, ...rest] -> [h], [] -> [] }
`); !hasDiagnostic(diagnostics, "first", "no field of this constructor") {
		t.Fatalf("a field the constructor does not have was accepted: %v", diagnostics)
	}
}

// An array binding is immutable, so unlike a Ref or a Map it does not pin the
// type variables of its binding.
func TestArrayBindingsStayPolymorphic(t *testing.T) {
	_, diagnostics := checkSource(t, `
empty = []
nothing : Array<int> = empty
alsoNothing : Array<string> = empty
one = [1]
`)
	if len(diagnostics) != 0 {
		t.Fatalf("an array binding was pinned by one use: %v", diagnostics)
	}
}
