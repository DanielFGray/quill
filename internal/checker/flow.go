package checker

import (
	"fmt"
	"strings"

	"quill/internal/syntax"
	"quill/internal/types"
)

// flow checks that the value v, of inferred type actual, meets the expected
// type (design.md#refined-types-are-nominal). A refined type is nominal during inference: unifying `Port`
// with `int` fails, and a refinement inside a type argument is invariant. The
// subtype rule lives here, and every point where a value meets an expected
// type calls here: a call argument, an operator operand, a binding's declared
// type, a constructor field, and a lambda body against its declared result.
// Two sibling values with no direction between them combine with join instead.
// Symmetric unification, where either side is still unknown, stays unify. A
// refined actual R against its expected base widens, because a refined value
// is its base at run time. Any other actual against an expected refined R is
// the refinement diagnostic, which names the value, the predicate from its
// source span, and the `R.check` escape.
func (c *Checker) flow(span syntax.Span, name string, expected, actual types.Type, value syntax.Expr) bool {
	return c.comparingReturned(value, func() bool { return c.flowValue(span, name, expected, actual, value) })
}

// flowValue is the subtype relation by edges (doc/research/subtype-inference.md, section
// 3.2): the shapes unify with their slots left out, an unknown that meets a refined
// position takes a slot of its own, and each pair of positions adds the edge of its
// variance. An edge between two constants is decided here, where the value's facts are
// known; an edge that holds a qualifier variable is the solver's, at the end of the
// declaration. Two rules come first. A union's cases are labelled by their printed
// types, refinements included, so a value meets a union as one of its cases, and an
// unknown or another union meets it whole (design.md#union-joins). A single-constructor
// ADT meets the record a field access inferred through its one constructor's fields
// (design.md#field-access).
func (c *Checker) flowValue(span syntax.Span, name string, expected, actual types.Type, value syntax.Expr) bool {
	expected, actual = c.u.Head(expected), c.u.Head(actual)
	expectedUnion, isUnion := expected.(types.UnionType)
	_, actualUnion := actual.(types.UnionType)
	_, actualVar := actual.(types.Var)
	if isUnion && !actualVar {
		return c.inject(span, name, expectedUnion, actual)
	}
	if isUnion || actualUnion {
		return c.unify(span, name, expected, actual)
	}
	if view, ok := c.singleConstructorRecord(expected, actual); ok {
		return c.unify(span, name, expected, view)
	}
	if _, record := expected.(types.RecordType); record {
		if app, ok := actual.(types.Apply); ok && len(c.constructorsOf(constructorID(app.Con))) > 1 {
			c.report(span, name, "S8: field access requires a record or single-constructor ADT, and "+c.print(c.u.Resolve(actual))+" has more than one constructor. Annotate the parameter with its type", nil, nil)
			return false
		}
	}
	site := c.newFlowSite(span, name, value, actual, expected)
	c.u.Site = unifySite{span: span, name: name}
	err := c.u.Subtype(actual, expected, site)
	c.u.Site = nil
	if err != nil {
		// The shapes were unified with their slots left out; the message names the types
		// as written, refinements included.
		if m, ok := err.(*types.MismatchError); ok {
			m.Left, m.Right = c.u.Resolve(expected), c.u.Resolve(actual)
			if reason, ok := c.recordForNamedRecord(expected, actual); ok {
				m.Reason = reason
			}
		}
		c.reportUnify(span, name, err.Error(), expected, actual, err)
		return false
	}
	return c.decideConstantEdges(site)
}

// recordForNamedRecord is the mismatch reason for a record where a named record
// type is expected: the sentence says what to write, because the two printed
// types do not. A named record type is a single-constructor ADT, which is built
// by its constructor and not by a bare record literal.
func (c *Checker) recordForNamedRecord(expected, actual types.Type) (string, bool) {
	if _, record := c.u.Head(actual).(types.RecordType); !record {
		return "", false
	}
	app, ok := c.u.Head(expected).(types.Apply)
	if !ok {
		return "", false
	}
	// The constructor's name may differ from the type's: `type Wrapper = | Box { v:
	// int }` is built as Box { v: ... }. The hint spells it as this file binds it,
	// `Geo.Box` under a namespace.
	parent := constructorID(app.Con)
	var declared DeclarationID
	var con constructor
	count := 0
	for n, k := range c.constructorsOfType(parent) {
		declared, con, count = n, k, count+1
	}
	if count != 1 || c.foreignOpaque(con) || len(con.order) == 0 {
		return "", false
	}
	spellings := c.scope.spellings(declared)
	if len(spellings) == 0 {
		return "", false
	}
	conName := spellings[0]
	fields := make([]string, 0, len(con.order))
	for _, field := range con.order {
		fields = append(fields, field+": ...")
	}
	name := app.Con.Name
	return name + " is a named record type; build it as " + conName + " { " + strings.Join(fields, ", ") +
		" }, or declare " + name + " with alias for a structural record", true
}

// flowPart is flow for one part of a literal whose expected type is known: a
// record field, a tuple element or an array element. The part meets its expected
// part by the subtype rule, so a refined value widens to its base, a base value
// enters a nominal refined type only with its predicate proven, and a part meets
// an inline refinement by implication. The literal takes the expected part as its
// type. It stays apart from flow's own lifting through records (Unifier.Subtype) because
// it reads the part's expression, which proving a base value into a refined part
// needs (design.md#refined-types-are-nominal).
func (c *Checker) flowPart(span syntax.Span, name string, expected types.Type, value Expr, part syntax.Expr) types.Type {
	actual := value.Info().Type
	if expected == nil {
		return actual
	}
	start := len(c.diagnostics)
	if !c.flow(span, name, expected, actual, part) {
		text := c.sourceSlice(part.Info().Span)
		if text == "" {
			text = "this value"
		}
		sentence := fmt.Sprintf("%s expects %s, but %s has type %s", name,
			c.printHoles(c.u.Resolve(expected)), text, c.printHoles(c.u.Resolve(actual)))
		c.rewriteMismatch(start, span, sentence)
	}
	for i := start; i < len(c.diagnostics); i++ {
		c.diagnostics[i].Part = true
	}
	// The part takes its expected type, with the Host mark of its value carried onto it
	// (design.md#foreign-host-type).
	return types.CarryHost(c.u.Resolve(expected), c.u.Resolve(actual))
}

// constructorsOf lists the constructors of the named type, in no fixed order.
func (c *Checker) constructorsOf(typeName DeclarationID) []constructor {
	var found []constructor
	for _, con := range c.constructorsOfType(typeName) {
		found = append(found, con)
	}
	return found
}

// singleConstructorRecord is the record a single-constructor ADT presents where a
// record is expected: its one constructor's fields, in declaration order. It
// applies only when expected is a record and actual is that ADT. A multi-constructor
// type has no such record, because its values carry a tag.
func (c *Checker) singleConstructorRecord(expected, actual types.Type) (types.Type, bool) {
	if _, record := c.u.Head(expected).(types.RecordType); !record {
		return nil, false
	}
	app, ok := c.u.Head(actual).(types.Apply)
	if !ok {
		return nil, false
	}
	constructors := c.constructorsOf(constructorID(app.Con))
	if len(constructors) != 1 || c.foreignOpaque(constructors[0]) {
		return nil, false
	}
	_, fields := c.instantiateConstructor(constructors[0])
	var row types.Type = types.RowEmpty{}
	order := constructors[0].order
	for i := len(order) - 1; i >= 0; i-- {
		row = types.Member(order[i], fields[order[i]], row)
	}
	return types.Record(row), true
}

// inlineImplied reports whether the predicate an inline refinement states, read
// at value, follows from the facts in hand (design.md#refined-types-are-nominal,
// design.md#result-facts, design.md#proof-values). The refinement's binder
// stands for the value, so `bool where b -> b => P` asks whether `value => P`
// holds, and a proof `unit where _ -> P` asks whether P does.
func (c *Checker) inlineImplied(inline types.Where, inlineBase types.Type, value syntax.Expr) bool {
	args := map[string]syntax.Expr{}
	if inline.Binder != "" {
		args[inline.Binder] = c.assumeAsValue(value)
	}
	c.bindTaggedNames(inline.Predicate, args)
	facts := c.knownFactsAt(nil)
	if implies, ok := inline.Predicate.(types.PredImplies); ok {
		// `L => R` holds where R follows from the facts and L.
		return c.entails(predicateToSyntax(implies.Right, args), append(facts, predicateToSyntax(implies.Left, args)))
	}
	return c.entails(predicateToSyntax(inline.Predicate, args), facts)
}

// inlineFactPred returns the fact an inline refinement states: the right side of
// a result fact `b => c`, or the whole predicate of a proof `unit where _ -> P`
// (design.md#proof-values). It reports false for an inline that states neither.
func inlineFactPred(inline types.Where, inlineBase types.Type) (types.PredicateExpr, bool) {
	if implies, ok := inline.Predicate.(types.PredImplies); ok {
		return implies.Right, true
	}
	if types.Equal(inlineBase, types.Unit) {
		return inline.Predicate, true
	}
	return nil, false
}

// joinEffects is the join of two Effect values whose types differ: the join of
// their success types, with their requirements and error rows composed as the
// arms of an Effect match compose them.
func (c *Checker) joinEffects(span syntax.Span, name string, a, b types.Type, sides [2]sibling) (types.Type, bool) {
	leftR, leftE, leftA, leftOK := c.effectRows(a)
	rightR, rightE, rightA, rightOK := c.effectRows(b)
	if !leftOK || !rightOK {
		return nil, false
	}
	// A success type is no one expression, so neither side carries a value to prove over.
	joined := c.joinBranches(span, name, leftA, rightA, [2]sibling{{span: sides[0].span}, {span: sides[1].span}})
	return types.EffectOf(types.Record(c.composeRows(span, []types.Type{leftR, rightR})), c.composeRows(span, []types.Type{leftE, rightE}), joined), true
}

// refinementBase reads through every refinement to the base: a refined operand
// runs as its base value, so an operator reads the base to decide the result. A
// stacked refinement, an inline over a named one, reads through both.
func (c *Checker) refinementBase(t types.Type) types.Type {
	for {
		slotted, ok := c.u.Head(t).(types.Slotted)
		if !ok {
			return c.u.Resolve(t)
		}
		t = slotted.Rest()
	}
}

// widenedOperands reads two operator operands through any refinement: a
// refined operand runs as its base value, so the pair is decided on bases.
// Operands without a refinement pass through untouched, keeping the exact
// types unification reports on.
func (c *Checker) widenedOperands(left, right types.Type) (types.Type, types.Type) {
	if c.isRefinement(left) {
		left = c.refinementBase(left)
	}
	if c.isRefinement(right) {
		right = c.refinementBase(right)
	}
	return left, right
}

// ordResolutionType returns the type on which Ord should be resolved for a
// comparison operand: the operand as written, walking a named refinement to its
// base only when no Ord implementation exists for it. A refined scalar honors
// its own Ord when one is declared, and falls back to its base's comparison
// only when none is (design.md#ord).
func (c *Checker) ordResolutionType(operand types.Type) types.Type {
	resolved := c.u.Resolve(operand)
	if r, rBase, ok := types.NamedOuter(resolved); ok {
		if r.Module != "" {
			pred := types.Predicate{Module: CoreOrdDeclarationID.Module, Protocol: CoreOrdDeclarationID.Name, Args: []types.Type{resolved}}
			if c.hasImplementation(pred) {
				return resolved
			}
		}
		return c.ordResolutionType(rBase)
	}
	// Inline refinements are structural and always widen to their base.
	if _, rBase, ok := types.WhereOuter(resolved); ok {
		return c.ordResolutionType(rBase)
	}
	return resolved
}

// hasImplementation reports whether an implementation exists for the predicate.
func (c *Checker) hasImplementation(pred types.Predicate) bool {
	key := NewImplementationKey(DeclarationID{Module: pred.Module, Name: pred.Protocol}, typeConstructorIDs(pred.Args)...)
	_, ok := c.externalImplementations[key]
	return ok
}

func typeConstructorIDs(args []types.Type) []DeclarationID {
	var ids []DeclarationID
	for _, arg := range args {
		id, concrete := typeConstructorID(arg)
		if concrete {
			ids = append(ids, id)
		} else {
			ids = append(ids, DeclarationID{})
		}
	}
	return ids
}

func (c *Checker) isRefinement(t types.Type) bool {
	switch c.u.Head(t).(type) {
	case types.Slotted:
		return true
	default:
		return false
	}
}
