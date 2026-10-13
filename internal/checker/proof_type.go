package checker

import (
	"fmt"
	"slices"

	"quill/internal/syntax"
	"quill/internal/types"
)

// A Proof's predicate names the bindings it is about. The checker keeps that
// identity in the type (design.md#proof-values), so a do step reads the fact from
// the type of the effect it runs, whatever form the effect takes.

// applyCallResult is the type a call has: the callee's result with each argument
// substituted for the parameter it binds, in every Proof the result carries. This
// is the dependent application rule (Rondon, Kawaguchi and Jhala, "Liquid Types",
// PLDI 2008, https://doi.org/10.1145/1375581.1375602, rule T-App).
func (c *Checker) applyCallResult(function types.Func, arguments []syntax.Expr, local map[string]localBinding) types.Type {
	names := function.ParameterNames()
	repl := make(map[string]types.PredicateExpr, len(names))
	for i, name := range names {
		if i < len(arguments) {
			repl[name] = c.argumentPredicate(arguments[i], local)
		}
	}
	return types.MapInlines(function.Result(), func(inline types.Inline, bound []string) types.Inline {
		inline.Predicate = substitutePredNames(inline.Predicate, repl, append(append([]string(nil), bound...), inline.Binder))
		return inline
	})
}

// argumentPredicate is the predicate an argument stands for once a call
// substitutes it. A pure term keeps the binding ID of each name it reads. Any
// other argument, such as an effect, a lambda or a call that is not pure, has no
// predicate. It becomes a fresh name that no written predicate uses, so a fact
// about it proves no goal.
func (c *Checker) argumentPredicate(argument syntax.Expr, local map[string]localBinding) types.PredicateExpr {
	if pred, ok := c.pureTerm(argument, local); ok {
		return pred
	}
	c.bindingSeq++
	return types.PredName{Name: c.sourceSlice(argument.Info().Span), ID: c.bindingSeq}
}

// pureTerm converts a pure syntax term to a predicate term. Each name the term
// reads keeps its binding ID.
func (c *Checker) pureTerm(expression syntax.Expr, local map[string]localBinding) (types.PredicateExpr, bool) {
	predicate, ok := syntax.PredicateFromExpr(expression)
	if !ok || !c.pureTermCalls(expression) {
		return nil, false
	}
	return mapPredNames(predicate, func(name types.PredName) types.PredicateExpr {
		if binding, found := local[name.Name]; found {
			name.ID = binding.id
		}
		return name
	}), true
}

func (c *Checker) pureTermCalls(expression syntax.Expr) bool {
	switch e := expression.(type) {
	case *syntax.Call:
		if !c.pureCall(e) || !c.pureTermCalls(e.Function) {
			return false
		}
		for _, argument := range e.Arguments {
			if !c.pureTermCalls(argument) {
				return false
			}
		}
	case *syntax.Construct:
		for _, field := range e.Fields {
			if !c.pureTermCalls(field.Value) {
				return false
			}
		}
	case *syntax.RecordExpr:
		if e.Base != nil {
			return false
		}
		for _, field := range e.Fields {
			if !c.pureTermCalls(field.Value) {
				return false
			}
		}
	case *syntax.Array:
		for _, item := range e.Elements {
			if item.Spread || !c.pureTermCalls(item.Value) {
				return false
			}
		}
	case *syntax.Tuple:
		for _, item := range e.Elements {
			if !c.pureTermCalls(item) {
				return false
			}
		}
	case *syntax.Select:
		return c.pureTermCalls(e.Value)
	case *syntax.Unary:
		return c.pureTermCalls(e.Operand)
	case *syntax.Binary:
		return c.pureTermCalls(e.Left) && c.pureTermCalls(e.Right)
	}
	return true
}

// predicateOpName is the predicate operator whose syntax kind is kind: the inverse
// of predicateOp.
func predicateOpName(kind syntax.Kind) (string, bool) {
	for _, op := range []string{"and", "or", "not", "==", "!=", "<", "<=", ">", ">=", "+", "-", "*"} {
		if predicateOp(op) == kind {
			return op, true
		}
	}
	return "", false
}

// tagParameterProofs rewrites the Proof predicates in each parameter's type so that
// they name this lambda's parameter bindings. A signature's Proof names its
// parameters by spelling, and the body may rebind those spellings (design.md#proof-values).
func (c *Checker) tagParameterProofs(child map[string]localBinding, names []string) {
	for _, name := range names {
		binding := child[name]
		binding.typ = tagProofNames(binding.typ, child, names)
		child[name] = binding
		c.bindingTypes[binding.id] = binding.typ
	}
}

// tagProofNames rewrites the Proof predicates in t so that each spelled parameter
// name in names carries that parameter's binding ID in child. A lambda's declared
// result names its parameters the same way, so the body's expected type is tagged
// with the same rewrite (design.md#proof-values).
func tagProofNames(t types.Type, child map[string]localBinding, names []string) types.Type {
	ids := make(map[string]int, len(names))
	for _, name := range names {
		ids[name] = child[name].id
	}
	// Each name keeps its own span: the occurrence in the signature is where a
	// demand that fails on it points.
	return types.MapInlines(t, proofMap(func(pred types.PredicateExpr, bound []string) types.PredicateExpr {
		return mapPredNames(pred, func(name types.PredName) types.PredicateExpr {
			id, ok := ids[name.Name]
			if !ok || name.ID != 0 || slices.Contains(bound, name.Name) {
				return name
			}
			return types.PredName{Name: name.Name, ID: id, At: name.At}
		})
	}))
}

// tagResultNames gives parameter references in a function result their binding
// identities while keeping each inline refinement's result binder local.
func tagResultNames(t types.Type, child map[string]localBinding, names []string) types.Type {
	ids := make(map[string]int, len(names))
	for _, name := range names {
		ids[name] = child[name].id
	}
	return types.MapInlines(t, func(inline types.Inline, bound []string) types.Inline {
		inline.Predicate = mapPredNames(inline.Predicate, func(name types.PredName) types.PredicateExpr {
			id, ok := ids[name.Name]
			if !ok || name.ID != 0 || name.Name == inline.Binder || slices.Contains(bound, name.Name) {
				return name
			}
			return types.PredName{Name: name.Name, ID: id, At: name.At}
		})
		return inline
	})
}

// proofMap lifts a predicate rewrite to the Proof refinements of a type: a
// refinement whose base is unit. Other refinements are left as they are. bound
// is the parameter names of the function types around the refinement.
func proofMap(rewrite func(pred types.PredicateExpr, bound []string) types.PredicateExpr) func(types.Inline, []string) types.Inline {
	return func(inline types.Inline, bound []string) types.Inline {
		if !types.Equal(inline.Base, types.Unit) {
			return inline
		}
		inline.Predicate = rewrite(inline.Predicate, bound)
		return inline
	}
}

// substitutePredNames replaces each name that repl keys and that refers to an
// enclosing binding. A name with a binding ID is already a binding, and a name
// that an enclosing function type declares is that function's own parameter, so
// neither is replaced.
func substitutePredNames(pred types.PredicateExpr, repl map[string]types.PredicateExpr, bound []string) types.PredicateExpr {
	return mapPredNames(pred, func(name types.PredName) types.PredicateExpr {
		if replacement, ok := repl[name.Name]; ok && name.ID == 0 && !slices.Contains(bound, name.Name) {
			return replacement
		}
		return name
	})
}

// mapPredNames rebuilds pred with each name replaced by what f returns for it.
func mapPredNames(pred types.PredicateExpr, f func(types.PredName) types.PredicateExpr) types.PredicateExpr {
	switch p := pred.(type) {
	case types.PredName:
		return f(p)
	case types.PredRecord:
		fields := make([]types.PredField, len(p.Fields))
		for i, field := range p.Fields {
			fields[i] = types.PredField{Name: field.Name, Value: mapPredNames(field.Value, f)}
		}
		p.Fields = fields
		return p
	case types.PredArray:
		elements := make([]types.PredicateExpr, len(p.Elements))
		for i, element := range p.Elements {
			elements[i] = mapPredNames(element, f)
		}
		p.Elements = elements
		return p
	case types.PredUnary:
		return types.PredUnary{Op: p.Op, Operand: mapPredNames(p.Operand, f), At: p.At}
	case types.PredBinary:
		return types.PredBinary{Op: p.Op, Left: mapPredNames(p.Left, f), Right: mapPredNames(p.Right, f), Operand: p.Operand, At: p.At}
	case types.PredSelect:
		return types.PredSelect{Value: mapPredNames(p.Value, f), Field: p.Field, At: p.At}
	case types.PredCall:
		arguments := make([]types.PredicateExpr, len(p.Arguments))
		for i, argument := range p.Arguments {
			arguments[i] = mapPredNames(argument, f)
		}
		return types.PredCall{Function: mapPredNames(p.Function, f), Arguments: arguments, At: p.At}
	case types.PredImplies:
		return types.PredImplies{Left: mapPredNames(p.Left, f), Right: mapPredNames(p.Right, f), At: p.At}
	}
	return pred
}

// proofFact is the fact a Proof's predicate states. Each name with a binding ID is
// rendered as that binding, so the decider compares it by identity.
func (c *Checker) proofFact(pred types.PredicateExpr) fact {
	args := map[string]syntax.Expr{}
	c.bindTaggedNames(pred, args)
	atom := predicateToSyntax(pred, args)
	return fact{atom: atom, checkText: c.sourceSlice(atom.Info().Span)}
}

// bindTaggedNames adds to args each name of pred that carries a binding ID, bound
// to that binding. predicateToSyntax reads args by predBindingKey, so a tagged
// name reads its binding and never a spelled name in the same scope.
func (c *Checker) bindTaggedNames(pred types.PredicateExpr, args map[string]syntax.Expr) {
	mapPredNames(pred, func(name types.PredName) types.PredicateExpr {
		if name.ID != 0 {
			node := &syntax.Name{Text: name.Name}
			c.bindings[node] = name.ID
			args[predBindingKey(name)] = node
		}
		return name
	})
}

func syntaxPos(p types.Pos) syntax.Position {
	return syntax.Position{File: p.File, Offset: p.Offset, Line: p.Line, Column: p.Column}
}

// syntaxSpan is a predicate node's span in the syntax package's form. A node the
// checker built has the zero span, and placeAt gives it the signature's span.
func syntaxSpan(span types.Span) syntax.Span {
	return syntax.Span{
		Start: syntaxPos(span.Start),
		End:   syntaxPos(span.End),
	}
}

// predBindingKey is the key a name takes in predicateToSyntax's argument map. A
// name with a binding ID has a key of its own, so it never matches a spelled name.
func predBindingKey(name types.PredName) string {
	if name.ID == 0 {
		return name.Name
	}
	return fmt.Sprintf("%s#%d", name.Name, name.ID)
}

// narrowProofCall reports whether a call's proof is one parameter's check, and if
// so returns the facts of narrowing the check's argument. The declared result
// names the parameter, so the call's argument syntax is needed to narrow it.
func (c *Checker) narrowProofCall(call *syntax.Call, checked *Call) ([]fact, bool) {
	function, ok := c.u.Resolve(checked.Function.Info().Type).(types.Func)
	if !ok {
		return nil, false
	}
	result := function.Result()
	if _, _, value, isEffect := types.EffectParts(c.u.Resolve(result)); isEffect {
		result = value
	}
	inline, ok := c.u.Resolve(result).(types.Inline)
	if !ok || !types.Equal(inline.Base, types.Unit) {
		return nil, false
	}
	name, ok := inline.Predicate.(types.PredName)
	if !ok || name.ID != 0 {
		return nil, false
	}
	for i, pname := range function.ParameterNames() {
		if pname == name.Name && i < len(call.Arguments) && i < len(checked.Arguments) {
			return c.narrowFacts(call.Arguments[i], checked.Arguments[i]), true
		}
	}
	return nil, false
}
