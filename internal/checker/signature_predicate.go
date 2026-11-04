package checker

import (
	"slices"

	"quill/internal/syntax"
	"quill/internal/types"
)

// checkPredicateDemands checks a signature's predicate (a `requires` clause or a
// Proof goal) as a bool expression over the function's parameters, so every call
// inside it meets its own `requires` through the ordinary demand code: an index
// read `Array.at(xs, i)` needs its bounds from the conjuncts to its left, and a
// user function needs its demand likewise (design.md#predicate-demands). Predicate
// aliases expand first. A fact atom, an Effect-valued check call such as a service
// method, reads as the bool it reports, so its own demand is checked like any
// call's. A predicate that names a parameter the lambda does not bind is left
// alone, as the assumed-fact code leaves it. span is where a diagnostic points
// for a node with no source range of its own. The nodes the parser read keep
// theirs (design.md#predicate-demands), so a failing read points at itself.
// It returns the alias-expanded predicate with each comparison's operand type
// set (typedRequires), or nil when a parameter is not bound and nothing was
// checked.
func (c *Checker) checkPredicateDemands(pred types.PredicateExpr, params []string, local map[string]localBinding, span syntax.Span) types.PredicateExpr {
	c.validateFactUses(c.signatureSpan(span), pred)
	for _, name := range params {
		if _, bound := local[name]; !bound {
			return nil
		}
	}
	pred = c.expandPredicateAliasExpr(pred)
	// The enclosing binding's queued demands are not solved yet; this predicate's
	// are discharged on their own.
	queued := c.demands
	c.demands = nil
	checked := c.inferPredicate(pred, params, local, span)
	c.dischargeDemands()
	c.demands = queued
	return c.typedRequires(pred, checked)
}

// typeSignaturePredicate types the precondition of a signature's function type once,
// when the signature is read, so protocol-fact selection sees the types of a written
// fact use's term arguments at every call, whether the caller is checked before the
// callee's body or after. The predicate is typed in a scope that binds each parameter
// to its declared type, through the inference and typedRequires that the lambda check
// uses, with the type variables of the signature held rigid. The lambda check reports
// what the predicate's own calls demand and what is malformed, so this reading
// reports nothing and leaves no demand or constraint behind. A type with no
// precondition, or one that is not a function, is returned as it is.
func (c *Checker) typeSignaturePredicate(signature types.Qualified, span syntax.Span) types.Type {
	function, ok := signature.Type.(types.Func)
	if !ok || function.Precondition() == nil {
		return signature.Type
	}
	precondition := function.Precondition()
	local := map[string]localBinding{}
	for i, name := range precondition.Params {
		if name == "" || i >= len(function.Parameters()) {
			continue
		}
		c.bindLocal(local, name, function.Parameters()[i])
	}
	for _, name := range precondition.Params {
		if _, bound := local[name]; !bound && name != "" {
			return signature.Type
		}
	}
	diagnostics, demands, constraints := len(c.diagnostics), c.demands, c.activePredicates
	var typed types.PredicateExpr
	c.u.Rigidly(signature, func() {
		pred := c.expandPredicateAliasExpr(precondition.Predicate)
		c.demands = nil
		checked := c.inferPredicate(pred, precondition.Params, local, span)
		typed = c.typedRequires(precondition.Predicate, checked)
	})
	c.diagnostics, c.demands, c.activePredicates = c.diagnostics[:diagnostics], demands, constraints
	return function.WithPrecondition(precondition.Params, typed)
}

// inferPredicate infers a predicate as the bool expression over the parameters in
// local that it reads as, and returns the checked tree.
func (c *Checker) inferPredicate(pred types.PredicateExpr, params []string, local map[string]localBinding, span syntax.Span) Expr {
	expression := c.constructorTerms(c.predicateSyntaxAt(pred, params, local, c.signatureSpan(span)))
	c.readingPredicate = true
	checked := c.infer(expression, local, nil)
	c.readingPredicate = false
	return checked
}

// typedRequires copies pred with the operand type of each comparison, read from
// the checked tree that pred was inferred as. The two trees have the same shape
// for the forms a `requires` clause uses, so a node that does not match keeps a
// nil operand type, and the emitter refuses that comparison rather than guess
// its equality. Calls keep nil types below them: a comparison inside a call
// argument is not typed.
func (c *Checker) typedRequires(pred types.PredicateExpr, tree Expr) types.PredicateExpr {
	switch p := pred.(type) {
	case types.PredBinary:
		binary, ok := tree.(*Binary)
		if !ok {
			return p
		}
		p.Operand = c.u.Resolve(binary.Left.Info().Type)
		p.Left = c.typedRequires(p.Left, binary.Left)
		p.Right = c.typedRequires(p.Right, binary.Right)
		return p
	case types.PredUnary:
		unary, ok := tree.(*Unary)
		if !ok {
			return p
		}
		p.Type = c.u.Resolve(unary.Operand.Info().Type)
		p.Operand = c.typedRequires(p.Operand, unary.Operand)
		return p
	case types.PredRecord:
		if record, ok := tree.(*Record); ok {
			p.Fields = c.typedPredicateFields(p.Fields, record.Fields)
		}
		if construct, ok := tree.(*Construct); ok {
			p.Representation = construct.Representation
			p.Fields = c.typedPredicateFields(p.Fields, construct.Fields)
		}
		return p
	case types.PredCall:
		// A constructor call with the wrong number of arguments is already a
		// diagnostic. It stays a call, because a record needs a value per field.
		if construct, ok := tree.(*Construct); ok && len(construct.Fields) == len(p.Arguments) {
			fields := make([]types.PredField, len(construct.Fields))
			for i, field := range construct.Fields {
				fields[i] = types.PredField{Name: field.Label, Value: c.typedRequires(p.Arguments[i], field.Value)}
			}
			return types.PredRecord{Constructor: construct.Constructor, Representation: construct.Representation, Fields: fields, At: p.At}
		}
		if call, ok := tree.(*Call); ok {
			arguments := slices.Clone(p.Arguments)
			argTypes := make([]types.Type, len(arguments))
			for i := range arguments {
				if i < len(call.Arguments) {
					arguments[i] = c.typedRequires(arguments[i], call.Arguments[i])
					argTypes[i] = c.groundType(call.Arguments[i].Info().Type)
				}
			}
			p.Arguments = arguments
			p.ArgTypes = argTypes
		}
		return p
	case types.PredArray:
		if array, ok := tree.(*Array); ok {
			elements := slices.Clone(p.Elements)
			for i := range elements {
				if i < len(array.Elements) {
					elements[i] = c.typedRequires(elements[i], array.Elements[i].Value)
				}
			}
			p.Elements = elements
		}
		return p
	}
	return pred
}

// groundType is t resolved, or nil when it still holds a variable: a recorded
// argument type must mean the same in every instantiation of the function type
// that stores it (types.PredCall).
func (c *Checker) groundType(t types.Type) types.Type {
	if t == nil {
		return nil
	}
	resolved := c.u.Resolve(t)
	if types.HasFreeVariable(resolved) {
		return nil
	}
	return resolved
}

// typedPredicateFields is fields with each value typed from the checked field of the
// same label. It copies, because the slice may belong to a stored function type.
func (c *Checker) typedPredicateFields(fields []types.PredField, checked []RecordField) []types.PredField {
	out := slices.Clone(fields)
	for i := range out {
		for _, field := range checked {
			if field.Label == out[i].Name {
				out[i].Value = c.typedRequires(out[i].Value, field.Value)
				break
			}
		}
	}
	return out
}

// predicateSyntaxAt is predicateSyntax with every node placed at span.
func (c *Checker) predicateSyntaxAt(pred types.PredicateExpr, params []string, local map[string]localBinding, span syntax.Span) syntax.Expr {
	return placeAt(c.predicateSyntax(pred, params, local), span)
}

// placeAt gives every node without a position the span, and every literal its
// type, as the parser does for a written expression.
func placeAt(expression syntax.Expr, span syntax.Span) syntax.Expr {
	walkSyntaxUntil(expression, func(node syntax.Expr) bool {
		if node.Info().Span.Start.Line == 0 {
			node.Info().Span = span
		}
		if literal, ok := node.(*syntax.Literal); ok && literal.Type == nil {
			switch literal.Kind {
			case syntax.IntLit:
				literal.Type = types.Int
			case syntax.FloatLit:
				literal.Type = types.Float
			case syntax.StringLit:
				literal.Type = types.String
			case syntax.True, syntax.False:
				literal.Type = types.Bool
			}
		}
		return false
	})
	return expression
}

// signatureSpan is where a diagnostic about the current binding's signature
// predicate points, for a node the checker built: the start of its type
// signature, or of the lambda when the binding has none. The span is empty, so
// a diagnostic names that node's operands by value instead of quoting text.
func (c *Checker) signatureSpan(fallback syntax.Span) syntax.Span {
	for _, declaration := range c.currentDeclarations {
		if signature, ok := declaration.(*syntax.TypeSig); ok && signature.Name == c.currentBindingName {
			return syntax.Span{Start: signature.Span.Start, End: signature.Span.Start}
		}
	}
	return syntax.Span{Start: fallback.Start, End: fallback.Start}
}
