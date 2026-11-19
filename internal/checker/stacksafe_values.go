package checker

import (
	"slices"

	"quill/internal/syntax"
	"quill/internal/types"
)

// escapeHatch ends every diagnostic of the call-site rules: the way across a boundary
// that drops the depth is a function the marked code may call as an ordinary callee.
const escapeHatch = "; move the call into an unmarked named Quill function outside every marked group, and call that function from here"

// stacksafeCalls checks the rules that read one call of marked code against the types
// of its callee and arguments (design.md#stacksafe-rules):
//
//   - callback rule: a foreign import, a service method or a native receives no
//     function value, because the host would call it back and drop the depth;
//   - value rule: a function value that can reach a marked function goes to no resolved
//     unmarked callee, because the callee cannot pass the depth on;
//   - Host rule: a Host value (design.md#foreign-host-type) is neither called nor passed
//     to a marked function, because the depth argument would reach host code as data.
//
// A marked function named as a value in unmarked code is unmarked, and the path rule
// already marks every named function that marked code reaches and that reaches marked
// code, so the second half of the value rule (an unmarked named value passed to a
// marked callee) has no case left for the path rule to miss.
//
// The checker reads the types and the call graph, not the shape of one call: a Host value
// kept in a `let` or a record field has the Host type there too.
type stacksafeCalls struct {
	c *Checker
	// marked is every marked top-level function of this module.
	marked map[string]bool
	// reachesMarked is every top-level binding with a call path to a marked function.
	reachesMarked map[string]bool
	// locals maps a local name to the values bound to it anywhere in the body being
	// read, so a name that holds a function can be followed to its definition. The
	// body is small, and two bindings of one name are both followed: a name is
	// treated as reaching marked code if any binding of it does.
	locals map[string][]Expr
}

func (c *Checker) auditStacksafeCalls(program *Program, marked map[string]bool, reachesMarked map[string]bool) {
	audit := &stacksafeCalls{c: c, marked: marked, reachesMarked: reachesMarked}
	for _, binding := range program.Bindings {
		if !marked[binding.Name] {
			continue
		}
		audit.locals = collectLocals(binding.Value)
		scopeWalk(binding.Value, NewScope(nil), nil, func(node Expr, scope *Scope) bool {
			if call, ok := node.(*Call); ok {
				audit.call(call, scope)
			}
			return true
		})
	}
}

type calleeKind int

const (
	calleeUnresolved calleeKind = iota
	calleeHost                  // a foreign import, a service method or a native: runs host code
	calleeMarked
	calleeUnmarked
)

func (a *stacksafeCalls) call(call *Call, scope *Scope) {
	if fn, ok := a.c.u.Resolve(call.Function.Info().Type).(types.Func); ok && fn.IsHost() {
		a.c.report(call.Info().Span, describe(call.Function),
			"let stacksafe code cannot call "+describe(call.Function)+", a Host value (a function a foreign call returned): its real arity is not checked, and the depth argument would reach it as data"+escapeHatch, nil, nil)
		return
	}
	kind := a.callee(call.Function, scope)
	for _, arg := range call.Arguments {
		typ := a.c.u.Resolve(arg.Info().Type)
		switch {
		case kind == calleeMarked && types.ContainsHost(typ):
			a.c.report(arg.Info().Span, describe(arg),
				"let stacksafe code cannot pass "+describe(arg)+" to the let stacksafe function "+describe(call.Function)+": it is a Host value (a function a foreign call returned), and the depth argument would reach it as data"+escapeHatch, nil, nil)
		case kind == calleeHost && isFunctionType(typ):
			a.c.report(arg.Info().Span, describe(arg),
				"let stacksafe code cannot pass "+describe(arg)+", a function value, to "+describe(call.Function)+", which runs host code: the host would call it back and the depth count would restart"+escapeHatch, nil, nil)
		case kind == calleeHost && (types.ContainsFunction(typ) || a.c.holdsDeclaredFunction(typ)) && a.reaches(arg, scope, map[Expr]bool{}):
			a.c.report(arg.Info().Span, describe(arg),
				"let stacksafe code cannot pass "+describe(arg)+", which holds a function value that reaches a let stacksafe function, to "+describe(call.Function)+", which runs host code: the host would call it back and the depth count would restart"+escapeHatch, nil, nil)
		case kind == calleeUnmarked && types.ContainsFunction(typ) && a.reaches(arg, scope, map[Expr]bool{}):
			a.c.report(arg.Info().Span, describe(arg),
				"let stacksafe code cannot pass "+describe(arg)+", which reaches a let stacksafe function, to "+describe(call.Function)+", which is not let stacksafe: the callee cannot pass the depth on, so the count restarts on every level"+escapeHatch, nil, nil)
		}
	}
}

// callee classifies what a call runs. A call through a parameter, a field or a
// dictionary has no callee the checker can name, so no rule reads its arguments.
func (a *stacksafeCalls) callee(fn Expr, scope *Scope) calleeKind {
	switch fn := fn.(type) {
	case *Name:
		if scope.Shadowed(fn.Text) || fn.Intrinsic != NoIntrinsic || fn.Representation != types.NotData {
			return calleeUnresolved
		}
		switch {
		case a.c.foreignMembers[fn.Text].Name != "" && a.c.foreignMembers[fn.Text].Kind != syntax.ForeignType:
			return calleeHost
		case a.marked[fn.Text] || a.c.isImportedMarked(fn.Text):
			return calleeMarked
		}
		if _, ok := a.c.valueType(fn.Text); ok {
			return calleeUnmarked
		}
	case *Select:
		if fn.ServiceLabel != "" {
			return calleeHost
		}
		if base, ok := fn.Value.(*Name); ok && fn.Protocol == "" && !scope.Shadowed(base.Text) && base.Declaration.Module == coreModule {
			if deepNative(base.Declaration, fn.Field) {
				return calleeMarked
			}
			return calleeHost
		}
	}
	return calleeUnresolved
}

// deepNative names the native helpers that have a deep twin taking the depth
// (design.md#stacksafe-calls).
func deepNative(namespace DeclarationID, field string) bool {
	return (namespace == CoreArrayDeclarationID || namespace == CoreSeqDeclarationID) && slices.Contains([]string{"fold", "map", "flatMap", "filter", "find", "any", "all"}, field)
}

// reaches reports whether the function value x can run a marked function: it names
// one, contains a lambda that does, or is a local bound to a value that does.
func (a *stacksafeCalls) reaches(x Expr, scope *Scope, seen map[Expr]bool) bool {
	found := false
	scopeWalk(x, scope, nil, func(node Expr, inner *Scope) bool {
		name, ok := node.(*Name)
		if !ok || found {
			return !found
		}
		if inner.Shadowed(name.Text) {
			for _, bound := range a.locals[name.Text] {
				if !seen[bound] {
					seen[bound] = true
					found = found || a.reaches(bound, scope, seen)
				}
			}
			return !found
		}
		found = a.marked[name.Text] || a.reachesMarked[name.Text] || a.c.isImportedMarked(name.Text)
		return !found
	})
	return found
}

// collectLocals gathers the value bound to every let and do name in body.
func collectLocals(body Expr) map[string][]Expr {
	locals := map[string][]Expr{}
	walkExpr(body, nil, func(node, _ Expr) {
		switch n := node.(type) {
		case *Let:
			for _, b := range n.Bindings {
				locals[b.Name] = append(locals[b.Name], b.Value)
			}
		case *Do:
			for _, s := range n.Steps {
				if s.Name != "" {
					locals[s.Name] = append(locals[s.Name], s.Value)
				}
			}
		}
	})
	return locals
}

// describe names an offending expression the way the author wrote it.
func describe(x Expr) string {
	switch n := x.(type) {
	case *Name:
		return "`" + n.Text + "`"
	case *Select:
		if base, ok := n.Value.(*Name); ok {
			return "`" + base.Text + "." + n.Field + "`"
		}
		return "`." + n.Field + "`"
	case *Lambda:
		return "a lambda"
	case *Call:
		return "the result of a call to " + describe(n.Function)
	}
	return "this value"
}

func isFunctionType(t types.Type) bool {
	_, ok := t.(types.Func)
	return ok
}

// hostCallbackPaths finds the path members that marked code hands to a host callee.
// The path rule would tell the author to mark such a function, and the callback rule
// would then reject the call that passes it, so the advice is to move the call out of
// marked code. The result maps each such name to the host callee that receives it.
func (c *Checker) hostCallbackPaths(program *Program, marked, candidates map[string]bool) map[string]string {
	audit := &stacksafeCalls{c: c, marked: marked}
	found := map[string]string{}
	for _, binding := range program.Bindings {
		if !marked[binding.Name] {
			continue
		}
		scopeWalk(binding.Value, NewScope(nil), nil, func(node Expr, scope *Scope) bool {
			call, ok := node.(*Call)
			if !ok || audit.callee(call.Function, scope) != calleeHost {
				return true
			}
			for _, arg := range call.Arguments {
				scopeWalk(arg, scope, nil, func(inner Expr, innerScope *Scope) bool {
					if name, ok := inner.(*Name); ok && !innerScope.Shadowed(name.Text) && candidates[name.Text] {
						found[name.Text] = describe(call.Function)
					}
					return true
				})
			}
			return true
		})
	}
	return found
}
