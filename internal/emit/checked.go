package emit

import (
	"strconv"
	"strings"

	"quill/internal/checker"
	"quill/internal/types"
)

// demandChecks returns the statements a checked build runs before a top-level
// function's body (design.md#checked-run). It has one statement per refined
// parameter and one per `requires` clause, and it is empty outside a checked
// build or for a function with no demand. A demand the emitter cannot render is
// recorded as a refusal (attempt) and left out, so no demand is dropped without a
// word: the build fails with the refusals (Module.Refused).
func (e *emitter) demandChecks(bind checker.Binding, params []string) ([]string, *entryEffect) {
	if !e.checked {
		return nil, nil
	}
	function, ok := bind.Type.(types.Func)
	if !ok {
		return nil, nil
	}
	argumentsJSON := "JSON.stringify({ " + strings.Join(params, ", ") + " })"
	var checks []string
	for i, domain := range function.Parameters() {
		refined, _, isRefined := types.NamedOuter(domain)
		if !isRefined || i >= len(params) {
			continue
		}
		e.attempt(func() {
			ref, namespace, known := e.refinedNamespace(refined)
			if !known {
				refuse("checked build: %s takes %s, a refined type this module neither declares nor imports, so its predicate is not emitted", bind.Name, refined.Name)
			}
			checks = append(checks, violation(
				namespace+".check("+params[i]+")._tag === \"None\"",
				strconv.Quote(bind.Name+" expects "+refined.Name+" ("+ref.Text+"); arguments "), argumentsJSON))
		})
	}
	var effect *entryEffect
	e.attempt(func() {
		if check, deferred, ok := e.requiresCheck(bind, function, params, argumentsJSON); ok {
			if deferred != nil {
				effect = deferred
			} else {
				checks = append(checks, check)
			}
		}
	})
	return checks, effect
}

// requiresCheck is the statement that tests bind's `requires` clause: the checker's typed
// clause, lowered as any expression is, with the function's own dictionaries. A clause
// that reads an Effect (a service method) has no value at entry, so it comes back as an
// entryEffect that the function's own Effect tests as its first step. It reports false
// when no conjunct can be tested.
func (e *emitter) requiresCheck(bind checker.Binding, function types.Func, params []string, argumentsJSON string) (string, *entryEffect, bool) {
	clause := bind.Clause
	if clause == nil {
		return "", nil, false
	}
	if len(clause.Params) != len(params) {
		refuse("checked build: %s has %d parameters but its requires names %d; the clause cannot be checked", bind.Name, len(params), len(clause.Params))
	}
	if clause.Test == nil {
		refuse("checked build: %s requires %s, which the checker could not type, so the clause cannot be checked", bind.Name, types.PredicateString(clause.Predicate, nil))
	}
	if clause.Unsequenced != "" {
		refuse("checked build: %s requires reads an Effect inside a form (%s) whose operands the check cannot sequence", bind.Name, clause.Unsequenced)
	}
	message := strconv.Quote(bind.Name + " requires " + types.PredicateString(clause.Predicate, nil) + "; arguments ")
	if isEffectType(clause.Test.Info().Type) {
		if !isEffectType(function.Result()) {
			refuse("checked build: %s requires reads %s, an Effect, but %s returns a value: it has no Effect to test the clause in", bind.Name, effectfulCallee(clause.Test), bind.Name)
		}
		var test string
		e.withClauseParams(clause.Params, params, func() {
			test = e.eff(clause.Test)
		})
		return "", &entryEffect{test: test, violation: func(holds string) string {
			return violation("!"+holds, message, argumentsJSON)
		}}, true
	}
	var condition string
	e.withClauseParams(clause.Params, params, func() {
		text, prec := e.jsLowered(clause.Test, nil)
		condition = "!" + e.parenthesizeOperand(text, prec, precUnary, false)
	})
	return violation(condition, message, argumentsJSON), nil, true
}

// effectfulCallee names the first service method a clause reads.
func effectfulCallee(test checker.Expr) string {
	name := "an Effect"
	checker.WalkExpr(test, func(node checker.Expr) {
		if selected, ok := node.(*checker.Select); ok && selected.ServiceLabel != "" && name == "an Effect" {
			name = exprText(selected)
		}
	})
	return name
}

// exprText names a callee for a refusal.
func exprText(x checker.Expr) string {
	switch n := x.(type) {
	case *checker.Name:
		return n.Text
	case *checker.Select:
		if n.Value != nil {
			return exprText(n.Value) + "." + n.Field
		}
		if n.ServiceLabel != "" {
			return n.ServiceLabel + "." + n.Field
		}
		return n.Field
	}
	return "an expression"
}

// withClauseParams makes the clause's parameter names read as the emitted parameters
// while action renders the clause, then restores the names it replaced.
func (e *emitter) withClauseParams(names, emitted []string, action func()) {
	type prior struct {
		local bool
		name  string
	}
	saved := make(map[string]prior, len(names))
	for i, name := range names {
		if _, exists := saved[name]; !exists {
			saved[name] = prior{local: e.locals[name], name: e.localNames[name]}
		}
		e.locals[name] = true
		e.localNames[name] = emitted[i]
	}
	defer func() {
		for name, previous := range saved {
			if previous.local {
				e.locals[name] = true
			} else {
				delete(e.locals, name)
			}
			if previous.name == "" {
				delete(e.localNames, name)
			} else {
				e.localNames[name] = previous.name
			}
		}
	}()
	action()
}

// factMember renders one fact of an implementation as a dictionary member: a function
// from the fact's arguments to the bool its body decides. label names the implementation
// in a refusal.
func (e *emitter) factMember(label string, fact checker.CheckedFact) string {
	parameters := make([]string, len(fact.Params))
	for i := range fact.Params {
		parameters[i] = e.fresh("fact")
	}
	body, _ := e.lowerTest(fact.Test, fact.Params, parameters, label+"."+fact.Name)
	return checker.FactMember(fact.Name) + ": (" + strings.Join(parameters, ", ") + ") => (" + body + ")"
}

// lowerTest lowers a typed bool test with each of names reading as the JavaScript at the
// same position of emitted, as any expression is lowered, and reports the precedence of
// the result. who names the test in a refusal. A test the checker could not type, or one
// that reads an Effect, cannot be run here and refuses the build.
func (e *emitter) lowerTest(test checker.Expr, names, emitted []string, who string) (string, int) {
	if test == nil {
		refuse("checked build: %s states a predicate the checker could not type, so it cannot be checked", who)
	}
	if isEffectType(test.Info().Type) {
		refuse("checked build: %s states a predicate that reads an Effect, which a result or fact test cannot run", who)
	}
	var text string
	var prec int
	e.withClauseParams(names, emitted, func() {
		text, prec = e.jsLowered(test, nil)
	})
	return text, prec
}

// withPrimitiveFacts adds the facts of a core operator implementation to its inline
// dictionary in a checked build.
func (e *emitter) withPrimitiveFacts(dictionary string, key checker.ImplementationKey) string {
	facts := e.primitiveFacts[key]
	if !e.checked || len(facts) == 0 {
		return dictionary
	}
	members := make([]string, len(facts))
	for i, fact := range facts {
		members[i] = e.factMember(key.String(), fact)
	}
	return strings.TrimSuffix(dictionary, " })") + ", " + strings.Join(members, ", ") + " })"
}

// violation is the JavaScript statement that throws when condition holds. The
// thrown value is an Error named RefinementViolation: the runtime reads a thrown
// Error's name and message into the JsError it reports, so the name is what a
// caller matches on (design.md#checked-run).
func violation(condition, message, arguments string) string {
	return "if (" + condition + ") throw Object.assign(new Error(" + message + " + " + arguments + "), { name: \"RefinementViolation\" });"
}

// testableConjuncts is the top-level conjuncts of a clause that a checked build can
// test (checker.TestableConjuncts).
func (e *emitter) testableConjuncts(clause types.PredicateExpr) []types.PredicateExpr {
	return checker.TestableConjuncts(e.bodilessFacts, clause)
}

// entryEffect is a `requires` clause that reads a service or calls another function whose
// result is an Effect. Such a clause has no bool at function entry: its test is the first
// step of the function's own Effect (design.md#checked-run item 1).
type entryEffect struct {
	// test is the Effect text whose success value is the clause's truth.
	test string
	// violation is the statement that throws when `holds` is false.
	violation func(holds string) string
}

// guardedBody writes an Effect-typed body behind an effectful clause: the Effect of the
// function first runs the clause, throws the violation when it is false, and only then
// runs the body. The body is the one blockBody would write without the clause. The
// refined-parameter checks stay before the Effect, as they do for any function.
func (e *emitter) guardedBody(body checker.Expr, checks []string, effect *entryEffect) bool {
	if !isEffectType(body.Info().Type) {
		refuse("checked build: a requires that reads an Effect needs an Effect-typed body to test it in")
	}
	outer := e.w
	e.w = newWriter(nil)
	wroteBlock := e.blockBody(body)
	inner := e.w.text.String()
	e.w = outer

	holds := e.fresh("holds")
	var steps strings.Builder
	steps.WriteString(indent(effect.violation(holds), "    "))
	if wroteBlock {
		steps.WriteString(strings.TrimSuffix(strings.TrimPrefix(inner, "{\n"), "}"))
	} else {
		steps.WriteString("    return " + inner + ";\n")
	}
	e.str("{\n")
	for _, check := range checks {
		e.str(indent(check, "  "))
	}
	e.str("  return " + e.use("FlatMap") + "(" + effect.test + ", (" + holds + ") => {\n")
	e.str(steps.String())
	e.str("  });\n}")
	return true
}
