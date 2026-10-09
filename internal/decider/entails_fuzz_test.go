package decider

import (
	"fmt"
	"math/rand/v2"
	"strconv"
	"strings"
	"testing"

	"quill/internal/syntax"
)

// The enumeration test holds Entails to ground truth. When the decider proves a
// demand from some facts, the demand must hold in every assignment that
// satisfies those facts. The assignments are a finite box: integer names take
// -5..5 and array lengths take 0..5. A counterexample inside the box is a real
// wrong proof, because the decider claims the demand for every integer. A demand
// that fails only outside the box goes unseen, so the test never reports a false
// failure, but it can miss one. Entails returning false is not checked, since the
// decider is allowed to be incomplete.

const (
	fuzzCases = 20000
	fuzzIntLo = -5
	fuzzIntHi = 5
	fuzzLenHi = 5
)

// choices is the source of every random decision in a case. The seeded test
// draws from a PRNG, and the native fuzz target draws from the fuzzer's bytes, so
// both build cases with one generator.
type choices interface {
	intn(n int) int
}

type seeded struct{ r *rand.Rand }

func (s seeded) intn(n int) int { return s.r.IntN(n) }

// bytesChoices takes one byte per decision. Past the end of the input it returns
// 0, so a short input still builds a valid case.
type bytesChoices struct {
	data []byte
	pos  int
}

func (b *bytesChoices) intn(n int) int {
	if b.pos >= len(b.data) {
		return 0
	}
	v := int(b.data[b.pos]) % n
	b.pos++
	return v
}

var (
	fuzzIntNames   = []string{"x", "y", "z"}
	fuzzArrayNames = []string{"xs", "ys"}
	fuzzIDs        = map[string]int{"x": 1, "y": 2, "z": 3, "xs": 4, "ys": 5}
	fuzzRelations  = []syntax.Kind{syntax.Less, syntax.LessEqual, syntax.Greater, syntax.GreaterEqual, syntax.Equal}
)

// fuzzGen builds expressions in the forms the checker passes to Entails: a
// comparison of a variable, a constant, a sum with a constant, or Array.length of
// a name, joined by and and or. Each name occurrence gets the binding id of its
// name, as the checker records it.
type fuzzGen struct {
	c        choices
	ints     []string
	arrays   []string
	bindings Bindings
}

func (g *fuzzGen) name(text string) syntax.Expr {
	n := &syntax.Name{Text: text, Kind: syntax.LowerName}
	g.bindings[n] = fuzzIDs[text]
	return n
}

func (g *fuzzGen) constant(v int) syntax.Expr {
	if v < 0 {
		return &syntax.Unary{Operator: syntax.Minus, Operand: intLiteral(-v)}
	}
	return intLiteral(v)
}

func (g *fuzzGen) randomConstant() syntax.Expr {
	biased := [...]int{-6, -5, -4, -1, 0, 1, 4, 5, 6}
	if g.c.intn(2) == 0 {
		return g.constant(biased[g.c.intn(len(biased))])
	}
	return g.constant(fuzzIntLo + g.c.intn(fuzzIntHi-fuzzIntLo+1))
}

func intLiteral(v int) syntax.Expr {
	return &syntax.Literal{Kind: syntax.IntLit, Value: strconv.Itoa(v)}
}

func (g *fuzzGen) length(array string) syntax.Expr {
	function := &syntax.Select{Value: &syntax.Name{Text: "Array", Kind: syntax.UpperName}, Field: "length"}
	return &syntax.Call{Function: function, Arguments: []syntax.Expr{g.name(array)}}
}

// base is one of the three things a comparison sides on: a variable, a constant
// or an array length.
func (g *fuzzGen) base() syntax.Expr {
	switch g.c.intn(3) {
	case 0:
		return g.name(g.ints[g.c.intn(len(g.ints))])
	case 1:
		return g.constant(fuzzIntLo + g.c.intn(fuzzIntHi-fuzzIntLo+1))
	default:
		return g.length(g.arrays[g.c.intn(len(g.arrays))])
	}
}

// term is a base, or a base plus or minus a constant.
func (g *fuzzGen) term() syntax.Expr {
	b := g.base()
	if g.c.intn(2) == 0 {
		return b
	}
	op := syntax.Plus
	if g.c.intn(2) == 0 {
		op = syntax.Minus
	}
	return &syntax.Binary{Operator: op, Left: b, Right: g.randomConstant()}
}

func (g *fuzzGen) atom() syntax.Expr {
	return &syntax.Binary{Operator: fuzzRelations[g.c.intn(len(fuzzRelations))], Left: g.term(), Right: g.term()}
}

// formula is an atom, or an and or an or of two formulas one level shallower.
func (g *fuzzGen) formula(depth int) syntax.Expr {
	if depth == 0 || g.c.intn(3) == 0 {
		return g.atom()
	}
	op := syntax.And
	if g.c.intn(2) == 0 {
		op = syntax.Or
	}
	return &syntax.Binary{Operator: op, Left: g.formula(depth - 1), Right: g.formula(depth - 1)}
}

// fuzzCase is one generated question: do the facts entail the demand?
type fuzzCase struct {
	facts    []syntax.Expr
	demand   syntax.Expr
	bindings Bindings
	ints     []string
	arrays   []string
	pure     bool
}

func newFuzzCase(c choices) fuzzCase {
	g := &fuzzGen{c: c, bindings: Bindings{}}
	g.ints = fuzzIntNames[:2+c.intn(2)]
	g.arrays = fuzzArrayNames[:1+c.intn(2)]
	pure := c.intn(2) == 0
	facts := make([]syntax.Expr, c.intn(5))
	for i := range facts {
		facts[i] = g.formula(1)
	}
	return fuzzCase{facts: facts, demand: g.formula(2), bindings: g.bindings, ints: g.ints, arrays: g.arrays, pure: pure}
}

// fuzzSlot is one free variable of a case and the box its values range over.
type fuzzSlot struct {
	name   string
	array  bool
	lo, hi int
}

func (fc fuzzCase) slots() []fuzzSlot {
	slots := make([]fuzzSlot, 0, len(fc.ints)+len(fc.arrays))
	for _, name := range fc.ints {
		slots = append(slots, fuzzSlot{name: name, lo: fuzzIntLo, hi: fuzzIntHi})
	}
	for _, name := range fc.arrays {
		slots = append(slots, fuzzSlot{name: name, array: true, lo: 0, hi: fuzzLenHi})
	}
	return slots
}

// checkFuzzCase builds one case and asks the decider. It reports whether the
// decider proved the demand, and a description of the counterexample when a
// proved demand fails in the box. An empty failure means the case is sound.
func checkFuzzCase(c choices) (proved bool, failure string, satisfiable bool) {
	fc := newFuzzCase(c)
	pureCall := func(*syntax.Call) bool { return fc.pure }
	assignment, found, satisfiable := fc.counterexample()
	if !Entails(fc.demand, fc.facts, fc.bindings, Typing{Pure: pureCall, IsInt: fc.isInt, NoFloat: fc.isInt}) {
		return false, "", satisfiable
	}
	if !found {
		return true, "", satisfiable
	}
	return true, fmt.Sprintf("Entails proved a demand that fails:\n  facts: %s\n  demand: %s\n  assignment: %s",
		showExprs(fc.facts), showExpr(fc.demand), assignment), satisfiable
}

// counterexample walks every assignment in the box, in odometer order, and
// returns the first that satisfies every fact and falsifies the demand.
func (fc fuzzCase) counterexample() (string, bool, bool) {
	slots := fc.slots()
	index := make(map[string]int, len(slots))
	for i, s := range slots {
		index[s.name] = i
	}
	facts := make([]fuzzBool, len(fc.facts))
	for i, fact := range fc.facts {
		facts[i] = compileBool(fact, index)
	}
	demand := compileBool(fc.demand, index)

	values := make([]int, len(slots))
	for i, s := range slots {
		values[i] = s.lo
	}
	satisfiable := false
	for {
		if holdsAll(facts, values) {
			satisfiable = true
			if !demand(values) {
				return describeAssignment(slots, values), true, true
			}
		}
		i := 0
		for ; i < len(slots); i++ {
			if values[i] < slots[i].hi {
				values[i]++
				break
			}
			values[i] = slots[i].lo
		}
		if i == len(slots) {
			return "", false, satisfiable
		}
	}
}

func holdsAll(facts []fuzzBool, values []int) bool {
	for _, fact := range facts {
		if !fact(values) {
			return false
		}
	}
	return true
}

func describeAssignment(slots []fuzzSlot, values []int) string {
	parts := make([]string, len(slots))
	for i, s := range slots {
		if s.array {
			parts[i] = fmt.Sprintf("Array.length(%s)=%d", s.name, values[i])
		} else {
			parts[i] = fmt.Sprintf("%s=%d", s.name, values[i])
		}
	}
	return strings.Join(parts, " ")
}

// fuzzInt and fuzzBool are the interpreter's compiled forms. Each reads the
// assignment by slot index and nothing from the decider.
type (
	fuzzInt  func(values []int) int
	fuzzBool func(values []int) bool
)

// compileBool and compileInt turn the forms the generator emits into closures
// over an assignment. An unknown form panics, because it means the generator and
// the interpreter disagree, which is a bug in this file.
func compileBool(x syntax.Expr, index map[string]int) fuzzBool {
	binary, ok := x.(*syntax.Binary)
	if !ok {
		panic(fmt.Sprintf("interpreter: unsupported predicate form %s", showExpr(x)))
	}
	if binary.Operator == syntax.And || binary.Operator == syntax.Or {
		left, right := compileBool(binary.Left, index), compileBool(binary.Right, index)
		if binary.Operator == syntax.And {
			return func(v []int) bool { return left(v) && right(v) }
		}
		return func(v []int) bool { return left(v) || right(v) }
	}
	left, right := compileInt(binary.Left, index), compileInt(binary.Right, index)
	switch binary.Operator {
	case syntax.Less:
		return func(v []int) bool { return left(v) < right(v) }
	case syntax.LessEqual:
		return func(v []int) bool { return left(v) <= right(v) }
	case syntax.Greater:
		return func(v []int) bool { return left(v) > right(v) }
	case syntax.GreaterEqual:
		return func(v []int) bool { return left(v) >= right(v) }
	case syntax.Equal:
		return func(v []int) bool { return left(v) == right(v) }
	}
	panic(fmt.Sprintf("interpreter: unsupported relation in %s", showExpr(x)))
}

func compileInt(x syntax.Expr, index map[string]int) fuzzInt {
	switch n := x.(type) {
	case *syntax.Literal:
		value, err := strconv.Atoi(n.Value)
		if err != nil {
			panic(fmt.Sprintf("interpreter: literal %q: %v", n.Value, err))
		}
		return func([]int) int { return value }
	case *syntax.Name:
		i := slotOf(n.Text, index)
		return func(v []int) int { return v[i] }
	case *syntax.Unary:
		operand := compileInt(n.Operand, index)
		return func(v []int) int { return -operand(v) }
	case *syntax.Binary:
		left, right := compileInt(n.Left, index), compileInt(n.Right, index)
		switch n.Operator {
		case syntax.Plus:
			return func(v []int) int { return left(v) + right(v) }
		case syntax.Minus:
			return func(v []int) int { return left(v) - right(v) }
		}
	case *syntax.Call:
		function, ok := n.Function.(*syntax.Select)
		if ok && function.Field == "length" && len(n.Arguments) == 1 {
			if array, ok := n.Arguments[0].(*syntax.Name); ok {
				i := slotOf(array.Text, index)
				return func(v []int) int { return v[i] }
			}
		}
	}
	panic(fmt.Sprintf("interpreter: unsupported integer form %s", showExpr(x)))
}

func slotOf(name string, index map[string]int) int {
	i, ok := index[name]
	if !ok {
		panic(fmt.Sprintf("interpreter: name %q is not a slot of this case", name))
	}
	return i
}

// showExpr prints a generated expression in Quill's surface syntax, so a
// counterexample reads as the source the reader would write.
func showExpr(x syntax.Expr) string {
	switch n := x.(type) {
	case *syntax.Name:
		return n.Text
	case *syntax.Literal:
		return n.Value
	case *syntax.Unary:
		return "-" + showExpr(n.Operand)
	case *syntax.Binary:
		return "(" + showExpr(n.Left) + " " + operatorText(n.Operator) + " " + showExpr(n.Right) + ")"
	case *syntax.Call:
		return showExpr(n.Function) + "(" + showExpr(n.Arguments[0]) + ")"
	case *syntax.Select:
		return showExpr(n.Value) + "." + n.Field
	}
	return fmt.Sprintf("%T", x)
}

func showExprs(xs []syntax.Expr) string {
	if len(xs) == 0 {
		return "(none)"
	}
	parts := make([]string, len(xs))
	for i, x := range xs {
		parts[i] = showExpr(x)
	}
	return strings.Join(parts, ", ")
}

func operatorText(op syntax.Kind) string {
	switch op {
	case syntax.Less:
		return "<"
	case syntax.LessEqual:
		return "<="
	case syntax.Greater:
		return ">"
	case syntax.GreaterEqual:
		return ">="
	case syntax.Equal:
		return "=="
	case syntax.Plus:
		return "+"
	case syntax.Minus:
		return "-"
	case syntax.And:
		return "and"
	case syntax.Or:
		return "or"
	}
	return op.String()
}

// TestEntailsAgainstEnumeration runs a fixed seed, so the gate sees the same
// cases on every run.
func TestEntailsAgainstEnumeration(t *testing.T) {
	src := seeded{rand.New(rand.NewPCG(1, 2))}
	proved, failures, satisfiableCases := 0, 0, 0
	for range fuzzCases {
		ok, failure, satisfiable := checkFuzzCase(src)
		if satisfiable {
			satisfiableCases++
		}
		if ok {
			proved++
		}
		if failure != "" {
			failures++
			if failures <= 10 {
				t.Error(failure)
			}
		}
	}
	if failures > 10 {
		t.Errorf("%d counterexamples in all; the first 10 are above", failures)
	}
	t.Logf("cases=%d satisfiable=%d unsatisfiable=%d proved=%d counterexamples=%d", fuzzCases, satisfiableCases, fuzzCases-satisfiableCases, proved, failures)
	// Random facts prove about 5% of demands. The floor only guards against a
	// generator that stops reaching the decider's true answers.
	if proved < satisfiableCases/50 {
		t.Fatalf("only %d of %d satisfiable cases proved, below the 2%% floor", proved, satisfiableCases)
	}
}

// FuzzEntails runs the same generator from the fuzzer's bytes. `go test` runs
// only the seeds below; `go test -fuzz=FuzzEntails` searches further.
func FuzzEntails(f *testing.F) {
	f.Add([]byte{})
	f.Add([]byte{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12})
	f.Add([]byte{255, 0, 128, 64, 32, 16, 8, 4, 2, 1})
	f.Fuzz(func(t *testing.T, data []byte) {
		if _, failure, _ := checkFuzzCase(&bytesChoices{data: data}); failure != "" {
			t.Error(failure)
		}
	})
}

// isInt is the case's typing: every variable is an int and every call is an
// array length.
func (fc fuzzCase) isInt(x syntax.Expr) bool {
	switch n := x.(type) {
	case *syntax.Name:
		for _, name := range fc.ints {
			if name == n.Text {
				return true
			}
		}
	case *syntax.Call:
		return true
	}
	return false
}
