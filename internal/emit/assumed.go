package emit

import (
	"maps"
	"slices"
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
// the pure result facts of the binding's type, and false when there is nothing to test. A lemma's
// result fact is its claim P, tested where the lemma returns (design.md#lemmas item 6).
func (e *emitter) assumedGuard(bind checker.Binding) (guard string, guarded bool) {
	e.attempt(func() {
		subject := guardSubject{name: bind.Name, facts: e.checked && (e.assumed[bind.Name] || bind.Lemma), lemma: bind.Lemma, lead: len(bind.Dictionaries)}
		guard, guarded = e.boundaryGuard(subject, bind.Type, nil)
		if guarded && bind.Lemma && len(bind.Dictionaries) > 0 {
			refuse("checked build: lemma %s takes protocol dictionaries, and its claim is tested outside the body, where they are not in scope", bind.Name)
		}
	})
	return guard, guarded
}

// foreignResultGuard is assumedGuard for a foreign member's result. A -check-int build also tests
// each int the declared type reaches, because only foreign code can return an int that is not a
// safe integer or is -0: every Quill operation keeps the int contract.
func (e *emitter) foreignResultGuard(who string, t types.Type, names guardScope) (guard string, guarded bool) {
	e.attempt(func() {
		guard, guarded = e.boundaryGuard(e.hostSubject(who, e.checked && e.assumed[who]), t, names)
	})
	return guard, guarded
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
func (e *emitter) factViolation(subject guardSubject, inline types.Where, inlineBase types.Type, value string, scope guardScope) (string, bool) {
	who := subject.name
	clause, found := e.inlineTests[checker.SiteOf(inline, inlineBase, scope.kinds())]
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
	if subject.lemma {
		// The claim is about the arguments alone: the result is the unit proof.
		message := strconv.Quote(who + " claims " + types.PredicateString(clause.Predicate, nil) + "; arguments ")
		return violation(condition, message, lemmaArguments(scope)), true
	}
	message := strconv.Quote(who + " was assumed to return a value with " + types.PredicateString(clause.Predicate, nil) + "; result ")
	return violation(condition, message, "String("+value+")"), true
}

// namedViolation is the test of a named refined type in the result of an `assume`d binding:
// the module that declares the type may state it of a result (design.md#assume), and a checked
// build runs the type's own predicate on the value. A type of another module is not stated by
// this one, so nothing tests it here.
func (e *emitter) namedViolation(who guardSubject, named types.Named, value string) (string, bool) {
	if !who.facts || who.lemma {
		return "", false
	}
	ref, declared := e.refinements[named.Name]
	if !declared || ref.Module != e.modulePath {
		return "", false
	}
	message := strconv.Quote(who.name + " was assumed to return a " + named.Name + "; result ")
	return violation("!"+named.Name+".holds("+value+")", message, "String("+value+")"), true
}

// lemmaArguments is the JavaScript that renders the arguments a lemma was called with, as
// JSON keyed by parameter name.
func lemmaArguments(scope guardScope) string {
	names := slices.Sorted(maps.Keys(scope))
	fields := make([]string, len(names))
	for i, name := range names {
		fields[i] = name + ": " + scope[name].js
	}
	return "JSON.stringify({ " + strings.Join(fields, ", ") + " })"
}

// hasTestableFact reports whether t holds an inline refinement a checked build could test.
func (e *emitter) hasTestableFact(t types.Type) bool {
	found := false
	types.MapInlines(t, func(inline types.Where, inlineBase types.Type, _ []string) types.Where {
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
