package checker

import (
	"fmt"
	"slices"
	"strconv"

	"quill/internal/syntax"
	"quill/internal/types"
)

// CheckedClause is the part of a binding's `requires` clause that a checked build
// tests at entry (design.md#checked-run). Test is the clause as a typed bool
// expression over the function's parameters, which the emitter lowers as it lowers
// any expression. A clause that reads an Effect (a service method) has no bool at entry,
// so Test is the Effect of that bool: a do block that binds each read in source order; its dictionaries are resolved against the binding's own, as a body
// call's are. Predicate is the same clause as the checker's predicate form, for the
// violation message. Test is nil when the checker could not type the clause, and the
// emitter refuses the build then.
type CheckedClause struct {
	Predicate types.PredicateExpr
	// Params names the parameters Test reads, in the order of the function's.
	Params []string
	Test   Expr
	// Unsequenced names the form of a clause that reads an Effect inside an expression
	// sequenceReads cannot order; Test is then the unsequenced typed clause.
	Unsequenced string
}

// FactMember is the dictionary member that holds a protocol fact. The `$` keeps it
// apart from a method of the protocol.
func FactMember(fact string) string {
	return "$fact_" + fact
}

// TestableConjuncts is the top-level conjuncts of a clause that a checked build can
// test. A conjunct that names a bodiless fact is left out: no body decides it at run
// time, so the checker's proof and the module's obligation list are the whole audit
// (design.md#assume).
func TestableConjuncts(bodiless map[FactKey]bool, clause types.PredicateExpr) []types.PredicateExpr {
	var tested []types.PredicateExpr
	for _, conjunct := range splitConjuncts(clause) {
		if !namesBodilessFact(bodiless, conjunct) {
			tested = append(tested, conjunct)
		}
	}
	return tested
}

// Conjoin joins parts with `and`. parts is not empty.
func Conjoin(parts []types.PredicateExpr) types.PredicateExpr {
	joined := parts[0]
	for _, part := range parts[1:] {
		joined = types.PredBinary{Op: "and", Left: joined, Right: part}
	}
	return joined
}

func splitConjuncts(pred types.PredicateExpr) []types.PredicateExpr {
	if binary, ok := pred.(types.PredBinary); ok && binary.Op == "and" {
		return append(splitConjuncts(binary.Left), splitConjuncts(binary.Right)...)
	}
	return []types.PredicateExpr{pred}
}

func namesBodilessFact(bodiless map[FactKey]bool, pred types.PredicateExpr) bool {
	switch p := pred.(type) {
	case types.PredCall:
		if name, ok := p.Function.(types.PredName); ok && bodiless[FactKey{Module: name.Module, Name: name.Name}] {
			return true
		}
		for _, argument := range p.Arguments {
			if namesBodilessFact(bodiless, argument) {
				return true
			}
		}
	case types.PredBinary:
		return namesBodilessFact(bodiless, p.Left) || namesBodilessFact(bodiless, p.Right)
	case types.PredUnary:
		return namesBodilessFact(bodiless, p.Operand)
	}
	return false
}

// checkedClause types the testable conjuncts of a binding's expanded `requires`
// clause (Binding.Requires) as one bool expression, in a scope that binds each
// parameter to its declared type with the signature's type variables held rigid, as
// typeSignaturePredicate does. It reports nothing: the lambda check already reported
// what the clause demands and what is malformed. It returns nil when no conjunct can
// be tested.
func (c *Checker) checkedClause(binding Binding, bodiless map[FactKey]bool) *CheckedClause {
	function, ok := c.u.Head(binding.Type).(types.Func)
	if !ok || binding.Imported || binding.Requires == nil || function.Precondition() == nil {
		return nil
	}
	tested := TestableConjuncts(bodiless, binding.Requires)
	if len(tested) == 0 {
		return nil
	}
	precondition := function.Precondition()
	clause := &CheckedClause{Predicate: Conjoin(tested), Params: precondition.Params}
	if len(precondition.Params) != len(function.Parameters()) {
		return clause
	}
	clause.Test = c.typedTest(clause.Predicate, precondition.Params, function.Parameters(), types.Qualified{Type: binding.Type, Predicates: binding.Dictionaries})
	if clause.Test != nil {
		clause.Test, clause.Unsequenced = sequenceReads(clause.Test)
	}
	return clause
}

// typedTest types pred as a bool expression over the names, each bound to its type, with the
// type variables of signature held rigid and its predicates as the dictionaries in scope. It
// reports nothing: the callers that check a predicate already reported what it demands. It
// returns nil when the checker could not type it. The tree is resolved and its dictionaries
// are elaborated, so the emitter lowers it as it lowers any expression.
func (c *Checker) typedTest(pred types.PredicateExpr, names []string, nameTypes []types.Type, signature types.Qualified) Expr {
	local := map[string]localBinding{}
	for i, name := range names {
		c.bindLocal(local, name, nameTypes[i])
	}
	var tree Expr
	diagnostics, demands, constraints := len(c.diagnostics), c.demands, c.state.activePredicates
	c.demands = nil
	c.u.Rigidly(signature, func() {
		c.withOwnFieldConstraints(func() { tree = c.inferPredicate(pred, names, local, syntax.Span{}) })
		// The uses in the predicate meet the constraints the signature already holds, which
		// fix the types that a use alone leaves open (a functional dependency's result).
		c.improveToFixpoint(append(slices.Clone(signature.Predicates), c.state.activePredicates...))
		c.resolveTypes(tree, c.u.Resolver())
		c.elaborateDictionaries(tree, signature.Predicates)
	})
	typed := len(c.diagnostics) == diagnostics
	c.diagnostics, c.demands, c.state.activePredicates = c.diagnostics[:diagnostics], demands, constraints
	if !typed {
		return nil
	}
	return tree
}

// WalkExpr visits every node of x, depth first in source order.
func WalkExpr(x Expr, visit func(Expr)) {
	walkExpr(x, nil, func(node, _ Expr) { visit(node) })
}

// improveToFixpoint resolves predicates until a round fixes no further type. One round
// improves each pair of uses once, so a chain of arithmetic uses, each reading the
// last one's result, needs a round per link.
func (c *Checker) improveToFixpoint(predicates []types.Predicate) {
	for round := 0; round <= len(predicates); round++ {
		var before []string
		for _, predicate := range predicates {
			before = append(before, predicate.Module+constraintKey(predicate))
		}
		predicates = c.resolvePredicates(predicates, syntax.Span{})
		var after []string
		for _, predicate := range predicates {
			after = append(after, predicate.Module+constraintKey(predicate))
		}
		if slices.Equal(before, after) {
			return
		}
	}
}

// sequenceReads turns a clause whose calls read an Effect (a service method) into the
// Effect of its truth, as a `do` block the emitter lowers like any other: each read is a
// step that binds its result in source order, and the block ends with `ok` of the test over
// those results. `and` and `or` are `if`/`else` over the left result, so a read on the right
// runs only when the left leaves the answer open. A clause that reads no Effect comes back
// unchanged. A form whose operands the block cannot sequence leaves the clause unchanged
// too, and the second result reports the form so the emitter can refuse by name.
func sequenceReads(test Expr) (Expr, string) {
	if !readsEffect(test) {
		return test, ""
	}
	s := &readSequencer{}
	effect := s.truth(test)
	return effect, s.unsupported
}

type readSequencer struct {
	next        int
	unsupported string
}

// effectOfBool is the type of an Effect whose value is a bool. The environment and error
// rows are left empty: the emitter lowers by shape, and the function's own type states the
// services it needs.
var effectOfBool = types.EffectOf(types.Record(types.RowEmpty{}), types.RowEmpty{}, types.Bool)

func (s *readSequencer) ok(info ExprInfo, value Expr) Expr {
	info.Type = effectOfBool
	callee := &Name{ExprInfo: ExprInfo{Span: info.Span, Type: types.Function([]types.Type{types.Bool}, effectOfBool)}, Text: "ok", Intrinsic: OkIntrinsic}
	return &Call{ExprInfo: info, Function: callee, Arguments: []Expr{value}}
}

func (s *readSequencer) boolean(info ExprInfo, value bool) Expr {
	text := "false"
	if value {
		text = "true"
	}
	return s.ok(info, &Literal{ExprInfo: ExprInfo{Span: info.Span, Type: types.Bool}, Value: text})
}

// truth is the Effect of x's truth.
func (s *readSequencer) truth(x Expr) Expr {
	info := ExprInfo{Span: x.Info().Span, Type: effectOfBool}
	if !readsEffect(x) {
		return s.ok(info, x)
	}
	if n, ok := x.(*Binary); ok && (n.Operator == syntax.And || n.Operator == syntax.Or) {
		return s.branch(info, n)
	}
	var steps []Step
	pure := s.lift(x, &steps)
	steps = append(steps, Step{Value: s.ok(info, pure), Kind: syntax.EffectStep})
	return &Do{ExprInfo: info, Steps: steps}
}

// branch is `left and right` as `if left then right else false`, and `or` as
// `if left then true else right`, over the Effect of each side.
func (s *readSequencer) branch(info ExprInfo, n *Binary) Expr {
	left := s.fresh()
	test := &Name{ExprInfo: ExprInfo{Span: n.Left.Info().Span, Type: types.Bool}, Text: left}
	right := s.truth(n.Right)
	var choice Expr
	if n.Operator == syntax.And {
		choice = &If{ExprInfo: info, Condition: test, Then: right, Else: s.boolean(info, false)}
	} else {
		choice = &If{ExprInfo: info, Condition: test, Then: s.boolean(info, true), Else: right}
	}
	return &Do{ExprInfo: info, Steps: []Step{
		{Name: left, Value: s.truth(n.Left), Kind: syntax.EffectStep},
		{Value: choice, Kind: syntax.EffectStep},
	}}
}

func (s *readSequencer) fresh() string {
	name := "$read" + strconv.Itoa(s.next)
	s.next++
	return name
}

// lift copies x with each read replaced by a name bound by a step, in source order.
func (s *readSequencer) lift(x Expr, steps *[]Step) Expr {
	if !readsEffect(x) {
		return x
	}
	bind := func(info ExprInfo, effect Expr) Expr {
		name := s.fresh()
		*steps = append(*steps, Step{Name: name, Value: effect, Kind: syntax.EffectStep})
		return &Name{ExprInfo: ExprInfo{Span: info.Span, Type: types.Bool}, Text: name}
	}
	switch n := x.(type) {
	case *Binary:
		if n.Operator == syntax.And || n.Operator == syntax.Or {
			return bind(n.ExprInfo, s.branch(ExprInfo{Span: n.Span, Type: effectOfBool}, n))
		}
		left := s.lift(n.Left, steps)
		return &Binary{ExprInfo: n.ExprInfo, Operator: n.Operator, Left: left, Right: s.lift(n.Right, steps)}
	case *Unary:
		return &Unary{ExprInfo: n.ExprInfo, Operator: n.Operator, Operand: s.lift(n.Operand, steps)}
	case *Select:
		copied := *n
		copied.Value = s.lift(n.Value, steps)
		return &copied
	case *Call:
		function := s.lift(n.Function, steps)
		arguments := make([]Expr, len(n.Arguments))
		for i, argument := range n.Arguments {
			arguments[i] = s.lift(argument, steps)
		}
		call := &Call{ExprInfo: n.ExprInfo, Function: function, Arguments: arguments}
		if !callReadsEffect(n) {
			return call
		}
		call.Info().Type = callResult(n.Function.Info().Type)
		return bind(n.ExprInfo, call)
	case *Tuple:
		elements := make([]Expr, len(n.Elements))
		for i, element := range n.Elements {
			elements[i] = s.lift(element, steps)
		}
		return &Tuple{ExprInfo: n.ExprInfo, Elements: elements}
	case *Construct:
		copied := *n
		copied.Fields = s.liftFields(n.Fields, steps)
		return &copied
	case *Record:
		copied := *n
		copied.Fields = s.liftFields(n.Fields, steps)
		return &copied
	}
	if s.unsupported == "" {
		s.unsupported = fmt.Sprintf("%T", x)
	}
	return x
}

func (s *readSequencer) liftFields(fields []RecordField, steps *[]Step) []RecordField {
	lifted := make([]RecordField, len(fields))
	for i, field := range fields {
		lifted[i] = field
		lifted[i].Value = s.lift(field.Value, steps)
	}
	return lifted
}

// readsEffect reports whether evaluating x calls a function whose result is an Effect.
func readsEffect(x Expr) bool {
	found := false
	WalkExpr(x, func(node Expr) {
		if call, ok := node.(*Call); ok && callReadsEffect(call) {
			found = true
		}
	})
	return found
}

// callReadsEffect reports whether call's function ends in an Effect, however many
// arguments it takes: a service method is one.
func callReadsEffect(call *Call) bool {
	_, _, _, ok := types.EffectParts(callResult(call.Function.Info().Type))
	return ok
}

// callResult is the type a function type ends in.
func callResult(t types.Type) types.Type {
	for {
		arrow, isArrow := t.(types.Func)
		if !isArrow {
			return t
		}
		t = arrow.Result()
	}
}

// NamesBodilessFact reports whether pred calls a fact with no body, which a run cannot test.
func NamesBodilessFact(bodiless map[FactKey]bool, pred types.PredicateExpr) bool {
	return namesBodilessFact(bodiless, pred)
}
