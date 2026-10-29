package emit

import (
	"strconv"
	"strings"

	"quill/internal/checker"
	"quill/internal/types"
)

// assumedGuards covers a checked build's test of the result facts a module states by
// `assume name : Type` (design.md#assume). The guard reads the declared type and not the body,
// so it tests every pure result refinement the type states, whether or not the body proved it.
// A fact that names a bodiless fact is left untested: no body decides it at run time, and the
// obligation list is the whole audit.

// assumedNames returns the bindings and foreign members the module declares with `assume`.
func assumedNames(program *checker.Program) map[string]bool {
	assumed := map[string]bool{}
	for _, obligation := range program.Obligations {
		if obligation.Declaration {
			assumed[obligation.Binding] = true
		}
	}
	return assumed
}

// assumedGuard returns a one-argument JavaScript function that returns its argument after testing
// the pure result facts of t, and false when there is nothing to test.
func (e *emitter) assumedGuard(who string, t types.Type, names map[string]string) (string, bool) {
	if !e.checked || !e.assumed[who] {
		return "", false
	}
	return e.resultGuard(who, t, names)
}

// resultGuard builds the guard for one type. names maps the parameter names of the enclosing
// function types to the JavaScript that holds their arguments.
func (e *emitter) resultGuard(who string, t types.Type, names map[string]string) (string, bool) {
	value := e.temp("v")
	switch t := t.(type) {
	case types.Inline:
		return e.inlineGuard(who, t, value, names)
	case types.Func:
		return e.functionGuard(who, t, value, names)
	case types.RecordType:
		return e.recordGuard(who, t, value, names)
	case types.Apply:
		if element, isArray := types.ArrayElement(t); isArray {
			guard, ok := e.resultGuard(who, element, names)
			if !ok {
				return "", false
			}
			return "(" + value + ") => " + value + ".map(" + guard + ")", true
		}
		if _, _, success, isEffect := types.EffectParts(t); isEffect {
			guard, ok := e.resultGuard(who, success, names)
			if !ok {
				return "", false
			}
			return "(" + value + ") => " + e.use("Map") + "(" + value + ", " + guard + ")", true
		}
	}
	if e.hasTestableFact(t) {
		refuse("checked build: %s states a result fact inside %s, a shape the guard does not test yet", who, types.Print(t))
	}
	return "", false
}

func (e *emitter) inlineGuard(who string, inline types.Inline, value string, names map[string]string) (string, bool) {
	predicate := inline.Predicate
	isBool := false
	if implies, ok := predicate.(types.PredImplies); ok {
		predicate, isBool = implies.Right, true
	}
	tested := e.testableConjuncts(predicate)
	if len(tested) == 0 {
		return "", false
	}
	e.refuseFactCall(who, conjoin(tested))
	scope := make(map[string]string, len(names)+1)
	for name, javascript := range names {
		scope[name] = javascript
	}
	scope[inline.Binder] = value
	text, prec := e.predicateJS(conjoin(tested), scope, who)
	condition := "!" + e.parenthesizeOperand(text, prec, precUnary, false)
	if isBool {
		// A bool result states its fact only when true.
		condition = value + " && " + condition
	}
	clause := types.PredicateString(conjoin(tested), nil)
	check := violation(condition, strconv.Quote(who+" was assumed to return a value with "+clause+"; result "), "String("+value+")")
	return "(" + value + ") => { " + check + " return " + value + "; }", true
}

func (e *emitter) functionGuard(who string, function types.Func, value string, names map[string]string) (string, bool) {
	scope := make(map[string]string, len(names))
	for name, javascript := range names {
		scope[name] = javascript
	}
	parameters := make([]string, len(function.Parameters()))
	for i := range parameters {
		parameters[i] = e.temp("a")
	}
	for i, name := range function.ParameterNames() {
		if name != "" && i < len(parameters) {
			scope[name] = parameters[i]
		}
	}
	guard, ok := e.resultGuard(who, function.Result(), scope)
	if !ok {
		return "", false
	}
	arguments := strings.Join(parameters, ", ")
	return "(" + value + ") => (" + arguments + ") => (" + guard + ")(" + value + "(" + arguments + "))", true
}

func (e *emitter) recordGuard(who string, record types.RecordType, value string, names map[string]string) (string, bool) {
	var fields []string
	for row := record.Row(); ; {
		member, isMember := row.(types.RowExtend)
		if !isMember {
			break
		}
		if guard, ok := e.resultGuard(who, member.Value(), names); ok {
			fields = append(fields, member.Label+": ("+guard+")("+value+"."+member.Label+")")
		}
		row = member.Tail()
	}
	if len(fields) == 0 {
		return "", false
	}
	return "(" + value + ") => ({ ..." + value + ", " + strings.Join(fields, ", ") + " })", true
}

// hasTestableFact reports whether t holds an inline refinement a checked build could test.
func (e *emitter) hasTestableFact(t types.Type) bool {
	found := false
	types.MapInlines(t, func(inline types.Inline, _ []string) types.Inline {
		predicate := inline.Predicate
		if implies, ok := predicate.(types.PredImplies); ok {
			predicate = implies.Right
		}
		if len(e.testableConjuncts(predicate)) > 0 {
			found = true
		}
		return inline
	})
	return found
}

// refuseFactCall stops a checked build at a call a result guard cannot render. A fact with a
// body appears in a declared type as a call to the fact, and the checker hands emit no
// expanded, typed predicate for it, as it does for a `requires` clause.
func (e *emitter) refuseFactCall(who string, pred types.PredicateExpr) {
	switch p := pred.(type) {
	case types.PredCall:
		if name, ok := p.Function.(types.PredName); ok {
			if _, pure := e.pureSignature(name.Name, nil); !pure {
				refuse("checked build: %s states %s about its result, a call to the fact %s, whose body the checker does not hand over expanded and typed, so the guard cannot test it", who, types.PredicateString(pred, nil), name.Name)
			}
		}
		for _, argument := range p.Arguments {
			e.refuseFactCall(who, argument)
		}
	case types.PredBinary:
		e.refuseFactCall(who, p.Left)
		e.refuseFactCall(who, p.Right)
	case types.PredUnary:
		e.refuseFactCall(who, p.Operand)
	}
}

// refuseUntestedExpressions stops a checked build at an `assume(value, P)` expression. The
// checker returns the value and drops the call, so emit cannot wrap it, and a fact a run could
// test would pass unchecked. A fact that names a bodiless fact has nothing to test and passes.
func (e *emitter) refuseUntestedExpressions(program *checker.Program) {
	if !e.checked {
		return
	}
	for _, obligation := range program.Obligations {
		if obligation.Declaration || obligation.Predicate == nil || len(e.testableConjuncts(obligation.Predicate)) == 0 {
			continue
		}
		refuseAt(obligation.Module, obligation.Span, "checked build: assume(value, %s) states a fact a run could test, but the expression form is not tested yet", obligation.Fact)
	}
}
