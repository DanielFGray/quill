package checker

import (
	"fmt"

	"quill/internal/syntax"
)

// auditBounded checks the promise a `let bounded` binding makes: its recursive
// group runs in constant stack, because every call from a member to a member is
// in tail position, so the emitter can run the group as one loop
// (design.md#stack-safe-recursion).
//
// The promise covers the whole group, not the one binding. The group is what the
// emitter turns into a loop, so a member the author left as `let rec` puts a
// call the loop cannot make inside the promised chain. The diagnostic names the
// member, because the fix is to mark it rather than to weaken the rule.
//
// Saturation is not checked here. The type system already rejects a call with the
// wrong number of arguments, so every call reaching this audit is saturated and
// the emitter's jump is correct for its arity. What the type system cannot say is
// whether work follows the call, and that is the whole of this rule.
//
// Tail-modulo-constructor calls are not accepted yet. The emitter has no machine
// for them, so accepting one here would promise constant stack for a group that
// still calls; the diagnostic says so instead.
func (c *Checker) auditBounded(file *syntax.File, program *Program) {
	spans := map[string]syntax.Span{}
	bodies := map[string]syntax.Expr{}
	bounded := map[string]bool{}
	for _, decl := range file.Declarations {
		d, ok := decl.(*syntax.RecDecl)
		if !ok {
			continue
		}
		spans[d.Name] = d.Span
		bodies[d.Name] = d.Body
		bounded[d.Name] = d.Promise == syntax.PromiseBounded
	}
	arities := map[string]int{}
	for name, body := range bodies {
		arities[name] = len(ownParams(body))
	}
	promises := map[string]bool{}
	for _, group := range program.Order {
		if len(group) == 0 {
			continue
		}
		promised := ""
		for _, name := range group {
			if bounded[name] {
				promised = name
			}
		}
		if promised == "" {
			continue
		}
		members := make(map[string]bool, len(group))
		for _, name := range group {
			members[name] = true
		}
		// Only a group that got here without a new diagnostic keeps the promise.
		// A program with diagnostics is not emitted, but the map must still say
		// what the checker verified, not what it merely saw.
		before := len(c.diagnostics)
		for _, name := range group {
			if !bounded[name] {
				c.report(spans[name], "bounded",
					"let bounded "+promised+" promises its whole recursive group, so group member "+
						name+" must be let bounded too", nil, nil)
			}
		}
		for _, name := range group {
			params, body := ownSignature(bodies[name])
			c.boundedIn(body, name, members, arities, true, NewScope(paramSet(params)))
		}
		if len(c.diagnostics) == before {
			for _, name := range group {
				promises[name] = true
			}
		}
	}
	program.BoundedGroups = promises
}

// boundedIn reports every use in one member's body that the driver loop cannot
// turn into a jump. tail says whether x stands in its parent's result position,
// so a call that is the returned value qualifies and a call whose result is
// used does not.
//
// Every occurrence of a group member is resolved by lexical scope, and every
// resolved use must be a direct tail call. A local binding that shadows a
// member is a different function, so calling it is not a call inside the
// group; a use of the member anywhere else — a record field, an argument, a
// returned or stored value, a condition — cannot be proven to become a jump,
// and is diagnosed the same way wherever it stands. There are no
// per-container cases: the rule is about the use, not the shape around it.
//
// A let or do binding whose value is a bare reference to a member is a
// transparent alias for it, so a direct tail call through the alias is the
// same direct call. The emitter resolves the same aliases before planning, so
// checker and driver share one resolved-call representation.
//
// This mirrors the emitter's own walk over the checked tree in mutual.go. The
// two see different trees, so a group the checker accepts here is re-checked by
// the emitter against what it is about to write; both must agree, and a test
// asserts that they do.
func (c *Checker) boundedIn(x syntax.Expr, member string, members map[string]bool, arities map[string]int, tail bool, scope *Scope) {
	if x == nil {
		return
	}
	// use diagnoses one resolved occurrence of a group member that is not a
	// direct tail call. The message names the member used, what the driver
	// needs, and the member the use sits in, so the report points at the line
	// to change.
	use := func(node syntax.Expr, target string) {
		c.report(node.Info().Span, "bounded",
			"a let bounded use of "+target+" must be a direct tail call with "+arityPhrase(arities[target])+
				", so this use cannot become a jump (in "+member+")",
			nil, nil)
	}
	switch n := x.(type) {
	case *syntax.Call:
		if fn, ok := n.Function.(*syntax.Name); ok {
			if target, isMember := scope.Resolve(fn.Text, members); isMember {
				if !tail {
					use(n.Function, target)
				}
				for _, arg := range n.Arguments {
					c.boundedIn(arg, member, members, arities, false, scope)
				}
				return
			}
		}
		c.boundedIn(n.Function, member, members, arities, false, scope)
		for _, arg := range n.Arguments {
			c.boundedIn(arg, member, members, arities, false, scope)
		}
	case *syntax.Name:
		if target, isMember := scope.Resolve(n.Text, members); isMember {
			use(n, target)
		}
	case *syntax.Lambda:
		// A nested lambda is a value: the member returns the closure, and a call
		// inside its body runs in the closure's own frame when it is invoked.
		c.boundedIn(n.Body, member, members, arities, false, scope.Extend(lambdaParams(n)))
	case *syntax.Construct:
		c.boundedIn(n.Constructor, member, members, arities, false, scope)
		for _, f := range n.Fields {
			c.boundedIn(f.Value, member, members, arities, false, scope)
		}
	case *syntax.RecordExpr:
		c.boundedIn(n.Base, member, members, arities, false, scope)
		c.boundedIn(n.Overlay, member, members, arities, false, scope)
		for _, f := range n.Fields {
			c.boundedIn(f.Value, member, members, arities, false, scope)
		}
	case *syntax.Select:
		c.boundedIn(n.Value, member, members, arities, false, scope)
	case *syntax.Unary:
		c.boundedIn(n.Operand, member, members, arities, false, scope)
	case *syntax.Binary:
		c.boundedIn(n.Left, member, members, arities, false, scope)
		c.boundedIn(n.Right, member, members, arities, false, scope)
	case *syntax.RangeExpr:
		c.boundedIn(n.Lo, member, members, arities, false, scope)
		c.boundedIn(n.Hi, member, members, arities, false, scope)
	case *syntax.IfExpr:
		c.boundedIn(n.Condition, member, members, arities, false, scope)
		c.boundedIn(n.Then, member, members, arities, tail, scope)
		c.boundedIn(n.Else, member, members, arities, tail, scope)
	case *syntax.MatchExpr:
		c.boundedIn(n.Value, member, members, arities, false, scope)
		for _, arm := range n.Arms {
			c.boundedIn(arm.Body, member, members, arities, tail, scope.Extend(arm.Pattern.BoundNames()))
		}
	case *syntax.DoExpr:
		inner := scope
		for i, step := range n.Steps {
			if step.Binding != nil {
				if target, isAlias := aliasDefinition(inner, step.Binding.Name, step.Value, members); isAlias {
					inner = aliasScope(inner, step.Binding.Name, target)
					continue
				}
			}
			c.boundedIn(step.Value, member, members, arities, tail && i == len(n.Steps)-1, inner)
			if step.Binding != nil {
				inner = inner.Extend([]string{step.Binding.Name})
			}
		}
		c.boundedIn(n.Result, member, members, arities, tail, inner)
	case *syntax.ProvideExpr:
		c.boundedIn(n.Layers, member, members, arities, false, scope)
		c.boundedIn(n.Body, member, members, arities, tail, scope)
	case *syntax.LetExpr:
		inner := scope
		for _, binding := range n.Bindings {
			if target, isAlias := aliasDefinition(inner, binding.Name, binding.Value, members); isAlias {
				inner = aliasScope(inner, binding.Name, target)
				continue
			}
			c.boundedIn(binding.Value, member, members, arities, false, inner)
			inner = inner.Extend([]string{binding.Name})
		}
		c.boundedIn(n.Body, member, members, arities, tail, inner)
	case *syntax.Array:
		for _, element := range n.Elements {
			c.boundedIn(element.Value, member, members, arities, false, scope)
		}
	case *syntax.Tuple:
		for _, element := range n.Elements {
			c.boundedIn(element, member, members, arities, false, scope)
		}
	}
}

// aliasDefinition reports whether a binding defines a transparent alias: its
// value is a bare reference resolving to target, a group member. The defining
// occurrence is the declaration, not an invocation, so it is not audited as a
// use; every later use of the alias resolves to the member and is audited as
// one. Anything else introduces a new binding that shadows.
func aliasDefinition(scope *Scope, name string, value syntax.Expr, members map[string]bool) (string, bool) {
	ref, ok := value.(*syntax.Name)
	if !ok {
		return "", false
	}
	target, isMember := scope.Resolve(ref.Text, members)
	if !isMember {
		return "", false
	}
	return target, true
}

// aliasScope records a transparent alias. Binding identity is preserved by
// the emitter, which renames locals reusing a member's name before resolving
// aliases — so a self-named alias keeps the outer function's semantics, and
// needs no restriction here.
func aliasScope(scope *Scope, name, target string) *Scope {
	return scope.Alias(name, target)
}

func arityPhrase(arity int) string {
	if arity == 1 {
		return "1 argument"
	}
	return fmt.Sprintf("%d arguments", arity)
}

func paramSet(params []string) map[string]bool {
	bound := make(map[string]bool, len(params))
	for _, param := range params {
		bound[param] = true
	}
	return bound
}

func lambdaParams(n *syntax.Lambda) []string {
	names := make([]string, len(n.Parameters))
	for i, parameter := range n.Parameters {
		names[i] = parameter.Name
	}
	return names
}

// ownSignature peels a declaration's own parameter lambdas and returns their
// names with the body they wrap. Those lambdas are the member's parameters, so
// a call in the body they wrap is in the member's tail position; a lambda
// further in is a nested closure, which boundedIn already treats as a value.
func ownSignature(x syntax.Expr) ([]string, syntax.Expr) {
	var params []string
	for {
		lambda, ok := x.(*syntax.Lambda)
		if !ok {
			return params, x
		}
		params = append(params, lambdaParams(lambda)...)
		x = lambda.Body
	}
}

// ownParams lists the parameter names ownSignature peels.
func ownParams(x syntax.Expr) []string {
	params, _ := ownSignature(x)
	return params
}
