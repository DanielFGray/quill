// Package decider decides a refinement predicate at a flow point, so a value
// enters a refined type without Port.check when the predicate is provably true
// of it (design.md#refinement-decider). The fragment includes closed
// expressions and expressions over names with known intervals.
//
// Proof arithmetic is the emitted JavaScript's: a Quill int is a JavaScript
// Number, so a decimal literal rounds to IEEE-754 binary64 and +, -, * and
// negation run in binary64 (design.md#numbers-and-conditions). A proof holds of
// exactly the value the runtime computes.
//
// "Decide" is exact, never guessing: a predicate the fragment cannot fold to a
// constant is Unknown, and the checker treats Unknown exactly like NotProven,
// which is the existing diagnostic. Range information can prove more values,
// but only when the predicate holds for every value in the range
// (design.md#refined-types-are-nominal).
package decider

import (
	"math"
	"math/big"
	"sort"
	"strconv"
	"strings"

	"quill/internal/syntax"
)

// Decision is the outcome of deciding one predicate over one value.
type Decision int

// Interval bounds one name at a flow point. Open bounds preserve strict
// comparisons in refined parameter declarations.
type Interval struct {
	Lo, Hi         float64
	LoOpen, HiOpen bool
	HiExpr         syntax.Expr
	HiExprOpen     bool
	HiExprs        []SymbolicUpperBound
}

type SymbolicUpperBound struct {
	Expr syntax.Expr
	Open bool
}

const (
	// Unknown means the fragment cannot decide the predicate. Always sound.
	Unknown Decision = iota
	// True means the predicate holds of the value.
	True
	// False means the predicate does not hold; the value is rejected.
	False
)

// Bindings maps a name occurrence to the identity of the binding it refers to.
// The checker records every local name it resolves, so two occurrences of one
// binding carry one id and a shadowing binding carries a different one. A name
// with no entry is a top-level name or a name in a directly built test
// predicate; it compares equal to itself by text alone. The decider never
// equates names that bind different values.
type Bindings map[*syntax.Name]int

// Key identifies a value that interval bounds track: a bound name, or a field
// selection of one, `n.a.b`. Two selections are the same term when their base
// bindings and field paths are equal.
type Key struct {
	ID   int
	Path string
}

// KeyOf gives the key of a bound name or of a field selection whose base is one.
// Any other expression has no key.
func KeyOf(x syntax.Expr, bindings Bindings) (Key, bool) {
	switch n := x.(type) {
	case *syntax.Name:
		id, bound := bindings[n]
		return Key{ID: id}, bound
	case *syntax.Select:
		base, ok := KeyOf(n.Value, bindings)
		if !ok {
			return Key{}, false
		}
		if base.Path != "" {
			base.Path += "."
		}
		base.Path += n.Field
		return base, true
	}
	return Key{}, false
}

const maxSafeInt = 9007199254740991

// ClosedValue evaluates a closed numeric expression with emitted JavaScript
// Number arithmetic. It is used to read closed range endpoints. An int is never
// -0: the emitter writes int negation as 0 - a and adds a zero to a product, so
// a zero that comes from int literals is +0 where binary64 negation and
// multiplication would give -0. The checker rejects an expression that mixes int
// and float, so one int literal makes the whole expression int.
func ClosedValue(x syntax.Expr) (float64, bool) {
	v, ok := eval(x, "", 0, false)
	if v == 0 && hasIntLiteral(x) {
		return 0, ok
	}
	return v, ok
}

func hasIntLiteral(x syntax.Expr) bool {
	switch n := x.(type) {
	case *syntax.Literal:
		return n.Kind == syntax.IntLit
	case *syntax.Unary:
		return hasIntLiteral(n.Operand)
	case *syntax.Binary:
		return hasIntLiteral(n.Left) || hasIntLiteral(n.Right)
	}
	return false
}

// ExpressionInterval bounds an arithmetic expression using known name ranges.
func ExpressionInterval(x syntax.Expr, env map[Key]Interval, bindings Bindings) (Interval, bool) {
	v, ok := intervalValue(x, "", env, bindings)
	return v.bounds, ok
}

// DecidePredicateEnv decides a predicate over names with known intervals.
func DecidePredicateEnv(predicate syntax.Expr, env map[Key]Interval, bindings Bindings) Decision {
	return foldInterval(predicate, "", env, bindings)
}

func foldInterval(pred syntax.Expr, binder string, env map[Key]Interval, bindings Bindings) Decision {
	switch n := pred.(type) {
	case *syntax.Binary:
		switch n.Operator {
		case syntax.And:
			return and(foldInterval(n.Left, binder, env, bindings), foldInterval(n.Right, binder, env, bindings))
		case syntax.Or:
			return or(foldInterval(n.Left, binder, env, bindings), foldInterval(n.Right, binder, env, bindings))
		case syntax.Equal:
		case syntax.NotEqual:
		case syntax.Less:
		case syntax.LessEqual:
		case syntax.Greater:
		case syntax.GreaterEqual:
		default:
			return Unknown
		}
		l, lok := intervalValue(n.Left, binder, env, bindings)
		r, rok := intervalValue(n.Right, binder, env, bindings)
		if !lok || !rok {
			return Unknown
		}
		return compareIntervals(l, r, n.Operator, bindings)
	case *syntax.Unary:
		if n.Operator == syntax.Not {
			return not(foldInterval(n.Operand, binder, env, bindings))
		}
	}
	return Unknown
}

type numericInterval struct {
	bounds  Interval
	varying bool
	symbol  syntax.Expr
}

func intervalValue(x syntax.Expr, binder string, env map[Key]Interval, bindings Bindings) (numericInterval, bool) {
	if value, ok := ClosedValue(x); ok {
		return numericInterval{bounds: Interval{Lo: value, Hi: value}}, true
	}
	for _, bounds := range env {
		if hasUpperExpr(bounds, x, bindings) {
			return numericInterval{symbol: x}, true
		}
	}
	if key, bound := KeyOf(x, bindings); bound {
		bounds, ok := env[key]
		return numericInterval{bounds: bounds, varying: true}, ok
	}
	switch n := x.(type) {
	case *syntax.Unary:
		if n.Operator != syntax.Minus {
			return numericInterval{}, false
		}
		a, ok := intervalValue(n.Operand, binder, env, bindings)
		if !ok || a.symbol != nil {
			return numericInterval{}, false
		}
		bounds := Interval{Lo: -a.bounds.Hi, Hi: -a.bounds.Lo, LoOpen: a.bounds.HiOpen, HiOpen: a.bounds.LoOpen}
		return numericInterval{bounds: safeBounds(bounds), varying: a.varying}, true
	case *syntax.Binary:
		if n.Operator != syntax.Plus && n.Operator != syntax.Minus && n.Operator != syntax.Star {
			return numericInterval{}, false
		}
		a, aok := intervalValue(n.Left, binder, env, bindings)
		b, bok := intervalValue(n.Right, binder, env, bindings)
		if !aok || !bok || a.symbol != nil || b.symbol != nil {
			return numericInterval{}, false
		}
		if n.Operator == syntax.Star && a.varying && b.varying {
			return numericInterval{}, false
		}
		if n.Operator == syntax.Star && (symbolic(a) || symbolic(b)) {
			return numericInterval{}, false
		}
		if n.Operator == syntax.Plus {
			bounds := Interval{Lo: a.bounds.Lo + b.bounds.Lo, Hi: a.bounds.Hi + b.bounds.Hi, LoOpen: a.bounds.LoOpen || b.bounds.LoOpen, HiOpen: a.bounds.HiOpen || b.bounds.HiOpen}
			return numericInterval{bounds: safeBounds(bounds), varying: a.varying || b.varying}, true
		}
		if n.Operator == syntax.Minus {
			bounds := Interval{Lo: a.bounds.Lo - b.bounds.Hi, Hi: a.bounds.Hi - b.bounds.Lo, LoOpen: a.bounds.LoOpen || b.bounds.HiOpen, HiOpen: a.bounds.HiOpen || b.bounds.LoOpen}
			return numericInterval{bounds: safeBounds(bounds), varying: a.varying || b.varying}, true
		}
		products := []float64{a.bounds.Lo * b.bounds.Lo, a.bounds.Lo * b.bounds.Hi, a.bounds.Hi * b.bounds.Lo, a.bounds.Hi * b.bounds.Hi}
		lo, hi := products[0], products[0]
		for _, p := range products[1:] {
			if p < lo {
				lo = p
			}
			if p > hi {
				hi = p
			}
		}
		return numericInterval{bounds: safeBounds(Interval{Lo: lo, Hi: hi}), varying: a.varying || b.varying}, true
	}
	return numericInterval{}, false
}

// safeBounds drops an edge outside JavaScript's exact integer range. A proof
// may use a bound only when every runtime value represented by it stays exact.
// A closed expression is not bounded this way: it folds in binary64, the
// arithmetic the emitted JavaScript runs, so its value is the runtime value.
func safeBounds(bounds Interval) Interval {
	if bounds.Lo < -maxSafeInt || bounds.Lo > maxSafeInt {
		bounds.Lo, bounds.LoOpen = math.Inf(-1), false
	}
	if bounds.Hi < -maxSafeInt || bounds.Hi > maxSafeInt {
		bounds.Hi, bounds.HiOpen = math.Inf(1), false
	}
	return bounds
}

func compareIntervals(a, b numericInterval, op syntax.Kind, bindings Bindings) Decision {
	if op == syntax.Greater || op == syntax.GreaterEqual {
		reversed := syntax.Less
		if op == syntax.GreaterEqual {
			reversed = syntax.LessEqual
		}
		return compareIntervals(b, a, reversed, bindings)
	}
	if open, matches := symbolicUpperOpen(a.bounds, b.symbol, bindings); matches {
		switch op {
		case syntax.Less, syntax.LessEqual:
			if open || op == syntax.LessEqual {
				return True
			}
		case syntax.Greater, syntax.GreaterEqual:
			if open {
				return False
			}
		case syntax.Equal:
			if open {
				return False
			}
		case syntax.NotEqual:
			if open {
				return True
			}
		}
	}
	if symbolic(a) || symbolic(b) {
		// A known lower edge can prove 0 <= i even when i has a symbolic
		// upper edge. Other nonmatching comparisons need the unknown upper.
		if op == syntax.LessEqual && a.symbol == nil && b.symbol == nil && a.bounds.HiExpr == nil && a.bounds.Hi <= b.bounds.Lo {
			return True
		}
		return Unknown
	}
	x, y := a.bounds, b.bounds
	all, none := false, false
	switch op {
	case syntax.Less:
		all = x.Hi < y.Lo || (x.Hi == y.Lo && (x.HiOpen || y.LoOpen))
		none = x.Lo >= y.Hi
	case syntax.LessEqual:
		all = x.Hi <= y.Lo
		none = x.Lo > y.Hi || (x.Lo == y.Hi && (x.LoOpen || y.HiOpen))
	case syntax.Equal:
		all = x.Lo == x.Hi && y.Lo == y.Hi && x.Lo == y.Lo && !x.LoOpen && !x.HiOpen && !y.LoOpen && !y.HiOpen
		none = x.Hi < y.Lo || y.Hi < x.Lo
	case syntax.NotEqual:
		return not(compareIntervals(a, b, syntax.Equal, bindings))
	}
	if all {
		return True
	}
	if none {
		return False
	}
	return Unknown
}

func symbolicUpperOpen(bounds Interval, expr syntax.Expr, bindings Bindings) (bool, bool) {
	if expr == nil {
		return false, false
	}
	if bounds.HiExpr != nil && SameExpr(bounds.HiExpr, expr, bindings) {
		return bounds.HiExprOpen || bounds.HiOpen, true
	}
	for _, upper := range bounds.HiExprs {
		if SameExpr(upper.Expr, expr, bindings) {
			return upper.Open, true
		}
	}
	return false, false
}

func hasUpperExpr(bounds Interval, expr syntax.Expr, bindings Bindings) bool {
	_, found := symbolicUpperOpen(bounds, expr, bindings)
	return found
}

func symbolic(value numericInterval) bool {
	return value.bounds.HiExpr != nil || len(value.bounds.HiExprs) != 0 || value.symbol != nil
}

// SameExpr reports whether two expressions are the same value: structurally
// equal, with every name compared by the binding it refers to, never by its
// spelling. Two names with one text refer to one value only when neither is a
// shadowing binding (design.md#refinement-decider); the checker records that
// identity in bindings.
func SameExpr(left, right syntax.Expr, bindings Bindings) bool {
	switch a := left.(type) {
	case *syntax.Name:
		b, ok := right.(*syntax.Name)
		return ok && a.Text == b.Text && a.Module == b.Module && bindings[a] == bindings[b]
	case *syntax.Literal:
		b, ok := right.(*syntax.Literal)
		return ok && a.Kind == b.Kind && a.Value == b.Value
	case *syntax.Select:
		b, ok := right.(*syntax.Select)
		return ok && a.Field == b.Field && SameExpr(a.Value, b.Value, bindings)
	case *syntax.Call:
		b, ok := right.(*syntax.Call)
		if !ok || len(a.Arguments) != len(b.Arguments) || !SameExpr(a.Function, b.Function, bindings) {
			return false
		}
		for i := range a.Arguments {
			if !SameExpr(a.Arguments[i], b.Arguments[i], bindings) {
				return false
			}
		}
		return true
	case *syntax.Construct:
		b, ok := right.(*syntax.Construct)
		if !ok || len(a.Fields) != len(b.Fields) || !SameExpr(a.Constructor, b.Constructor, bindings) {
			return false
		}
		for i, field := range a.Fields {
			if field.Name != b.Fields[i].Name || !SameExpr(field.Value, b.Fields[i].Value, bindings) {
				return false
			}
		}
		return true
	case *syntax.RecordExpr:
		b, ok := right.(*syntax.RecordExpr)
		if !ok || (a.Overlay == nil) != (b.Overlay == nil) || (a.Overlay != nil && !SameExpr(a.Overlay, b.Overlay, bindings)) {
			return false
		}
		if !ok || (a.Base == nil) != (b.Base == nil) || len(a.Fields) != len(b.Fields) {
			return false
		}
		if a.Base != nil && !SameExpr(a.Base, b.Base, bindings) {
			return false
		}
		for _, field := range a.Fields {
			found := false
			for _, other := range b.Fields {
				if field.Name == other.Name {
					found = SameExpr(field.Value, other.Value, bindings)
					break
				}
			}
			if !found {
				return false
			}
		}
		return true
	case *syntax.Array:
		b, ok := right.(*syntax.Array)
		if !ok || len(a.Elements) != len(b.Elements) {
			return false
		}
		for i, element := range a.Elements {
			if element.Spread != b.Elements[i].Spread || !SameExpr(element.Value, b.Elements[i].Value, bindings) {
				return false
			}
		}
		return true
	case *syntax.Unary:
		b, ok := right.(*syntax.Unary)
		return ok && a.Operator == b.Operator && SameExpr(a.Operand, b.Operand, bindings)
	case *syntax.Binary:
		b, ok := right.(*syntax.Binary)
		return ok && a.Operator == b.Operator && SameExpr(a.Left, b.Left, bindings) && SameExpr(a.Right, b.Right, bindings)
	default:
		return false
	}
}

// eval folds a numeric expression as a JavaScript Number: an int or float literal rounds to
// IEEE-754 binary64, and +, - and * run in binary64. When bind is true, the
// name binder reads v; any other name and any call are unknown. There is no
// division: / is a float operation, not an int one (design.md#numbers-and-conditions),
// so a slash cannot appear in a well-typed closed int expression.
func eval(x syntax.Expr, binder string, v float64, bind bool) (float64, bool) {
	switch n := x.(type) {
	case *syntax.Literal:
		if n.Kind != syntax.IntLit && n.Kind != syntax.FloatLit {
			return 0, false
		}
		nv, err := strconv.ParseFloat(n.Value, 64)
		if err != nil {
			return 0, false
		}
		return nv, true
	case *syntax.Name:
		if bind && n.Text == binder {
			return v, true
		}
		return 0, false
	case *syntax.Unary:
		if n.Operator != syntax.Minus {
			return 0, false
		}
		o, ok := eval(n.Operand, binder, v, bind)
		return -o, ok
	case *syntax.Binary:
		switch n.Operator {
		case syntax.Plus:
			l, lo := eval(n.Left, binder, v, bind)
			r, ro := eval(n.Right, binder, v, bind)
			return l + r, lo && ro
		case syntax.Minus:
			l, lo := eval(n.Left, binder, v, bind)
			r, ro := eval(n.Right, binder, v, bind)
			return l - r, lo && ro
		case syntax.Star:
			l, lo := eval(n.Left, binder, v, bind)
			r, ro := eval(n.Right, binder, v, bind)
			return l * r, lo && ro
		}
	}
	return 0, false
}

func and(a, b Decision) Decision {
	if a == False || b == False {
		return False
	}
	if a == True && b == True {
		return True
	}
	return Unknown
}

// Entails reports whether demand follows from the known facts (design.md#implication):
// the same atom (by binding identity, never spelling), `A and B` gives A, A
// gives `A or B`, and `not C` gives the comparison C denies — the form a false
// branch records its condition in. Facts are atoms — a bool expression or a
// check call — so a conjunction in a fact contributes both of its conjuncts.
// On top of that
// propositional part, it decides equality by congruence closure and numeric
// comparisons by difference bounds, joined with each other
// (design.md#refinement-decider): from `a == b` the closure knows `f(a) == f(b)`
// and passes each derived equality between itself and the bounds, so an equality
// substitutes one side for the other inside a bound. The join is sound and
// incomplete. Alias expansion and result facts are the checker's concern and are
// folded into the facts before this runs, after the checker has first compared
// the demand by name.
func Entails(demand syntax.Expr, facts []syntax.Expr, bindings Bindings, typing Typing) bool {
	return entails(demand, facts, bindings, typing)
}

// Typing is what the decider cannot read from syntax, supplied by the checker.
// The zero value knows nothing: no call is pure, no term is an int and no term is
// known free of floats, so every rule that needs one stays off.
//
// The decider reasons over exact mathematical integers. It assumes the int
// contract: an int is a whole number within ±(2^53 - 1), always finite, so int
// arithmetic is exact and never NaN. A float or a term of unknown type has no such
// guarantee (design.md#numbers-and-conditions).
type Typing struct {
	// Pure reports whether a call is a value of its arguments, so two calls with
	// equal arguments are one term. An impure call is opaque.
	Pure func(*syntax.Call) bool
	// IsInt reports whether the checker's types make a name, a call or a member an
	// int. A literal's shape is not evidence: `x < 1` does not make x an int.
	IsInt func(syntax.Expr) bool
	// NoFloat reports whether the checker's types show that a name, a call or a
	// member holds no float, at any depth. Such a value equals itself.
	NoFloat func(syntax.Expr) bool
}

// isInt reports whether the types make x an int: a name, call or member the
// checker types as int, an int literal, or arithmetic over ints.
func (t Typing) isInt(x syntax.Expr) bool {
	switch n := x.(type) {
	case *syntax.Literal:
		return n.Kind == syntax.IntLit
	case *syntax.Binary:
		return arithmetic(n) && t.isInt(n.Left) && t.isInt(n.Right)
	case *syntax.Unary:
		return arithmetic(n) && t.isInt(n.Operand)
	}
	return t.IsInt != nil && t.IsInt(x)
}

// arithmetic reports whether x is a sum, a difference, a product or a negation.
func arithmetic(x syntax.Expr) bool {
	switch n := x.(type) {
	case *syntax.Binary:
		return n.Operator == syntax.Plus || n.Operator == syntax.Minus || n.Operator == syntax.Star
	case *syntax.Unary:
		return n.Operator == syntax.Minus
	}
	return false
}

// noFloat reports whether x equals itself under the emitted ==. A float scalar
// compares with ===, which is false for NaN. A record, a union value or an array
// compares with DataEqual, which holds a NaN equal to itself, so a constructed
// value equals itself whatever its fields hold.
func (c *congruence) noFloat(x syntax.Expr) bool {
	switch n := x.(type) {
	case *syntax.Literal:
		return n.Kind != syntax.FloatLit
	case *syntax.Name:
		if (n.Text == "true" || n.Text == "false") && c.bindings[n] == 0 {
			return true
		}
	case *syntax.Construct, *syntax.RecordExpr, *syntax.Array:
		return true
	}
	if arithmetic(x) {
		return c.typing.isInt(x)
	}
	return c.typing.NoFloat != nil && c.typing.NoFloat(x)
}

// closeFacts adds the forms of a fact the decider can read, so a demand meets
// them without a search of its own: the conjuncts of every `A and B`
// (design.md#implication: `A and B` gives A, applied transitively — a fact `A and (B and C)`
// makes A, B and C each known), and the comparison every `not C` denies. A
// false branch records its condition as `not (n <= 0)`, which is the fact
// `n > 0`; a fact only in its negated form would otherwise reach no rule at
// all. The negated form stays in the set beside its comparison, so a demand of
// either still matches, and `not (not C)` unwraps to C.
func closeFacts(facts []syntax.Expr, typing Typing) []syntax.Expr {
	closed := make([]syntax.Expr, 0, len(facts))
	var flatten func(syntax.Expr)
	flatten = func(fact syntax.Expr) {
		switch n := fact.(type) {
		case *syntax.Binary:
			if n.Operator == syntax.And {
				flatten(n.Left)
				flatten(n.Right)
				return
			}
		case *syntax.Unary:
			if n.Operator == syntax.Not {
				if inner, ok := n.Operand.(*syntax.Unary); ok && inner.Operator == syntax.Not {
					flatten(inner.Operand)
					return
				}
				closed = append(closed, fact)
				if comparison, ok := complement(n.Operand, typing.isInt); ok {
					closed = append(closed, comparison)
				}
				return
			}
		}
		closed = append(closed, fact)
	}
	for _, fact := range facts {
		flatten(fact)
	}
	return closed
}

// complement returns the comparison equivalent to `not x`, when x is one: the
// negation of each ordering and of each equality, over the same two operands.
// It states no more than the fact it comes from, so it is sound whatever the
// operands hold; the whole-number step of a strict bound happens where the
// bound is recorded, in narrowFact.
func complement(x syntax.Expr, isInt func(syntax.Expr) bool) (syntax.Expr, bool) {
	comparison, ok := x.(*syntax.Binary)
	if !ok {
		return nil, false
	}
	var denied syntax.Kind
	switch comparison.Operator {
	case syntax.Less, syntax.LessEqual, syntax.Greater, syntax.GreaterEqual:
		// With a NaN operand every ordering is false, so the denial of one is
		// not the opposite ordering. The opposite holds for ints.
		if !isInt(comparison.Left) || !isInt(comparison.Right) {
			return nil, false
		}
	}
	switch comparison.Operator {
	case syntax.Less:
		denied = syntax.GreaterEqual
	case syntax.LessEqual:
		denied = syntax.Greater
	case syntax.Greater:
		denied = syntax.LessEqual
	case syntax.GreaterEqual:
		denied = syntax.Less
	case syntax.Equal:
		denied = syntax.NotEqual
	case syntax.NotEqual:
		denied = syntax.Equal
	default:
		return nil, false
	}
	return &syntax.Binary{Operator: denied, Left: comparison.Left, Right: comparison.Right}, true
}

// entails splits the facts once, builds one congruence closure over their
// equalities, and decides. Equality facts seed the closure; numeric comparison
// facts become difference bounds; everything else is an atom matched by syntax.
// The demand's subterms join the closure before it closes, so a term the demand
// introduces still takes part in congruence.
func entails(demand syntax.Expr, facts []syntax.Expr, bindings Bindings, typing Typing) bool {
	closed := closeFacts(facts, typing)
	return entailsCases(demand, closed, bindings, typing)
}

// entailsCases preserves a disjunction in the assumptions and checks every
// branch. The checker gives an or-pattern one fact, so each alternative must
// imply the demand for the arm body to use it.
func entailsCases(demand syntax.Expr, facts []syntax.Expr, bindings Bindings, typing Typing) bool {
	for i, fact := range facts {
		branch, ok := fact.(*syntax.Binary)
		if !ok || branch.Operator != syntax.Or {
			continue
		}
		left := append([]syntax.Expr(nil), facts...)
		left[i] = branch.Left
		right := append([]syntax.Expr(nil), facts...)
		right[i] = branch.Right
		return entailsCases(demand, left, bindings, typing) && entailsCases(demand, right, bindings, typing)
	}
	context := NewContext(bindings, typing)
	context.Assume(facts...)
	return context.Entails(demand)
}

// contradictoryBounds reports whether the numeric facts leave some name no
// value. Facts that no state satisfies entail every demand, so a branch whose
// conditions exclude each other proves any goal.
func contradictoryBounds(comparisons []*syntax.Binary, cc *congruence, bindings Bindings) bool {
	env := make(map[Key]Interval, len(comparisons))
	for _, cmp := range comparisons {
		narrowFact(env, cc.canonical(cmp.Left), cc.canonical(cmp.Right), cmp.Operator, bindings, cc.typing.isInt)
		// The antisymmetry step may have merged both sides into one class,
		// which makes a strict comparison of that class with itself false.
		if (cmp.Operator == syntax.Less || cmp.Operator == syntax.Greater) && cc.equal(cmp.Left, cmp.Right) {
			return true
		}
	}
	for _, interval := range env {
		if interval.Lo > interval.Hi {
			return true
		}
	}
	return false
}

// entailsClosed decides one demand against the shared closure and bounds. A
// conjunction and a disjunction recurse. An equality reads the closure, and a
// numeric comparison reads the difference bounds after the closure canonicalises
// its operands. Any other demand is an atom: it is matched by binding identity
// against the facts, never by congruence, because congruence is sound only for
// pure values and an atom can be a check (design.md#fact-atoms).
func entailsClosed(demand syntax.Expr, facts []syntax.Expr, comparisons []*syntax.Binary, cc *congruence, bindings Bindings) bool {
	if binary, ok := demand.(*syntax.Binary); ok {
		switch binary.Operator {
		case syntax.And:
			return entailsClosed(binary.Left, facts, comparisons, cc, bindings) &&
				entailsClosed(binary.Right, facts, comparisons, cc, bindings)
		case syntax.Or:
			return entailsClosed(binary.Left, facts, comparisons, cc, bindings) ||
				entailsClosed(binary.Right, facts, comparisons, cc, bindings)
		case syntax.Equal:
			// A stated equality is a valid demand even when IEEE float equality
			// cannot merge its operands into one identity class.
			if statedEquality(binary, facts, bindings) {
				return true
			}
			// A bool equals `true` exactly when it holds, and `false` exactly when its
			// negation does.
			if other, value, ok := BoolComparison(binary, bindings); ok {
				if !value {
					other = &syntax.Unary{Operator: syntax.Not, Operand: other}
				}
				if entailsClosed(other, facts, comparisons, cc, bindings) {
					return true
				}
			}
			if !cc.equal(binary.Left, binary.Right) {
				// Ints are totally ordered, so two bounds that meet are an equality.
				return cc.typing.isInt(binary.Left) && cc.typing.isInt(binary.Right) &&
					entailsClosed(&syntax.Binary{Operator: syntax.LessEqual, Left: binary.Left, Right: binary.Right}, facts, comparisons, cc, bindings) &&
					entailsClosed(&syntax.Binary{Operator: syntax.GreaterEqual, Left: binary.Left, Right: binary.Right}, facts, comparisons, cc, bindings)
			}
			// Emitted `===` is false for NaN, so a term equals itself only when
			// its type holds no float. A float equality needs the fact itself.
			return cc.noFloat(binary.Left) && cc.noFloat(binary.Right)
		case syntax.NotEqual:
			return entailsDisequality(binary.Left, binary.Right, facts, comparisons, cc, bindings)
		case syntax.LessEqual, syntax.GreaterEqual:
			// Reflexivity and the negation test below hold for ints only: a NaN
			// float is not `<=` itself, and the absence of `b < a` does not give
			// `a <= b` when either side is NaN.
			whole := cc.typing.isInt(binary.Left) && cc.typing.isInt(binary.Right)
			if whole && cc.equal(binary.Left, binary.Right) {
				return true
			}
			return sameComparison(binary, comparisons, cc) || intervalEntails(binary, comparisons, cc, bindings) || (whole && differenceEntails(binary, facts, cc))
		case syntax.Less, syntax.Greater:
			whole := cc.typing.isInt(binary.Left) && cc.typing.isInt(binary.Right)
			return sameComparison(binary, comparisons, cc) || intervalEntails(binary, comparisons, cc, bindings) || (whole && differenceEntails(binary, facts, cc)) ||
				strictFromWeak(binary, facts, comparisons, cc, bindings)
		}
	}
	if negation, ok := demand.(*syntax.Unary); ok && negation.Operator == syntax.Not {
		// Negating a conjunction or disjunction follows De Morgan's laws. This
		// lets a false branch use its component facts without splitting cases.
		if boolean, ok := negation.Operand.(*syntax.Binary); ok {
			switch boolean.Operator {
			case syntax.And:
				return entailsClosed(&syntax.Unary{Operator: syntax.Not, Operand: boolean.Left}, facts, comparisons, cc, bindings) ||
					entailsClosed(&syntax.Unary{Operator: syntax.Not, Operand: boolean.Right}, facts, comparisons, cc, bindings)
			case syntax.Or:
				return entailsClosed(&syntax.Unary{Operator: syntax.Not, Operand: boolean.Left}, facts, comparisons, cc, bindings) &&
					entailsClosed(&syntax.Unary{Operator: syntax.Not, Operand: boolean.Right}, facts, comparisons, cc, bindings)
			}
		}
		if equality, ok := negation.Operand.(*syntax.Binary); ok && equality.Operator == syntax.Equal {
			return entailsDisequality(equality.Left, equality.Right, facts, comparisons, cc, bindings)
		}
		// `not (a <= b)` is `a > b`, which the bounds decide.
		if comparison, ok := complement(negation.Operand, cc.typing.isInt); ok {
			if entailsClosed(comparison, facts, comparisons, cc, bindings) {
				return true
			}
		}
	}
	for _, fact := range facts {
		if SameExpr(demand, fact, bindings) {
			return true
		}
	}
	if value, ok := boolLiteral(demand, bindings); ok {
		return value
	}
	switch n := demand.(type) {
	case *syntax.Call:
		return cc.equal(n, trueName)
	case *syntax.Unary:
		if call, ok := n.Operand.(*syntax.Call); ok && n.Operator == syntax.Not {
			return cc.equal(call, falseName)
		}
	}
	return false
}

// BoolComparison splits `x == true` or `x == false` (either order) into x and the
// literal's value.
func BoolComparison(equality *syntax.Binary, bindings Bindings) (other syntax.Expr, value bool, ok bool) {
	if value, ok := boolLiteral(equality.Right, bindings); ok {
		return equality.Left, value, true
	}
	if value, ok := boolLiteral(equality.Left, bindings); ok {
		return equality.Right, value, true
	}
	return nil, false, false
}

// boolLiteral reads the literal `true` or `false`, which is also the unshadowed name.
func boolLiteral(x syntax.Expr, bindings Bindings) (value bool, ok bool) {
	switch n := x.(type) {
	case *syntax.Literal:
		return n.Kind == syntax.True, n.Kind == syntax.True || n.Kind == syntax.False
	case *syntax.Name:
		if bindings[n] == 0 && (n.Text == "true" || n.Text == "false") {
			return n.Text == "true", true
		}
	}
	return false, false
}

// statedEquality reports whether a fact says `left == right`, in either order.
func statedEquality(demand *syntax.Binary, facts []syntax.Expr, bindings Bindings) bool {
	for _, fact := range facts {
		stated, ok := fact.(*syntax.Binary)
		if !ok || stated.Operator != syntax.Equal {
			continue
		}
		if (SameExpr(stated.Left, demand.Left, bindings) && SameExpr(stated.Right, demand.Right, bindings)) ||
			(SameExpr(stated.Left, demand.Right, bindings) && SameExpr(stated.Right, demand.Left, bindings)) {
			return true
		}
	}
	return false
}

var (
	trueName  = &syntax.Name{Text: "true"}
	falseName = &syntax.Name{Text: "false"}
)

// entailsDisequality decides `left != right`. It holds when a stated `!=` fact
// or a refuted equality gives it, or when the two terms are distinct values by shape (see distinct), or when the facts entail either order. A true
// `<` or `>` in emitted code has two non-NaN operands that differ, so the order
// proves the disequality for floats as well as ints.
//
// A disequality remains valid when congruence proves either operand equal to
// the corresponding operand in the fact. Compare both orders because equality
// is symmetric, while the source spelling of != need not be canonical.
func entailsDisequality(left, right syntax.Expr, facts []syntax.Expr, comparisons []*syntax.Binary, cc *congruence, bindings Bindings) bool {
	if statedDisequality(left, right, facts, cc) {
		return true
	}
	if cc.distinct(left, right) {
		return true
	}
	if linearDisequality(left, right, facts, cc) {
		return true
	}
	for _, order := range []syntax.Kind{syntax.Less, syntax.Greater} {
		if entailsClosed(&syntax.Binary{Operator: order, Left: left, Right: right}, facts, comparisons, cc, bindings) {
			return true
		}
	}
	return false
}

// linearDisequality decides an int `left != right` from a stated `!=` fact by
// the normalisation differenceEntails uses: each side is a closure class plus a
// closed offset, so `x != y` reads as `x - y != c`. `n != 1` then gives
// `n - 1 != 0` and `n + 2 != 3`, and `x != y` gives `y != x`. A disequality
// bounds nothing, so it never enters the difference edges. It is ints only: a
// float rounds, and `0.1 + 0.2 != 0.3` is not a fact about the real numbers.
func linearDisequality(left, right syntax.Expr, facts []syntax.Expr, cc *congruence) bool {
	if !cc.typing.isInt(left) || !cc.typing.isInt(right) {
		return false
	}
	graph := cc.differenceGraph(facts)
	x, y, c, ok := graph.separation(left, right)
	if !ok {
		return false
	}
	if x == y {
		// One base term at two offsets: `n + 1 != n`.
		return c != 0
	}
	for _, fact := range facts {
		stated, isBinary := fact.(*syntax.Binary)
		if !isBinary || stated.Operator != syntax.NotEqual ||
			!cc.typing.isInt(stated.Left) || !cc.typing.isInt(stated.Right) {
			continue
		}
		fx, fy, fc, factOk := graph.separation(stated.Left, stated.Right)
		if !factOk {
			continue
		}
		if (fx == x && fy == y && fc == c) || (fx == y && fy == x && fc == -c) {
			return true
		}
	}
	return false
}

// separation reads `left != right` as `x - y != c` over graph vertices.
func (g *differenceGraph) separation(left, right syntax.Expr) (x, y int, c int64, ok bool) {
	left, right = g.moveDifference(left, right)
	x, kx, okx := g.operand(left)
	y, ky, oky := g.operand(right)
	if !okx || !oky {
		return 0, 0, 0, false
	}
	return x, y, ky - kx, true
}

// strictFromWeak decides `a < b` or `a > b` from the weak order and a stated
// disequality: `a <= b` with `a != b` gives `a < b`. It is a tightening rule, not
// a case split. It holds for floats too: an entailed `a <= b` is true in emitted
// code only when neither operand is NaN, so `a != b` then leaves the strict order.
// Only a stated disequality counts, because an order-derived one would make this
// rule and entailsDisequality call each other.
func strictFromWeak(strict *syntax.Binary, facts []syntax.Expr, comparisons []*syntax.Binary, cc *congruence, bindings Bindings) bool {
	weak := syntax.LessEqual
	if strict.Operator == syntax.Greater {
		weak = syntax.GreaterEqual
	}
	return statedDisequality(strict.Left, strict.Right, facts, cc) &&
		entailsClosed(&syntax.Binary{Operator: weak, Left: strict.Left, Right: strict.Right}, facts, comparisons, cc, bindings)
}

// statedDisequality holds when a `!=` fact, or a refuted equality, gives `left != right`.
func statedDisequality(left, right syntax.Expr, facts []syntax.Expr, cc *congruence) bool {
	// Equality is symmetric, but the closure keeps `a == b` and `b == a` as two terms.
	for _, equality := range []*syntax.Binary{
		{Operator: syntax.Equal, Left: left, Right: right},
		{Operator: syntax.Equal, Left: right, Right: left},
	} {
		if cc.equal(equality, falseName) {
			return true
		}
	}
	for _, fact := range facts {
		comparison, ok := fact.(*syntax.Binary)
		if !ok || comparison.Operator != syntax.NotEqual {
			continue
		}
		if (cc.equal(left, comparison.Left) && cc.equal(right, comparison.Right)) ||
			(cc.equal(left, comparison.Right) && cc.equal(right, comparison.Left)) {
			return true
		}
	}
	return false
}

// intervalEntails decides a numeric comparison from the difference bounds the
// comparison facts state. Each fact's operands and the demand's operands are
// canonicalised through the closure first, so an equality fact substitutes one
// expression for the other inside a bound (the equality/difference-bound
// exchange of design.md#refinement-decider).
func intervalEntails(demand *syntax.Binary, comparisons []*syntax.Binary, cc *congruence, bindings Bindings) bool {
	env := make(map[Key]Interval, len(comparisons))
	for _, cmp := range comparisons {
		narrowFact(env, cc.canonical(cmp.Left), cc.canonical(cmp.Right), cmp.Operator, bindings, cc.typing.isInt)
	}
	cc.pinConstants(env)
	canonical := &syntax.Binary{
		Operator: demand.Operator,
		Left:     cc.canonical(demand.Left),
		Right:    cc.canonical(demand.Right),
	}
	return DecidePredicateEnv(canonical, env, bindings) == True
}

// pinConstants bounds every int name whose class holds an int literal to that
// literal. An equation `a == -5` merges a with -5 in the closure and adds no
// comparison, so without this the interval of an expression over a, such as
// `-a`, would not know a's value.
func (c *congruence) pinConstants(env map[Key]Interval) {
	constants := map[int]float64{}
	for i, term := range c.terms {
		if !arithmeticOrLiteral(term.expr) || !c.typing.isInt(term.expr) {
			continue
		}
		if value, closed := ClosedValue(term.expr); closed && value == math.Trunc(value) && math.Abs(value) <= maxSafeInt {
			constants[c.find(i)] = value
		}
	}
	if len(constants) == 0 {
		return
	}
	for i, term := range c.terms {
		value, ok := constants[c.find(i)]
		if !ok || !c.typing.isInt(term.expr) {
			continue
		}
		if key, named := KeyOf(term.expr, c.bindings); named {
			mergeBound(env, key, Interval{Lo: value, Hi: value})
		}
	}
}

func arithmeticOrLiteral(x syntax.Expr) bool {
	if literal, ok := x.(*syntax.Literal); ok {
		return literal.Kind == syntax.IntLit
	}
	return arithmetic(x)
}

// narrowFact records one numeric comparison as an interval bound on its name
// side. The bound side is a closed int (a literal bound) or, for an upper edge,
// a symbolic expression carried in HiExpr, as the checker does for array lengths
// (design.md#refinement-decider). A symbolic lower edge has no representation and is
// dropped: the join stays sound by staying incomplete.
func narrowFact(env map[Key]Interval, left, right syntax.Expr, op syntax.Kind, bindings Bindings, isInt func(syntax.Expr) bool) {
	name, bound := left, right
	id, recorded := KeyOf(left, bindings)
	if !recorded {
		name, bound = right, left
		op = reverseComparison(op)
		id, recorded = KeyOf(right, bindings)
	}
	if !recorded {
		return
	}
	if value, closed := ClosedValue(bound); closed {
		// A strict bound on an int closes by one: `n > 0` is `n >= 1`, and
		// `n < 5` is `n <= 4`. Without the step the negated form of `n <= 0`
		// proves nothing of `n`. The name's type decides this, never the bound's
		// spelling: a float `x < 1` leaves 0.5 in range, so it keeps an open edge.
		step := 0.0
		if isInt(name) && isInt(bound) {
			step = 1
		}
		var interval Interval
		switch op {
		case syntax.Greater:
			interval = Interval{Lo: value + step, LoOpen: step == 0, Hi: math.Inf(1)}
		case syntax.GreaterEqual:
			interval = Interval{Lo: value, Hi: math.Inf(1)}
		case syntax.Less:
			interval = Interval{Lo: math.Inf(-1), Hi: value - step, HiOpen: step == 0}
		case syntax.LessEqual:
			interval = Interval{Lo: math.Inf(-1), Hi: value}
		default:
			return
		}
		mergeBound(env, id, interval)
		return
	}
	if op == syntax.Less || op == syntax.LessEqual {
		mergeBound(env, id, Interval{Lo: math.Inf(-1), Hi: math.Inf(1), HiOpen: op == syntax.Less, HiExprOpen: op == syntax.Less, HiExpr: bound})
	}
}

// mergeBound tightens one name's interval in place, keeping the tightest lower
// and upper edges, as the checker's intersectBound does.
func mergeBound(env map[Key]Interval, id Key, next Interval) {
	prior, ok := env[id]
	if !ok {
		env[id] = next
		return
	}
	if next.HiExpr != nil {
		if prior.HiExpr != nil && SameExpr(prior.HiExpr, next.HiExpr, nil) {
			prior.HiExprOpen = prior.HiExprOpen || next.HiExprOpen || next.HiOpen
		} else if !hasUpperExpr(prior, next.HiExpr, nil) {
			prior.HiExprs = append(prior.HiExprs, SymbolicUpperBound{Expr: next.HiExpr, Open: next.HiExprOpen || next.HiOpen})
		} else if next.HiExprOpen || next.HiOpen {
			for i := range prior.HiExprs {
				if SameExpr(prior.HiExprs[i].Expr, next.HiExpr, nil) {
					prior.HiExprs[i].Open = true
				}
			}
		}
	}
	for _, upper := range next.HiExprs {
		if !hasUpperExpr(prior, upper.Expr, nil) {
			prior.HiExprs = append(prior.HiExprs, upper)
		} else if upper.Open {
			if prior.HiExpr != nil && SameExpr(prior.HiExpr, upper.Expr, nil) {
				prior.HiExprOpen = true
			}
			for i := range prior.HiExprs {
				if SameExpr(prior.HiExprs[i].Expr, upper.Expr, nil) {
					prior.HiExprs[i].Open = true
				}
			}
		}
	}
	if next.Lo > prior.Lo || (next.Lo == prior.Lo && next.LoOpen) {
		prior.Lo, prior.LoOpen = next.Lo, next.LoOpen
	}
	if next.Hi < prior.Hi || (next.Hi == prior.Hi && next.HiOpen && !prior.HiOpen) {
		prior.Hi, prior.HiOpen = next.Hi, next.HiOpen
		if next.HiExpr != nil {
			prior.HiExpr = next.HiExpr
			prior.HiExprOpen = next.HiExprOpen || next.HiOpen
		}
	}
	env[id] = prior
}

func reverseComparison(op syntax.Kind) syntax.Kind {
	switch op {
	case syntax.Greater:
		return syntax.Less
	case syntax.GreaterEqual:
		return syntax.LessEqual
	case syntax.Less:
		return syntax.Greater
	case syntax.LessEqual:
		return syntax.GreaterEqual
	default:
		return op
	}
}

// congruence is a congruence closure over expression terms: union-find plus the
// closure step that merges two applications whose functions and arguments are
// already merged (design.md#refinement-decider, from Nelson and Oppen, JACM 1980). A
// term is a name, a literal, a field select, a call, a unary or a binary; names
// are identified by the binding they refer to, never by spelling. Any other node
// is an opaque leaf, distinct from every other node, so it only ever merges by
// an explicit equality.
type congruence struct {
	bindings Bindings
	typing   Typing
	// differences is the difference graph of the facts, built on the first demand.
	differences *differenceGraph
	byKey       map[string]int
	opaque      map[syntax.Expr]int
	nodes       map[syntax.Expr]int
	terms       []cterm
	parent      []int
	// merges counts the unions that joined two classes.
	merges int
	rank   []uint8
	// closedTerms is how many terms close has registered. A registered compound
	// term is filed in the use list of each child's class, and in signatures under
	// its operator and the classes of its children when close last examined it.
	closedTerms int
	uses        [][]int
	signatures  map[string]int
	// stale holds the compound terms whose children changed class since close last
	// examined them.
	stale []int
	// constructs lists the construction terms close has registered, and
	// scannedMerges and scannedConstructs are the merge and construction counts at
	// which injectConstructs last scanned.
	constructs        []int
	scannedMerges     int
	scannedConstructs int
}

// cterm is one term in the closure. The kind names which fields hold; args holds
// the child term indexes for the compound kinds (a call's first child is its
// function). expr is the first node that introduced the term, used to
// canonicalise an operand back to syntax.
type cterm struct {
	kind    ctermKind
	key     string
	text    string
	id      int
	litKind syntax.Kind
	value   string
	op      syntax.Kind
	field   string
	fields  []string // a construction's field names, in the order of args
	args    []int
	expr    syntax.Expr
}

type ctermKind uint8

const (
	ctName ctermKind = iota
	ctLiteral
	ctSelect
	ctCall
	ctConstruct
	ctUnary
	ctBinary
	ctOpaque
)

func newCongruence(bindings Bindings, typing Typing) *congruence {
	return &congruence{bindings: bindings, typing: typing, byKey: map[string]int{}, opaque: map[syntax.Expr]int{}, nodes: map[syntax.Expr]int{}}
}

// index returns the term index for x, creating it and its subterms, deduplicated
// by structure so that two structurally equal expressions are one term.
func (c *congruence) index(x syntax.Expr) int {
	// A node's term never changes once made, so one node is walked once: a fact
	// that a context assumes is indexed again by every question that names its
	// subterms.
	if i, ok := c.nodes[x]; ok {
		return i
	}
	i := c.indexNode(x)
	c.nodes[x] = i
	return i
}

func (c *congruence) indexNode(x syntax.Expr) int {
	switch n := x.(type) {
	case *syntax.Name:
		return c.atom(ctName, nameKey(n.Text, c.bindings[n]), n.Text, c.bindings[n], 0, "", x)
	case *syntax.Literal:
		// A bool literal and the name `true` or `false` are one term.
		switch n.Kind {
		case syntax.True:
			return c.index(trueName)
		case syntax.False:
			return c.index(falseName)
		}
		return c.atom(ctLiteral, literalKey(n.Kind, n.Value), "", 0, n.Kind, n.Value, x)
	case *syntax.Select:
		v := c.index(n.Value)
		key := "S" + n.Field + "#" + strconv.Quote(n.Constructor) + "#" + strconv.Itoa(v)
		if i, ok := c.byKey[key]; ok {
			return i
		}
		i := c.newTerm(cterm{kind: ctSelect, key: key, field: n.Field, text: n.Constructor, args: []int{v}, expr: x})
		c.byKey[key] = i
		return i
	case *syntax.Call:
		if c.typing.Pure == nil || !c.typing.Pure(n) {
			return c.opaqueTerm(x)
		}
		f := c.index(n.Function)
		args := make([]int, len(n.Arguments))
		key := c.callKey(f, n.Arguments, args)
		if i, ok := c.byKey[key]; ok {
			return i
		}
		all := make([]int, 0, len(args)+1)
		all = append(all, f)
		all = append(all, args...)
		i := c.newTerm(cterm{kind: ctCall, key: key, args: all, expr: x})
		c.byKey[key] = i
		return i
	case *syntax.Construct:
		name, ok := n.Constructor.(*syntax.Name)
		if !ok {
			return c.opaqueTerm(x)
		}
		args := make([]int, len(n.Fields))
		key := "K" + name.Text
		names := make([]string, len(n.Fields))
		var fieldNames strings.Builder
		for i, field := range n.Fields {
			names[i] = field.Name
			args[i] = c.index(field.Value)
			key += "#" + field.Name + "=" + strconv.Itoa(args[i])
			fieldNames.WriteString(strconv.Quote(field.Name))
		}
		if i, ok := c.byKey[key]; ok {
			return i
		}
		termArgs := append([]int(nil), args...)
		i := c.newTerm(cterm{kind: ctConstruct, key: key, text: name.Text, field: fieldNames.String(), fields: names, args: termArgs, expr: x})
		c.byKey[key] = i
		return i
	case *syntax.RecordExpr:
		if n.Base != nil || n.Overlay != nil {
			return c.opaqueTerm(x)
		}
		fields := append([]syntax.PayloadField(nil), n.Fields...)
		sort.Slice(fields, func(i, j int) bool { return fields[i].Name < fields[j].Name })
		args := make([]int, len(fields))
		key := "R"
		var fieldNames strings.Builder
		for i, field := range fields {
			args[i] = c.index(field.Value)
			key += "#" + field.Name + "=" + strconv.Itoa(args[i])
			fieldNames.WriteString(strconv.Quote(field.Name))
		}
		if i, ok := c.byKey[key]; ok {
			return i
		}
		i := c.newTerm(cterm{kind: ctConstruct, key: key, text: "<record>", field: fieldNames.String(), args: args, expr: x})
		c.byKey[key] = i
		return i
	case *syntax.Array:
		args := make([]int, len(n.Elements))
		key := "A"
		for i, element := range n.Elements {
			if element.Spread {
				return c.opaqueTerm(x)
			}
			args[i] = c.index(element.Value)
			key += "#" + strconv.Itoa(args[i])
		}
		if i, ok := c.byKey[key]; ok {
			return i
		}
		i := c.newTerm(cterm{kind: ctConstruct, key: key, text: "<array>", args: args, expr: x})
		c.byKey[key] = i
		return i
	case *syntax.Unary:
		o := c.index(n.Operand)
		key := "U" + strconv.Itoa(int(n.Operator)) + "#" + strconv.Itoa(o)
		if i, ok := c.byKey[key]; ok {
			return i
		}
		i := c.newTerm(cterm{kind: ctUnary, key: key, op: n.Operator, args: []int{o}, expr: x})
		c.byKey[key] = i
		return i
	case *syntax.Binary:
		if folded, ok := c.foldOffsets(n); ok {
			return c.index(folded)
		}
		if moved, ok := c.moveOffsetOutOfSubtrahend(n); ok {
			return c.index(moved)
		}
		l := c.index(n.Left)
		r := c.index(n.Right)
		key := "B" + strconv.Itoa(int(n.Operator)) + "#" + strconv.Itoa(l) + "#" + strconv.Itoa(r)
		if i, ok := c.byKey[key]; ok {
			return i
		}
		i := c.newTerm(cterm{kind: ctBinary, key: key, op: n.Operator, args: []int{l, r}, expr: x})
		c.byKey[key] = i
		return i
	default:
		return c.opaqueTerm(x)
	}
}

// foldOffsets rewrites a chain of additions and subtractions of closed ints to
// one: `(t + 1) - 1` is `t`, and `(t + 1) + 1` is `t + 2`. The closure would
// otherwise hold `fuel + 1 - 1` and `fuel` as unrelated terms, although they
// are one int. It applies only to a chain, so the rewrite terminates.
//
// The fold needs t to be an int: a float rounds, and an int is exact by the int
// contract (design.md#numbers-and-conditions).
func (c *congruence) foldOffsets(n *syntax.Binary) (syntax.Expr, bool) {
	if _, nested := offsetStep(n.Left); !nested {
		return nil, false
	}
	base, total, ok := splitOffset(n)
	if !ok || !c.typing.isInt(base) {
		return nil, false
	}
	if total == 0 {
		return base, true
	}
	operator, amount := syntax.Plus, total
	if total < 0 {
		operator, amount = syntax.Minus, -total
	}
	return &syntax.Binary{Operator: operator, Left: base, Right: &syntax.Literal{Kind: syntax.IntLit, Value: strconv.FormatInt(amount, 10)}}, true
}

// moveOffsetOutOfSubtrahend rewrites `a - (b + k)` to `(a - b) - k` and
// `a - (b - k)` to `(a - b) + k` over ints, so a difference with an offset on
// its right shares a class with the same difference written with the offset
// outside. The result's right side is shorter, so the rewrite terminates.
func (c *congruence) moveOffsetOutOfSubtrahend(x syntax.Expr) (syntax.Expr, bool) {
	n, ok := x.(*syntax.Binary)
	if !ok || n.Operator != syntax.Minus {
		return nil, false
	}
	step, ok := offsetStep(n.Right)
	if !ok || step.amount == 0 || !c.typing.isInt(n.Left) || !c.typing.isInt(step.base) {
		return nil, false
	}
	difference := &syntax.Binary{Operator: syntax.Minus, Left: n.Left, Right: step.base}
	return shiftedBy(difference, -step.amount), true
}

// offsetStep reads `e + k` or `e - k` with a closed int k as (e, signed k).
func offsetStep(x syntax.Expr) (offsetTerm, bool) {
	binary, ok := x.(*syntax.Binary)
	if !ok || (binary.Operator != syntax.Plus && binary.Operator != syntax.Minus) {
		return offsetTerm{}, false
	}
	amount, closed := ClosedValue(binary.Right)
	if closed && amount == math.Trunc(amount) && math.Abs(amount) <= maxSafeInt {
		if binary.Operator == syntax.Minus {
			amount = -amount
		}
		return offsetTerm{base: binary.Left, amount: int64(amount)}, true
	}
	// Addition commutes: `1 + n` is `n` offset by 1.
	amount, closed = ClosedValue(binary.Left)
	if binary.Operator == syntax.Plus && closed && amount == math.Trunc(amount) && math.Abs(amount) <= maxSafeInt {
		return offsetTerm{base: binary.Right, amount: int64(amount)}, true
	}
	return offsetTerm{}, false
}

type offsetTerm struct {
	base   syntax.Expr
	amount int64
}

// splitOffset peels every closed-int step off x and sums them, innermost step
// first, which is the order the expression computes them in. It fails when a
// partial sum leaves ±(2^53 - 1): such a value is not an int under the contract,
// so the chain is not rewritten and x stays whole.
func splitOffset(x syntax.Expr) (syntax.Expr, int64, bool) {
	var steps []offsetTerm
	base := x
	for {
		step, ok := offsetStep(base)
		if !ok {
			break
		}
		steps = append(steps, step)
		base = step.base
	}
	if len(steps) == 0 {
		return x, 0, false
	}
	var total int64
	for i := len(steps) - 1; i >= 0; i-- {
		total += steps[i].amount
		if total > maxSafeInt || total < -maxSafeInt {
			return x, 0, false
		}
	}
	return base, total, true
}

func (c *congruence) opaqueTerm(x syntax.Expr) int {
	if i, ok := c.opaque[x]; ok {
		return i
	}
	i := c.newTerm(cterm{kind: ctOpaque, expr: x})
	c.opaque[x] = i
	return i
}

// callKey builds a call's structural key while filling args with the argument
// term indexes, so the key and the children are computed in one walk.
func (c *congruence) callKey(f int, arguments []syntax.Expr, args []int) string {
	var sb strings.Builder
	sb.WriteString("C")
	sb.WriteString(strconv.Itoa(len(arguments)))
	sb.WriteByte('#')
	sb.WriteString(strconv.Itoa(f))
	for i, a := range arguments {
		args[i] = c.index(a)
		sb.WriteByte('#')
		sb.WriteString(strconv.Itoa(args[i]))
	}
	return sb.String()
}

// atom returns the term index for a name or a literal, deduplicated by key.
func (c *congruence) atom(kind ctermKind, key, text string, id int, litKind syntax.Kind, value string, x syntax.Expr) int {
	if i, ok := c.byKey[key]; ok {
		return i
	}
	i := c.newTerm(cterm{kind: kind, key: key, text: text, id: id, litKind: litKind, value: value, expr: x})
	c.byKey[key] = i
	return i
}

func (c *congruence) newTerm(t cterm) int {
	i := len(c.terms)
	c.terms = append(c.terms, t)
	c.parent = append(c.parent, i)
	c.rank = append(c.rank, 0)
	c.uses = append(c.uses, nil)
	return i
}

// nameKey identifies a name by its text and the binding it refers to, so a
// shadowing binding of one spelling is a different term.
func nameKey(text string, id int) string {
	return "N" + strconv.Itoa(id) + "#" + text
}

func literalKey(kind syntax.Kind, value string) string {
	return "L" + strconv.Itoa(int(kind)) + "#" + value
}

func (c *congruence) find(i int) int {
	for c.parent[i] != i {
		c.parent[i] = c.parent[c.parent[i]]
		i = c.parent[i]
	}
	return i
}

func (c *congruence) union(a, b int) bool {
	ra, rb := c.find(a), c.find(b)
	if ra == rb {
		return false
	}
	if c.rank[ra] < c.rank[rb] {
		ra, rb = rb, ra
	}
	c.parent[rb] = ra
	c.merges++
	// Every term with a child in the class that lost its root has a new signature.
	c.stale = append(c.stale, c.uses[rb]...)
	c.uses[ra] = append(c.uses[ra], c.uses[rb]...)
	c.uses[rb] = nil
	if c.rank[ra] == c.rank[rb] {
		c.rank[ra]++
	}
	return true
}

// unionExpr merges the terms for two expressions, indexing both.
func (c *congruence) unionExpr(a, b syntax.Expr) bool {
	return c.union(c.index(a), c.index(b))
}

// close runs the congruence step to a fixed point: any two compound terms whose
// operator matches and whose children are pairwise merged become one class. It
// examines only the terms that are new or have a child whose class merged since
// the last call (Downey, Sethi and Tarjan, "Variations on the Common
// Subexpression Problem", JACM 1980, https://doi.org/10.1145/322217.322228), so
// a question that adds a few terms to a large closure costs in proportion to
// them, not to the closure.
func (c *congruence) close() {
	if c.signatures == nil {
		c.signatures = map[string]int{}
	}
	for ; c.closedTerms < len(c.terms); c.closedTerms++ {
		i := c.closedTerms
		if !compound(c.terms[i].kind) {
			continue
		}
		for _, a := range c.terms[i].args {
			root := c.find(a)
			c.uses[root] = append(c.uses[root], i)
		}
		c.stale = append(c.stale, i)
		if c.terms[i].kind == ctConstruct {
			c.constructs = append(c.constructs, i)
		}
	}
	var buffer []byte
	for {
		for len(c.stale) > 0 {
			i := c.stale[len(c.stale)-1]
			c.stale = c.stale[:len(c.stale)-1]
			buffer = c.appendSignature(buffer[:0], i)
			if j, ok := c.signatures[string(buffer)]; ok {
				c.union(i, j)
			} else {
				c.signatures[string(buffer)] = i
			}
		}
		if !c.injectConstructs() {
			return
		}
	}
}

// injectConstructs applies injectivity: two constructions of one constructor (or
// two plain records of one shape) in one class have equal fields, so it merges
// the fields pairwise. The step is a congruence rule, not a case split
// (design.md#lemmas item 4). A field pair merges only when the checker's types
// show both hold no float, because the emitted `==` on data is DataEqual, which
// holds a NaN equal to itself and tells -0.0 from 0.0, while a float scalar `==`
// is `===`; a float field or a bare type variable gives no field equation. It
// reports whether it merged anything.
func (c *congruence) injectConstructs() bool {
	if c.merges == c.scannedMerges && len(c.constructs) == c.scannedConstructs {
		return false
	}
	c.scannedMerges, c.scannedConstructs = c.merges, len(c.constructs)
	first := map[string]int{}
	merged := false
	for _, i := range c.constructs {
		t := c.terms[i]
		if t.text == "<array>" {
			continue
		}
		key := strconv.Itoa(c.find(i)) + "#" + strconv.Quote(t.text) + t.field + "#" + strconv.Itoa(len(t.args))
		j, seen := first[key]
		if !seen {
			first[key] = i
			continue
		}
		other := c.terms[j]
		for k := range t.args {
			if c.noFloat(c.terms[t.args[k]].expr) && c.noFloat(c.terms[other.args[k]].expr) && c.union(t.args[k], other.args[k]) {
				merged = true
			}
		}
	}
	if c.projectConstructs() {
		merged = true
	}
	return merged
}

// projectConstructs applies projection: a selection `v.f`, where v is in one class with a
// construction that has the field f, equals that field's value. It merges only a field
// the checker's types show holds no float, as injectivity does. It reports whether it
// merged anything.
func (c *congruence) projectConstructs() bool {
	merged := false
	for i, t := range c.terms {
		if t.kind != ctSelect {
			continue
		}
		root := c.find(t.args[0])
		for _, j := range c.constructs {
			construct := c.terms[j]
			if construct.fields == nil || c.find(j) != root || (t.text != "" && t.text != construct.text) {
				continue
			}
			for k, name := range construct.fields {
				if name == t.field && c.noFloat(c.terms[construct.args[k]].expr) && c.union(i, construct.args[k]) {
					merged = true
				}
			}
		}
	}
	return merged
}

// inconsistent reports whether the closure equates two values that cannot be
// equal: constructions of different constructors, or two different int or string
// literals. A fact set that does so is false, and entails every demand.
func (c *congruence) inconsistent() bool {
	construct := map[int]int{}
	literal := map[int]int{}
	for i, t := range c.terms {
		var seen map[int]int
		switch t.kind {
		case ctConstruct:
			seen = construct
		case ctLiteral:
			seen = literal
		default:
			continue
		}
		root := c.find(i)
		j, ok := seen[root]
		if !ok {
			seen[root] = i
			continue
		}
		if c.termsDistinct(c.terms[j], t, map[[2]int]bool{}) {
			return true
		}
	}
	return false
}

func compound(kind ctermKind) bool {
	return kind == ctSelect || kind == ctCall || kind == ctConstruct || kind == ctUnary || kind == ctBinary
}

// appendSignature appends a compound term's name: its operator and the class of
// each child.
func (c *congruence) appendSignature(buffer []byte, i int) []byte {
	t := c.terms[i]
	switch t.kind {
	case ctSelect:
		buffer = append(buffer, 'S')
		buffer = append(buffer, t.field...)
	case ctCall:
		buffer = append(buffer, 'C')
	case ctConstruct:
		buffer = append(buffer, 'K')
		buffer = strconv.AppendQuote(buffer, t.text)
		buffer = append(buffer, t.field...)
	default:
		buffer = strconv.AppendInt(buffer, int64(t.op), 10)
	}
	for _, a := range t.args {
		buffer = append(buffer, '#')
		buffer = strconv.AppendInt(buffer, int64(c.find(a)), 10)
	}
	return buffer
}

// classConstant gives the int literal that x's class contains, when it has one.
func (c *congruence) classConstant(x syntax.Expr) (float64, bool) {
	class := c.find(c.index(x))
	for i, term := range c.terms {
		if term.kind != ctLiteral || c.find(i) != class {
			continue
		}
		if literal, ok := term.expr.(*syntax.Literal); ok && literal.Kind == syntax.IntLit {
			return ClosedValue(literal)
		}
	}
	return 0, false
}

// equal reports whether two expressions are in one class after closure.
func (c *congruence) equal(a, b syntax.Expr) bool {
	return c.find(c.index(a)) == c.find(c.index(b))
}

// canonical rewrites an expression to the first node of its class, so two equal
// expressions become one node and an equality substitutes inside a bound.
func (c *congruence) canonical(x syntax.Expr) syntax.Expr {
	return c.terms[c.find(c.index(x))].expr
}

func or(a, b Decision) Decision {
	if a == True || b == True {
		return True
	}
	if a == False && b == False {
		return False
	}
	return Unknown
}

func not(a Decision) Decision {
	switch a {
	case True:
		return False
	case False:
		return True
	}
	return Unknown
}

// sameComparison reports whether a known comparison states the demand over
// terms the closure proves equal. It reads `a < b` and `b > a` as one
// statement, and lets a strict fact give the non-strict demand. The difference
// bounds cannot hold a comparison between two non-literal terms, so this is
// the one rule that reads such a fact.
func sameComparison(demand *syntax.Binary, comparisons []*syntax.Binary, cc *congruence) bool {
	small, large, strict := orderedSides(demand)
	for _, fact := range comparisons {
		factSmall, factLarge, factStrict := orderedSides(fact)
		if (factStrict || !strict) && cc.equal(small, factSmall) && cc.equal(large, factLarge) {
			return true
		}
	}
	return false
}

// orderedSides reads a comparison as `small < large` (strict) or `small <= large`.
func orderedSides(comparison *syntax.Binary) (small, large syntax.Expr, strict bool) {
	switch comparison.Operator {
	case syntax.Less:
		return comparison.Left, comparison.Right, true
	case syntax.LessEqual:
		return comparison.Left, comparison.Right, false
	case syntax.Greater:
		return comparison.Right, comparison.Left, true
	default:
		return comparison.Right, comparison.Left, false
	}
}

// differenceEntails decides a comparison from the facts as difference
// constraints, `x - y <= c` or `x - y < c`, where x and y are closure classes
// and c is a closed int (Bellman and Ford's shortest-path test for a negative
// cycle). A side is a class plus a closed offset, so `n + 1`, `n` and `5` all
// qualify, and `mark < len` with `len == rest + 1` proves `mark <= rest`.
//
// The demand holds when its negation, added to the constraints, closes a cycle
// of negative weight. A strict bound tightens by one only in a component that
// holds an int; the checker's types decide which comparisons those are. The
// demand must itself compare ints: for a float the absence of `b < a` does not
// give `a <= b`, because a NaN makes both false.
func differenceEntails(demand *syntax.Binary, facts []syntax.Expr, cc *congruence) bool {
	// The fact edges are the same for every demand of one entailment, so they are
	// built once; each demand adds its negation and removes it again.
	graph := cc.differenceGraph(facts)
	kept := len(graph.edges)
	defer func() { graph.edges = graph.edges[:kept] }()
	small, large, strict := orderedSides(demand)
	// The negation of `small <= large` is `large < small`, and of `small < large`
	// is `large <= small`.
	negated := syntax.LessEqual
	if !strict {
		negated = syntax.Less
	}
	graph.add(large, small, negated)
	return graph.infeasible()
}

// differenceGraph returns the graph of the facts' edges, building it on first use.
func (c *congruence) differenceGraph(facts []syntax.Expr) *differenceGraph {
	if c.differences == nil {
		c.differences = &differenceGraph{cc: c, index: map[int]int{}}
		c.differences.node(nil) // node 0 is the constant zero
		for _, fact := range facts {
			if comparison, ok := fact.(*syntax.Binary); ok {
				c.differences.add(comparison.Left, comparison.Right, comparison.Operator)
			}
		}
	}
	return c.differences
}

// differenceEdge is `to - from <= bound`, or `<` when strict. A bound is an exact
// int: each offset is within ±(2^53 - 1), so a bound is within ±(2^54 - 2).
type differenceEdge struct {
	from, to int
	bound    int64
	strict   bool
	// whole says both sides are ints, so a strict bound closes by one.
	whole bool
}

type differenceGraph struct {
	cc    *congruence
	index map[int]int
	edges []differenceEdge
	nodes int
}

// node returns the vertex for a closure class; nil is the constant zero.
func (g *differenceGraph) node(x syntax.Expr) int {
	key := -1
	if x != nil {
		key = g.cc.find(g.cc.index(x))
	}
	if i, ok := g.index[key]; ok {
		return i
	}
	g.index[key] = g.nodes
	g.nodes++
	return g.nodes - 1
}

// operand splits one side into a vertex and a closed offset.
func (g *differenceGraph) operand(x syntax.Expr) (vertex int, offset int64, ok bool) {
	if moved, shifted := g.cc.moveOffsetOutOfSubtrahend(x); shifted {
		x = moved
	}
	if value, closed := ClosedValue(x); closed {
		if value != math.Trunc(value) || math.Abs(value) > maxSafeInt {
			return 0, 0, false
		}
		return g.node(nil), int64(value), true
	}
	if base, total, stepped := splitOffset(x); stepped {
		// A step moves the term exactly only on an int, even when the steps sum to zero
		// ((x + 1) - 1 can differ from x for a float); a float rounds, so the
		// side adds no edge, which is sound and incomplete.
		if !g.cc.typing.isInt(base) {
			return 0, 0, false
		}
		return g.node(base), total, true
	}
	return g.node(x), 0, true
}

// add records `left op right`; an operator other than an ordering or an equality
// adds nothing.
func (g *differenceGraph) add(left, right syntax.Expr, operator syntax.Kind) {
	left, right = g.moveDifference(left, right)
	x, kx, okx := g.operand(left)
	y, ky, oky := g.operand(right)
	if !okx || !oky {
		return
	}
	// left - right = (x - y) + (kx - ky); the bound on x - y moves the offsets across.
	bound := ky - kx
	// A strict bound closes by one only between ints, which the types decide.
	whole := g.cc.typing.isInt(left) && g.cc.typing.isInt(right)
	switch operator {
	case syntax.Less:
		g.edges = append(g.edges, differenceEdge{from: y, to: x, bound: bound, strict: true, whole: whole})
	case syntax.LessEqual:
		g.edges = append(g.edges, differenceEdge{from: y, to: x, bound: bound})
	case syntax.Greater:
		g.edges = append(g.edges, differenceEdge{from: x, to: y, bound: -bound, strict: true, whole: whole})
	case syntax.GreaterEqual:
		g.edges = append(g.edges, differenceEdge{from: x, to: y, bound: -bound})
	case syntax.Equal:
		g.edges = append(g.edges,
			differenceEdge{from: y, to: x, bound: bound},
			differenceEdge{from: x, to: y, bound: -bound})
	}
}

// moveDifference rewrites `a - b op k` to `a op b + k`, and `k op a - b` to
// `b + k op a`, for a closed int k and int a and b, so a bound on a difference
// of two terms is an edge between them. Over floats the rewrite is unsound
// (inf - inf is NaN), so a float side is left as it is.
func (g *differenceGraph) moveDifference(left, right syntax.Expr) (syntax.Expr, syntax.Expr) {
	if difference, k, ok := g.differenceOfInts(left, right); ok {
		return difference.Left, shiftedBy(difference.Right, k)
	}
	if difference, k, ok := g.differenceOfInts(right, left); ok {
		return shiftedBy(difference.Right, k), difference.Left
	}
	return left, right
}

// differenceOfInts reads side as `a - b` over ints with other a closed int k.
func (g *differenceGraph) differenceOfInts(side, other syntax.Expr) (*syntax.Binary, int64, bool) {
	difference, ok := side.(*syntax.Binary)
	if !ok || difference.Operator != syntax.Minus || !g.cc.typing.isInt(difference.Left) || !g.cc.typing.isInt(difference.Right) {
		return nil, 0, false
	}
	k, closed := ClosedValue(other)
	if !closed {
		k, closed = g.cc.classConstant(other)
	}
	if !closed || k != math.Trunc(k) || math.Abs(k) > maxSafeInt {
		return nil, 0, false
	}
	return difference, int64(k), true
}

// shiftedBy builds `term + k`, or `term - |k|` for a negative k.
func shiftedBy(term syntax.Expr, k int64) syntax.Expr {
	if k == 0 {
		return term
	}
	operator := syntax.Plus
	if k < 0 {
		operator, k = syntax.Minus, -k
	}
	return &syntax.Binary{Operator: operator, Left: term, Right: &syntax.Literal{Kind: syntax.IntLit, Value: strconv.FormatInt(k, 10)}}
}

// infeasible reports whether the constraints close a negative cycle. The
// constant-zero vertex is pinned: its distance to itself is zero.
func (g *differenceGraph) infeasible() bool {
	// A distance is an exact int bound minus a count of strict edges, each worth an
	// infinitesimal. A cycle of bound 0 with one strict edge is then negative.
	//
	// The bound is a big.Int because a relaxation walk can outgrow int64: a negative
	// cycle keeps lowering distances until the round limit, so one walk can
	// sum far more edges than there are vertices, each near 2^54.
	type distance struct {
		bound  *big.Int
		strict int
	}
	less := func(a, b distance) bool {
		c := a.bound.Cmp(b.bound)
		return c < 0 || (c == 0 && a.strict > b.strict)
	}
	weights := make([]distance, len(g.edges))
	for i, edge := range g.edges {
		switch {
		case !edge.strict:
			weights[i] = distance{bound: big.NewInt(edge.bound)}
		case edge.whole:
			weights[i] = distance{bound: big.NewInt(edge.bound - 1)}
		default:
			weights[i] = distance{bound: big.NewInt(edge.bound), strict: 1}
		}
	}
	// Every vertex starts at distance zero, the standard test for any negative cycle.
	dist := make([]distance, g.nodes)
	for i := range dist {
		dist[i].bound = new(big.Int)
	}
	for round := 0; round <= g.nodes; round++ {
		changed := false
		for i, edge := range g.edges {
			next := distance{bound: new(big.Int).Add(dist[edge.from].bound, weights[i].bound), strict: dist[edge.from].strict + weights[i].strict}
			if less(next, dist[edge.to]) {
				dist[edge.to] = next
				changed = true
			}
		}
		if !changed {
			return false
		}
	}
	return true
}

// distinct reports whether a and b are different values by shape alone: their
// classes hold constructions that cannot be equal. Two literals of one kind with
// different values, two arrays of different lengths, two constructors with different
// names, and two constructions of one name with a pair of distinct fields are all
// disequal, whatever the names inside them stand for. A float literal is never
// distinct from another: 0.0 and -0.0 are equal, and a NaN equals nothing.
func (c *congruence) distinct(a, b syntax.Expr) bool {
	return c.classesDistinct(c.find(c.index(a)), c.find(c.index(b)), map[[2]int]bool{})
}

func (c *congruence) classesDistinct(x, y int, visiting map[[2]int]bool) bool {
	if x == y {
		return false
	}
	pair := [2]int{min(x, y), max(x, y)}
	if visiting[pair] {
		return false
	}
	visiting[pair] = true
	var left, right []int
	for i := range c.terms {
		switch c.find(i) {
		case x:
			left = append(left, i)
		case y:
			right = append(right, i)
		}
	}
	for _, i := range left {
		for _, j := range right {
			if c.termsDistinct(c.terms[i], c.terms[j], visiting) {
				return true
			}
		}
	}
	return false
}

func (c *congruence) termsDistinct(a, b cterm, visiting map[[2]int]bool) bool {
	switch {
	case a.kind == ctLiteral && b.kind == ctLiteral:
		if a.litKind != b.litKind {
			return false
		}
		switch a.litKind {
		case syntax.IntLit:
			x, okX := ClosedValue(a.expr.(*syntax.Literal))
			y, okY := ClosedValue(b.expr.(*syntax.Literal))
			return okX && okY && x != y
		case syntax.StringLit:
			// Two spellings of one string may differ in escapes only.
			return a.value != b.value && !strings.Contains(a.value, `\`) && !strings.Contains(b.value, `\`)
		}
	case a.kind == ctConstruct && b.kind == ctConstruct:
		if a.text != b.text {
			return true
		}
		if len(a.args) != len(b.args) {
			return true
		}
		if a.field != b.field {
			return false
		}
		for k := range a.args {
			if c.classesDistinct(c.find(a.args[k]), c.find(b.args[k]), visiting) {
				return true
			}
		}
	}
	return false
}
