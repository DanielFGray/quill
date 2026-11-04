package decider

import (
	"math"
	"testing"

	"quill/internal/syntax"
)

// pred parses a predicate body `p -> BODY` and returns the body expression.
func pred(t *testing.T, body string) syntax.Expr {
	t.Helper()
	file, diagnostics := syntax.Parse("test.quill", "type T = int where p -> "+body+"\n")
	if len(diagnostics) != 0 {
		t.Fatalf("parse: %v", diagnostics)
	}
	for _, decl := range file.Declarations {
		if r, ok := decl.(*syntax.RefinedDecl); ok {
			return r.Predicate
		}
	}
	t.Fatal("no refined declaration in the parse")
	return nil
}

// val parses a value expression `x = EXPR` and returns its expression.
func val(t *testing.T, expr string) syntax.Expr {
	t.Helper()
	file, diagnostics := syntax.Parse("test.quill", "x = "+expr+"\n")
	if len(diagnostics) != 0 {
		t.Fatalf("parse: %v", diagnostics)
	}
	for _, decl := range file.Declarations {
		if v, ok := decl.(*syntax.ValueDecl); ok {
			return v.Body
		}
	}
	t.Fatal("no value declaration in the parse")
	return nil
}

func TestDecide(t *testing.T) {
	port := pred(t, "p >= 0 and p < 65536")
	tests := []struct {
		what  string
		value string
		want  Decision
	}{
		{"in range low", "80", True},
		{"in range bottom", "0", True},
		{"in range top", "65535", True},
		{"out of range", "70000", False},
		{"negative", "-1", False},
		{"arithmetic in range", "40 + 40", True},
		{"arithmetic out of range", "70000 - 100000", False},
	}
	for _, test := range tests {
		if got := decideClosed("p", port, val(t, test.value)); got != test.want {
			t.Errorf("%s: decideClosed(%s) = %v, want %v", test.what, test.value, got, test.want)
		}
	}
}

// A named refinement over a record decides its predicate by reading the
// literal's field terms (design.md#predicate-terms).
func TestDecideRecordLiteral(t *testing.T) {
	file, diagnostics := syntax.Parse("test.quill", "type Range = { start: int, end: int } where r -> r.start < r.end\n")
	if len(diagnostics) != 0 {
		t.Fatalf("parse: %v", diagnostics)
	}
	predicate := file.Declarations[0].(*syntax.RefinedDecl).Predicate
	if got := decideClosed("r", predicate, val(t, "{ start: 1, end: 2 }")); got != True {
		t.Errorf("valid range: got %v, want True", got)
	}
	if got := decideClosed("r", predicate, val(t, "{ start: 2, end: 1 }")); got != False {
		t.Errorf("inverted range: got %v, want False", got)
	}
	if got := decideClosed("r", predicate, val(t, "{ start: n, end: 2 }")); got != Unknown {
		t.Errorf("open field: got %v, want Unknown", got)
	}
}

func TestDecideUnknown(t *testing.T) {
	tests := []struct {
		what  string
		pred  string
		value string
	}{
		{"value is a variable", "p >= 0", "n"},
		{"predicate reads another name", "p > n", "80"},
		{"predicate calls a function", "p < length(xs)", "80"},
		{"predicate is an if", "if p == 0 then p < 1 else p > 0", "80"},
		{"or with an unknown side stays unknown", "p > n or p < 0", "80"},
	}
	for _, test := range tests {
		if got := decideClosed("p", pred(t, test.pred), val(t, test.value)); got != Unknown {
			t.Errorf("%s: got %v, want Unknown", test.what, got)
		}
	}
}

// A predicate of a single comparison against a literal folds both to true and
// to false, with the binder on either side.
func TestComparisonSides(t *testing.T) {
	if got := decideClosed("p", pred(t, "0 <= p"), val(t, "3")); got != True {
		t.Errorf("0 <= 3: got %v, want True", got)
	}
	if got := decideClosed("p", pred(t, "0 <= p"), val(t, "-3")); got != False {
		t.Errorf("0 <= -3: got %v, want False", got)
	}
	if got := decideClosed("p", pred(t, "p != 0"), val(t, "0")); got != False {
		t.Errorf("0 != 0: got %v, want False", got)
	}
	if got := decideClosed("p", pred(t, "not (p < 0)"), val(t, "5")); got != True {
		t.Errorf("not (5 < 0): got %v, want True", got)
	}
}

// The decider folds with JavaScript Number arithmetic, not int64. Each row is a
// predicate over one closed value; the expected result is what the emitted
// JavaScript computes (verified with node), so a decision never proves a
// statement the runtime did not keep.
func TestDecideBinary64(t *testing.T) {
	tests := []struct {
		what  string
		pred  string
		value string
		want  Decision
	}{
		// Safe literals with an unsafe intermediate: 2^53-1 + 2 rounds to 2^53,
		// then - (2^53-1) leaves 1, not 2.
		{"precision loss", "p == 2", "(9007199254740991 + 2) - 9007199254740991", False},
		{"precision loss keeps the real result", "p == 1", "(9007199254740991 + 2) - 9007199254740991", True},
		// 2^53 + 1 rounds back to 2^53, so the intermediate is swallowed.
		{"rounding swallows the increment", "p == 0", "(9007199254740992 + 1) - 9007199254740992", True},
		// int64 would wrap 2^63-1 + 1 to negative; a JavaScript Number stays
		// positive.
		{"int64 overflow is not negative", "p < 0", "9223372036854775807 + 1", False},
		{"int64 overflow keeps a positive bound", "p > 0", "9223372036854775807 + 1", True},
		// Multiplication rounds: 3 * (2^53-1) is 27021597764222973 exactly but
		// 27021597764222972 in binary64, so the product is not above the rounded
		// value.
		{"multiplication rounds", "p == 27021597764222972", "9007199254740991 * 3", True},
		{"multiplication rounds down from the exact product", "p > 27021597764222972", "9007199254740991 * 3", False},
		// Negation of an exactly-representable literal is exact.
		{"negation is exact", "p == -9007199254740991", "-(9007199254740991)", True},
		{"negation does not round", "p == -9007199254740992", "-(9007199254740991)", False},
	}
	for _, test := range tests {
		if got := decideClosed("p", pred(t, test.pred), val(t, test.value)); got != test.want {
			t.Errorf("%s: decideClosed(%s) = %v, want %v", test.what, test.value, got, test.want)
		}
	}
}

func TestDecideValueIntervals(t *testing.T) {
	p := pred(t, "p >= 0 and p < 10")
	value := val(t, "x")
	bindings := Bindings{}
	setName(t, value, "x", bindings, 1)
	tests := []struct {
		name     string
		interval Interval
		want     Decision
	}{
		{"inside with exact open endpoint", Interval{Lo: 0, Hi: 10, HiOpen: true}, True},
		{"outside above", Interval{Lo: 10, Hi: 12}, False},
		{"overlaps boundary", Interval{Lo: 9, Hi: 11}, Unknown},
	}
	for _, test := range tests {
		got := decideValue("p", p, value, map[Key]Interval{{ID: 1}: test.interval}, bindings)
		if got != test.want {
			t.Errorf("%s: got %v, want %v", test.name, got, test.want)
		}
	}
	plus := val(t, "x + 1")
	setName(t, plus, "x", bindings, 1)
	if got := decideValue("p", pred(t, "p < 10"), plus, map[Key]Interval{{ID: 1}: {Lo: 0, Hi: 8}}, bindings); got != True {
		t.Errorf("arithmetic over a bounded name: got %v, want True", got)
	}
	product := val(t, "x * y")
	setName(t, product, "x", bindings, 1)
	setName(t, product, "y", bindings, 2)
	if got := decideValue("p", pred(t, "p < 100"), product, map[Key]Interval{{ID: 1}: {Lo: 1, Hi: 2}, {ID: 2}: {Lo: 3, Hi: 4}}, bindings); got != Unknown {
		t.Errorf("nonlinear interval multiplication: got %v, want Unknown", got)
	}
	double := val(t, "x * 2")
	setName(t, double, "x", bindings, 1)
	if got := decideValue("p", pred(t, "p < 100"), double, map[Key]Interval{{ID: 1}: {Lo: 1, Hi: 3}}, bindings); got != True {
		t.Errorf("closed-side multiplication: got %v, want True", got)
	}
}

func TestIntervalArithmeticDropsUnsafeEdges(t *testing.T) {
	value := val(t, "i + 9007199254740992")
	demand := pred(t, "9007199254740992 < j")
	bindings := Bindings{}
	setName(t, value, "i", bindings, 1)
	if got := decideValue("j", demand, value, map[Key]Interval{{ID: 1}: {Lo: 1, Hi: math.Inf(1)}}, bindings); got != Unknown {
		t.Fatalf("unsafe interval addition: got %v, want Unknown", got)
	}

	product := val(t, "i * 9007199254740991")
	productDemand := pred(t, "j > 0")
	setName(t, product, "i", bindings, 1)
	if got := decideValue("j", productDemand, product, map[Key]Interval{{ID: 1}: {Lo: -2, Hi: 3}}, bindings); got != Unknown {
		t.Fatalf("product past the safe integer range: got %v, want Unknown", got)
	}

	for _, tc := range []struct {
		expr string
		want Decision
	}{
		{"i + 2", True},
		{"i - 2", True},
		{"i * 2", True},
	} {
		value := val(t, tc.expr)
		setName(t, value, "i", bindings, 1)
		if got := decideValue("j", pred(t, "j >= -4 and j <= 8"), value, map[Key]Interval{{ID: 1}: {Lo: 0, Hi: 3}}, bindings); got != tc.want {
			t.Errorf("in-range %s: got %v, want %v", tc.expr, got, tc.want)
		}
	}
}

// An infinite edge times zero is NaN. A NaN edge must leave the comparison
// Unknown, never prove a bound.
func TestIntervalProductWithInfiniteEdgeProvesNothingFalse(t *testing.T) {
	value := val(t, "i * k")
	bindings := Bindings{}
	setName(t, value, "i", bindings, 1)
	setName(t, value, "k", bindings, 2)
	env := map[Key]Interval{{ID: 1}: {Lo: 0, Hi: 0}, {ID: 2}: {Lo: 5, Hi: math.Inf(1)}}
	if got := decideValue("j", pred(t, "j > 0"), value, env, bindings); got == True {
		t.Errorf("[0,0] * [5,+Inf): got True, want it not proved")
	}
}

func TestDivisionByZeroDoesNotProveBounds(t *testing.T) {
	value := val(t, "i / 0")
	bindings := Bindings{}
	setName(t, value, "i", bindings, 1)
	if got := decideValue("p", pred(t, "p > 0"), value, map[Key]Interval{{ID: 1}: {Lo: 1, Hi: 3}}, bindings); got != Unknown {
		t.Errorf("i / 0: got %v, want Unknown", got)
	}
}

func TestDecideSymbolicRangeEnd(t *testing.T) {
	rangeEnd := val(t, "Array.length(xs)")
	interval := Interval{Lo: 0, Hi: math.Inf(1), HiOpen: true, HiExpr: rangeEnd}
	tests := []struct {
		name      string
		predicate string
		want      Decision
	}{
		{"numeric bound below symbolic end is unknown", "i < 8", Unknown},
		{"numeric upper comparison is unknown", "i <= 0", Unknown},
		{"closed lower bound proves nonnegative", "i >= 0", True},
		{"exact symbolic upper bound is proved", "i < Array.length(xs)", True},
	}
	for _, test := range tests {
		predicate := pred(t, test.predicate)
		bindings := Bindings{}
		setName(t, predicate, "i", bindings, 1)
		setName(t, predicate, "xs", bindings, 2)
		setName(t, rangeEnd, "xs", bindings, 2)
		got := DecidePredicateEnv(predicate, map[Key]Interval{{ID: 1}: interval}, bindings)
		if got != test.want {
			t.Errorf("%s: got %v, want %v", test.name, got, test.want)
		}
	}
}

// A name that shadows another is a different binding: an array bound on the
// outer xs must not prove the inner xs in bounds, even though the two spell the
// same. The checker records the binding id of each occurrence; here the two xs
// get different ids and the comparison must not match, while the shared Array
// name keeps id 0 in both.
func TestDecideShadowedArrayName(t *testing.T) {
	rangeEnd := val(t, "Array.length(xs)")
	interval := Interval{Lo: 0, Hi: math.Inf(1), HiOpen: true, HiExpr: rangeEnd}
	predicate := pred(t, "i < Array.length(xs)")

	bindings := Bindings{}
	setName(t, rangeEnd, "xs", bindings, 1)
	setName(t, predicate, "xs", bindings, 2)
	setName(t, predicate, "i", bindings, 3)

	if got := DecidePredicateEnv(predicate, map[Key]Interval{{ID: 3}: interval}, bindings); got != Unknown {
		t.Errorf("shadowed xs: got %v, want Unknown", got)
	}
}

// setName assigns id to every name spelled name in x, so a test can give two
// occurrences of one spelling different binding identities.
func setName(t *testing.T, x syntax.Expr, name string, bindings Bindings, id int) {
	t.Helper()
	switch n := x.(type) {
	case *syntax.Name:
		if n.Text == name {
			bindings[n] = id
		}
	case *syntax.Select:
		setName(t, n.Value, name, bindings, id)
	case *syntax.Call:
		setName(t, n.Function, name, bindings, id)
		for _, arg := range n.Arguments {
			setName(t, arg, name, bindings, id)
		}
	case *syntax.Unary:
		setName(t, n.Operand, name, bindings, id)
	case *syntax.Binary:
		setName(t, n.Left, name, bindings, id)
		setName(t, n.Right, name, bindings, id)
	}
}

// Entails decides the propositional implication over atoms (design.md#implication): the same
// atom, `A and B` gives A, and A gives `A or B`. Names compare by binding
// identity, never spelling.
func TestEntails(t *testing.T) {
	atom := func(name string) syntax.Expr {
		return &syntax.Call{Function: &syntax.Name{Text: name}}
	}
	facts := []syntax.Expr{atom("a"), atom("b")}

	if !Entails(atom("a"), facts, nil, Typing{}) {
		t.Error("a known atom must entail itself")
	}
	if Entails(atom("c"), facts, nil, Typing{}) {
		t.Error("an unknown atom must not be entailed")
	}
	// A gives A or B.
	disjunction := &syntax.Binary{Operator: syntax.Or, Left: atom("a"), Right: atom("c")}
	if !Entails(disjunction, facts, nil, Typing{}) {
		t.Error("a known disjunct must entail its disjunction")
	}
	// A and B gives A (and B).
	conjunction := &syntax.Binary{Operator: syntax.And, Left: atom("a"), Right: atom("b")}
	if !Entails(atom("a"), []syntax.Expr{conjunction}, nil, Typing{}) {
		t.Error("a conjunction must give each conjunct")
	}
	if !Entails(atom("b"), []syntax.Expr{conjunction}, nil, Typing{}) {
		t.Error("a conjunction must give its right conjunct")
	}
	// A nested conjunction `A and (B and C)` gives every conjunct, transitively.
	nested := &syntax.Binary{Operator: syntax.And, Left: atom("a"), Right: &syntax.Binary{Operator: syntax.And, Left: atom("b"), Right: atom("c")}}
	if !Entails(atom("c"), []syntax.Expr{nested}, nil, Typing{}) {
		t.Error("a nested conjunction must give its innermost conjunct")
	}
	if !Entails(atom("b"), []syntax.Expr{nested}, nil, Typing{}) {
		t.Error("a nested conjunction must give its middle conjunct")
	}
	// A and B is met when both conjuncts are known.
	if !Entails(conjunction, facts, nil, Typing{}) {
		t.Error("a conjunction with both conjuncts known must be entailed")
	}
	withUnknown := &syntax.Binary{Operator: syntax.And, Left: atom("a"), Right: atom("c")}
	if Entails(withUnknown, facts, nil, Typing{}) {
		t.Error("a conjunction with an unknown conjunct must not be entailed")
	}
	withA := &syntax.Binary{Operator: syntax.Or, Left: atom("a"), Right: atom("b")}
	if Entails(conjunction, []syntax.Expr{withA}, nil, Typing{}) {
		t.Error("a disjunction must not prove a conjunction")
	}
}

// Congruence closure proves equality by transitivity and function congruence
// (design.md#refinement-decider): from the two rootAfterUnion results and
// the equality of the old roots, the two post-union walks are equal. This is
// the equality half of the unionKeepsEquiv lemma in
// program/compiler/types/lemmas/unifier.quill (the step that waits on slice 3).
func TestEntailsCongruence(t *testing.T) {
	facts := []syntax.Expr{
		val(t, "findRoot(linkUnion(links, a, b), x, fuel + 1) == rootIfMerged(findRoot(links, x, fuel), a, b)"),
		val(t, "findRoot(linkUnion(links, a, b), y, fuel + 1) == rootIfMerged(findRoot(links, y, fuel), a, b)"),
		val(t, "findRoot(links, x, fuel) == findRoot(links, y, fuel)"),
	}
	demand := val(t, "findRoot(linkUnion(links, a, b), x, fuel + 1) == findRoot(linkUnion(links, a, b), y, fuel + 1)")
	if !Entails(demand, facts, nil, Typing{Pure: func(*syntax.Call) bool { return true }, NoFloat: intTyping.NoFloat}) {
		t.Error("congruence must prove the two post-union roots equal")
	}
}

// The equality/difference-bound exchange (design.md#refinement-decider): an equality
// between two lengths substitutes one side for the other inside a bound, so the
// inner Array.at index of cellAt in program/compiler/types/lemmas/closure.quill
// is in bounds.
func TestEntailsEqualityBoundExchange(t *testing.T) {
	facts := []syntax.Expr{
		val(t, "Array.length(Array.at(rows, i)) == Array.length(rows)"),
		val(t, "0 <= j"),
		val(t, "j < Array.length(rows)"),
	}
	demand := val(t, "j < Array.length(Array.at(rows, i))")
	bindings := Bindings{}
	for _, expr := range append(facts, demand) {
		setName(t, expr, "j", bindings, 1)
		setName(t, expr, "rows", bindings, 2)
		setName(t, expr, "i", bindings, 3)
	}
	if !Entails(demand, facts, bindings, Typing{Pure: func(*syntax.Call) bool { return true }, NoFloat: intTyping.NoFloat}) {
		t.Error("an equality between lengths must substitute into the bound")
	}
}

// Difference bounds decide arithmetic from a comparison fact: `0 <= j` gives
// `0 <= j + 1`.
func TestEntailsArithmetic(t *testing.T) {
	facts := []syntax.Expr{val(t, "0 <= j")}
	demand := val(t, "0 <= j + 1")
	bindings := Bindings{}
	setName(t, facts[0], "j", bindings, 1)
	setName(t, demand, "j", bindings, 1)
	if !Entails(demand, facts, bindings, Typing{}) {
		t.Error("0 <= j must entail 0 <= j + 1")
	}
}

func TestEntailsArithmeticWithSymbolicUpperBound(t *testing.T) {
	facts := []syntax.Expr{
		val(t, "0 <= j"),
		val(t, "j < Array.length(xs)"),
	}
	demand := val(t, "0 <= j + 1")
	bindings := Bindings{}
	for _, expr := range append(facts, demand) {
		setName(t, expr, "j", bindings, 1)
		setName(t, expr, "xs", bindings, 2)
		setName(t, expr, "Array", bindings, 3)
	}
	if !Entails(demand, facts, bindings, Typing{}) {
		t.Error("a symbolic upper bound must not hide the numeric lower bound used by arithmetic")
	}
}

func TestEntailsSymbolicLowerKeepsNumericLowerBound(t *testing.T) {
	facts := []syntax.Expr{
		val(t, "0 <= j"),
		val(t, "j >= Array.length(xs)"),
	}
	demand := val(t, "0 <= j + 1")
	bindings := Bindings{}
	for _, expr := range append(facts, demand) {
		setName(t, expr, "j", bindings, 1)
		setName(t, expr, "xs", bindings, 2)
		setName(t, expr, "Array", bindings, 3)
	}
	if !Entails(demand, facts, bindings, Typing{}) {
		t.Error("a symbolic lower fact must not drop the known numeric lower bound used by arithmetic")
	}
}

// Congruence must not leak into atoms: from `x == y` and a check `isPublic(x)`
// the decider must not prove `isPublic(y)`, because a check reads external state
// (design.md#fact-atoms). Atoms match by binding identity, never by congruence.
func TestEntailsCongruenceDoesNotEquateChecks(t *testing.T) {
	facts := []syntax.Expr{
		val(t, "x == y"),
		val(t, "isPublic(x)"),
	}
	demand := val(t, "isPublic(y)")
	if Entails(demand, facts, nil, Typing{}) {
		t.Error("an equality of arguments must not equate two check atoms")
	}
}

func TestEntailsReciprocalBoundsGiveCongruence(t *testing.T) {
	facts := []syntax.Expr{
		val(t, "a <= b"),
		val(t, "b <= a"),
	}
	demand := val(t, "f(a) == f(b)")
	bindings := Bindings{}
	for _, expr := range append(facts, demand) {
		setName(t, expr, "a", bindings, 1)
		setName(t, expr, "b", bindings, 2)
		setName(t, expr, "f", bindings, 3)
	}
	if !Entails(demand, facts, bindings, Typing{Pure: func(*syntax.Call) bool { return true }, NoFloat: intTyping.NoFloat}) {
		t.Error("reciprocal non-strict bounds must prove congruent applications equal")
	}
}

func TestEntailsImpureCallsDoNotCongruence(t *testing.T) {
	facts := []syntax.Expr{val(t, "x == y")}
	demand := val(t, "sample(x) == sample(y)")
	bindings := Bindings{}
	for _, expr := range append(facts, demand) {
		setName(t, expr, "x", bindings, 1)
		setName(t, expr, "y", bindings, 2)
		setName(t, expr, "sample", bindings, 3)
	}
	if Entails(demand, facts, bindings, Typing{Pure: func(*syntax.Call) bool { return false }}) {
		t.Error("impure calls must not be equated by congruence")
	}
}

func TestEntailsLessEqualSymbolicBoundIsClosed(t *testing.T) {
	facts := []syntax.Expr{
		val(t, "0 <= j"),
		val(t, "j <= Array.length(xs)"),
	}
	demand := val(t, "j < Array.length(xs)")
	bindings := Bindings{}
	for _, expr := range append(facts, demand) {
		setName(t, expr, "j", bindings, 1)
		setName(t, expr, "xs", bindings, 2)
		setName(t, expr, "Array", bindings, 3)
	}
	if Entails(demand, facts, bindings, Typing{}) {
		t.Error("a closed upper bound must not prove a strict comparison")
	}
}

func TestEntailsClosedSymbolicUpperBoundKeepsEqualityPossible(t *testing.T) {
	facts := []syntax.Expr{val(t, "i <= n")}
	bindings := Bindings{}
	for _, expr := range facts {
		setName(t, expr, "i", bindings, 1)
		setName(t, expr, "n", bindings, 2)
	}
	for _, source := range []string{"i >= n", "i == n"} {
		demand := val(t, source)
		setName(t, demand, "i", bindings, 1)
		setName(t, demand, "n", bindings, 2)
		if Entails(demand, facts, bindings, Typing{}) {
			t.Errorf("i <= n must not disprove %s", source)
		}
	}
}

func TestEntailsKeepsMultipleSymbolicUpperBounds(t *testing.T) {
	facts := []syntax.Expr{val(t, "0 <= i"), val(t, "i <= n")}
	demand := val(t, "i <= n")
	bindings := Bindings{}
	for _, expr := range append(facts, demand) {
		setName(t, expr, "i", bindings, 1)
		setName(t, expr, "n", bindings, 2)
	}
	if !Entails(demand, facts, bindings, Typing{}) {
		t.Error("the symbolic upper bound must survive an existing lower bound")
	}
}

// intTyping makes every name and call an int, as a test over int names needs.
var intTyping = Typing{IsInt: func(syntax.Expr) bool { return true }, NoFloat: func(syntax.Expr) bool { return true }}

// A step that cancels (x + 1) - 1 is exact only for an int: a float rounds, so
// `x < 0 and 0 <= (x + 1) - 1` is satisfiable for x = -5e-324. The facts must not
// become contradictory unless the types make x an int.
func TestZeroSumOffsetNeedsIntBase(t *testing.T) {
	facts := []syntax.Expr{pred(t, "x < 0 and 0 <= (x + 1) - 1")}
	demand := pred(t, "1 < 0")
	if Entails(demand, facts, nil, Typing{}) {
		t.Error("untyped offsets cancelled: facts about a float proved a false goal")
	}
	allInt := Typing{IsInt: func(syntax.Expr) bool { return true }}
	if !Entails(demand, facts, nil, allInt) {
		t.Error("for an int the facts are contradictory by the int contract and prove any goal")
	}
}

// decideClosed decides predicate with the binder replaced by a closed value.
func decideClosed(binder string, predicate, value syntax.Expr) Decision {
	return decideValue(binder, predicate, value, nil, nil)
}

// decideValue decides predicate with each use of the binder replaced by value, over the
// intervals env holds for the names value reads.
func decideValue(binder string, predicate, value syntax.Expr, env map[Key]Interval, bindings Bindings) Decision {
	return DecidePredicateEnv(replaceBinder(predicate, binder, value), env, bindings)
}

func replaceBinder(x syntax.Expr, binder string, value syntax.Expr) syntax.Expr {
	switch n := x.(type) {
	case *syntax.Name:
		if n.Text == binder {
			return value
		}
	case *syntax.Unary:
		return &syntax.Unary{ExprInfo: n.ExprInfo, Operator: n.Operator, Operand: replaceBinder(n.Operand, binder, value)}
	case *syntax.Binary:
		return &syntax.Binary{ExprInfo: n.ExprInfo, Operator: n.Operator, Left: replaceBinder(n.Left, binder, value), Right: replaceBinder(n.Right, binder, value), Identity: n.Identity}
	case *syntax.Select:
		inner := replaceBinder(n.Value, binder, value)
		if record, ok := inner.(*syntax.RecordExpr); ok {
			for _, field := range record.Fields {
				if field.Name == n.Field {
					return field.Value
				}
			}
		}
		return &syntax.Select{ExprInfo: n.ExprInfo, Value: inner, Field: n.Field}
	case *syntax.Call:
		arguments := make([]syntax.Expr, len(n.Arguments))
		for i, argument := range n.Arguments {
			arguments[i] = replaceBinder(argument, binder, value)
		}
		return &syntax.Call{ExprInfo: n.ExprInfo, Function: replaceBinder(n.Function, binder, value), Arguments: arguments}
	}
	return x
}

// An int is never -0 (design.md#equality-and-identity): the emitter writes int
// negation as 0 - a and adds a zero to a product, so JavaScript computes +0
// where binary64 negation and multiplication give -0. A float keeps its -0.
func TestClosedValueIntIsNeverNegativeZero(t *testing.T) {
	tests := []struct {
		expr         string
		negativeZero bool
	}{
		{"-0", false},
		{"0 * (-3)", false},
		{"-(2 - 2)", false},
		{"-0.0", true},
		{"0.0 * (-3.0)", true},
	}
	for _, test := range tests {
		got, ok := ClosedValue(val(t, test.expr))
		if !ok || got != 0 {
			t.Fatalf("ClosedValue(%s) = %v, %v; want a zero", test.expr, got, ok)
		}
		if math.Signbit(got) != test.negativeZero {
			t.Errorf("ClosedValue(%s) has sign bit %v, want %v", test.expr, math.Signbit(got), test.negativeZero)
		}
	}
}
