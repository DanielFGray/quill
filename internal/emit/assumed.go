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
func (e *emitter) assumedGuard(who string, t types.Type, names guardScope) (guard string, guarded bool) {
	e.attempt(func() {
		guard, guarded = e.resultGuard(guardSubject{name: who, facts: e.checked && e.assumed[who]}, t, names)
	})
	return guard, guarded
}

// foreignResultGuard is assumedGuard for a foreign member's result. A -check-int build also tests
// each int the declared type reaches, because only foreign code can return an int that is not a
// safe integer or is -0: every Quill operation keeps the int contract.
func (e *emitter) foreignResultGuard(who string, t types.Type, names guardScope) (guard string, guarded bool) {
	e.attempt(func() {
		guard, guarded = e.resultGuard(guardSubject{name: who, facts: e.checked && e.assumed[who], ints: e.checkInt}, t, names)
	})
	return guard, guarded
}

// guardSubject says what a result guard tests for one binding or foreign member: the pure result
// facts its `assume` declares (facts), and the int contract of every int it returns (ints,
// design.md#guarantee condition 1). Both ride one walk of the declared type, so one wrapper does
// both tests.
type guardSubject struct {
	name        string
	facts, ints bool
}

// resultGuard builds the guard for one type. names maps the parameter names of the enclosing
// function types to the JavaScript that holds their arguments.
func (e *emitter) resultGuard(who guardSubject, t types.Type, names guardScope) (string, bool) {
	if !who.facts && !who.ints {
		return "", false
	}
	value := e.temp("v")
	if who.ints && types.Equal(t, types.Int) {
		return "(" + value + ") => { " + intViolation(who.name, value) + " return " + value + "; }", true
	}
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
	if who.facts && e.hasTestableFact(t) {
		refuse("checked build: %s states a result fact inside %s, a shape the guard does not test yet", who.name, types.Print(t))
	}
	return "", false
}

func (e *emitter) inlineGuard(who guardSubject, inline types.Inline, value string, names guardScope) (string, bool) {
	var checks []string
	if who.ints && types.Equal(inline.Base, types.Int) {
		checks = append(checks, intViolation(who.name, value))
	}
	if who.facts {
		if check, ok := e.factViolation(who.name, inline, value, names); ok {
			checks = append(checks, check)
		}
	}
	if len(checks) == 0 {
		return "", false
	}
	return "(" + value + ") => { " + strings.Join(checks, " ") + " return " + value + "; }", true
}

// intViolation is the statement that throws when value, a foreign member's int result, is not a
// safe integer or is -0. The error has the shape $checkInt throws.
func intViolation(who, value string) string {
	return "if (!Number.isSafeInteger(" + value + ") || Object.is(" + value + ", -0)) throw new Error(" +
		strconv.Quote("int result of "+who+" out of range: ") + " + (Object.is(" + value + ", -0) ? \"-0\" : String(" + value + ")));"
}

// guardScope holds the parameters of the enclosing function types: the JavaScript that holds
// each argument, and its declared type, which keys the checker's typed test of a predicate
// that names it (checker.SiteOf).
type guardScope map[string]guardName

type guardName struct {
	js   string
	kind types.Type
}

// kinds is the types of the names in scope.
func (s guardScope) kinds() map[string]types.Type {
	kinds := make(map[string]types.Type, len(s))
	for name, entry := range s {
		kinds[name] = entry.kind
	}
	return kinds
}

// factViolation is the statement that throws when value breaks the pure result facts of
// inline: the checker's typed test of its predicate, lowered as any expression is.
func (e *emitter) factViolation(who string, inline types.Inline, value string, scope guardScope) (string, bool) {
	clause, found := e.inlineTests[checker.SiteOf(inline, scope.kinds())]
	if !found {
		return "", false // nothing in the predicate is testable
	}
	names, emitted := clause.Params, make([]string, len(clause.Params))
	for i, name := range names {
		if name == inline.Binder {
			emitted[i] = value
		} else if entry, inScope := scope[name]; inScope {
			emitted[i] = entry.js
		} else {
			refuse("checked build: %s states a result fact that names %s, which is not a parameter of the member", who, name)
		}
	}
	text, prec := e.lowerTest(clause.Test, names, emitted, who)
	condition := "!" + e.parenthesizeOperand(text, prec, precUnary, false)
	if _, isBool := inline.Predicate.(types.PredImplies); isBool {
		// A bool result states its fact only when true.
		condition = value + " && " + condition
	}
	message := strconv.Quote(who + " was assumed to return a value with " + types.PredicateString(clause.Predicate, nil) + "; result ")
	return violation(condition, message, "String("+value+")"), true
}

func (e *emitter) functionGuard(who guardSubject, function types.Func, value string, names guardScope) (string, bool) {
	scope := make(guardScope, len(names))
	for name, entry := range names {
		scope[name] = entry
	}
	parameters := make([]string, len(function.Parameters()))
	for i := range parameters {
		parameters[i] = e.temp("a")
	}
	for i, name := range function.ParameterNames() {
		if name != "" && i < len(parameters) {
			scope[name] = guardName{js: parameters[i], kind: function.Parameters()[i]}
		}
	}
	guard, ok := e.resultGuard(who, function.Result(), scope)
	if !ok {
		return "", false
	}
	arguments := strings.Join(parameters, ", ")
	return "(" + value + ") => (" + arguments + ") => (" + guard + ")(" + value + "(" + arguments + "))", true
}

func (e *emitter) recordGuard(who guardSubject, record types.RecordType, value string, names guardScope) (string, bool) {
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

// refuseUntestedExpressions refuses a checked build at an `assume(value, P)` expression. The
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
		e.attempt(func() {
			refuseAt(obligation.Module, obligation.Span, "checked build: assume(value, %s) states a fact a run could test, but the expression form is not tested yet", obligation.Fact)
		})
	}
}
