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
func (e *emitter) demandChecks(bind checker.Binding, params []string) []string {
	if !e.checked {
		return nil
	}
	function, ok := bind.Type.(types.Func)
	if !ok {
		return nil
	}
	argumentsJSON := "JSON.stringify({ " + strings.Join(params, ", ") + " })"
	var checks []string
	for i, domain := range function.Parameters() {
		refined, isRefined := domain.(types.Refined)
		if !isRefined || i >= len(params) {
			continue
		}
		e.attempt(func() {
			ref, known := e.refinedNamespace(refined.Name)
			if !known {
				refuse("checked build: %s takes %s, a refined type this module neither declares nor imports, so its predicate is not emitted", bind.Name, refined.Name)
			}
			checks = append(checks, violation(
				refined.Name+".check("+params[i]+")._tag === \"None\"",
				strconv.Quote(bind.Name+" expects "+refined.Name+" ("+ref.Text+"); arguments "), argumentsJSON))
		})
	}
	e.attempt(func() {
		if check, ok := e.requiresCheck(bind, params, argumentsJSON); ok {
			checks = append(checks, check)
		}
	})
	return checks
}

// requiresCheck is the statement that tests bind's `requires` clause: the checker's typed
// clause, lowered as any expression is, with the function's own dictionaries. It reports
// false when no conjunct can be tested.
func (e *emitter) requiresCheck(bind checker.Binding, params []string, argumentsJSON string) (string, bool) {
	clause := bind.Clause
	if clause == nil {
		return "", false
	}
	if len(clause.Params) != len(params) {
		refuse("checked build: %s has %d parameters but its requires names %d; the clause cannot be checked", bind.Name, len(params), len(clause.Params))
	}
	if clause.Test == nil {
		refuse("checked build: %s requires %s, which the checker could not type, so the clause cannot be checked", bind.Name, types.PredicateString(clause.Predicate, nil))
	}
	refuseEffectfulCalls(bind.Name, clause.Test)
	var condition string
	e.withClauseParams(clause.Params, params, func() {
		text, prec := e.jsLowered(clause.Test, nil)
		condition = "!" + e.parenthesizeOperand(text, prec, precUnary, false)
	})
	message := strconv.Quote(bind.Name + " requires " + types.PredicateString(clause.Predicate, nil) + "; arguments ")
	return violation(condition, message, argumentsJSON), true
}

// refuseEffectfulCalls stops a checked build at a clause that calls a function whose
// result is an Effect. An Effect is a description to run, so it has no bool to test at
// entry, and testing the description itself would always pass. A service method is one.
func refuseEffectfulCalls(function string, test checker.Expr) {
	checker.WalkExpr(test, func(node checker.Expr) {
		call, isCall := node.(*checker.Call)
		if !isCall {
			return
		}
		var result types.Type = call.Function.Info().Type
		for {
			arrow, isArrow := result.(types.Func)
			if !isArrow {
				break
			}
			result = arrow.Result()
		}
		if isEffectType(result) {
			refuse("checked build: %s requires calls %s, an effectful check: an Effect has no value to test at run time", function, exprText(call.Function))
		}
	})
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

// predicateJS renders a predicate as a JavaScript expression and reports the
// precedence of its outermost form, so the caller parenthesises it only where
// JavaScript would regroup it. names maps each binder or parameter name to its
// JavaScript form. A checked `requires` clause and a derived Decode of an inline
// refinement both call it. The predicate is the checker's form, so the emitter
// sees no source text; every form it cannot render is a refusal that names the
// function.
func (e *emitter) predicateJS(pred types.PredicateExpr, names map[string]string, function string) (string, int) {
	switch p := pred.(type) {
	case types.PredName:
		javascript, ok := names[p.Name]
		if !ok {
			refuse("checked build: %s requires names %s, which is not a parameter", function, p.Name)
		}
		return javascript, precPostfix
	case types.PredInt:
		return p.Text, precPostfix
	case types.PredString:
		return strconv.Quote(p.Text), precPostfix
	case types.PredFloat:
		return p.Text, precPostfix
	case types.PredBool:
		return strconv.FormatBool(p.Value), precPostfix
	case types.PredArray:
		elements := make([]string, len(p.Elements))
		for i, element := range p.Elements {
			elements[i], _ = e.predicateJS(element, names, function)
		}
		return "[" + strings.Join(elements, ", ") + "]", precPostfix
	case types.PredRecord:
		fields := make([]string, len(p.Fields))
		for i, field := range p.Fields {
			value, _ := e.predicateJS(field.Value, names, function)
			fields[i] = field.Name + ": " + value
		}
		if p.Constructor == "" {
			return "{ " + strings.Join(fields, ", ") + " }", precPostfix
		}
		if p.Representation == types.NotData || p.Representation == types.StringLiteral && len(fields) > 0 {
			refuse("checked build: %s requires contains constructor %s, whose resolved representation cannot render its fields", function, p.Constructor)
		}
		return constructLiteral(p.Constructor, p.Representation, fields), precPostfix
	case types.PredUnary:
		switch p.Op {
		case "not":
			operand, prec := e.predicateJS(p.Operand, names, function)
			return "!" + e.parenthesizeOperand(operand, prec, precUnary, false), precUnary
		case "-":
			// The parentheses are the emitter's own: a prefix minus followed by a minus
			// reads as a decrement.
			operand, prec := e.predicateJS(p.Operand, names, function)
			if nonzeroNumeral(p.Operand) {
				return "(-" + operand + ")", precPostfix // a nonzero numeral cannot make -0
			}
			if arithmeticIsInt(p.Type, "unary -", p.Operand, nil, function) {
				return "(0 - " + e.parenthesizeOperand(operand, prec, precAdd, true) + ")", precPostfix
			}
			return "(-" + e.parenthesizeOperand(operand, prec, precUnary, true) + ")", precPostfix
		}
		refuse("checked build: %s requires uses the unary operator %q, which is not emitted", function, p.Op)
	case types.PredBinary:
		if p.Op == "==" || p.Op == "!=" {
			return e.equalityJS(p, names, function)
		}
		if p.Op == "/" || p.Op == "%" {
			return e.divisionJS(p, names, function)
		}
		operator, ok := checkedOperators[p.Op]
		if !ok {
			refuse("checked build: %s requires uses the operator %q, which is not emitted", function, p.Op)
		}
		left, leftPrec := e.predicateJS(p.Left, names, function)
		right, rightPrec := e.predicateJS(p.Right, names, function)
		text := e.parenthesizeOperand(left, leftPrec, operator.prec, false) + " " + operator.js + " " + e.parenthesizeOperand(right, rightPrec, operator.prec, true)
		if p.Op == "*" && arithmeticIsInt(p.Operand, "*", p.Left, p.Right, function) {
			// 0 * -n is -0 in JavaScript; the added zero makes it +0, as in binary.
			return "(" + text + " + 0)", precPostfix
		}
		return text, operator.prec
	case types.PredSelect:
		// The checker already validated that a binder field names a field of the
		// base record, so the emitter never refuses an unknown field here.
		value, prec := e.predicateJS(p.Value, names, function)
		return e.parenthesizeOperand(value, prec, precPostfix, false) + "." + p.Field, precPostfix
	case types.PredCall:
		if length, isLength := p.Function.(types.PredSelect); isLength && length.Field == "length" && len(p.Arguments) == 1 {
			if module, isName := length.Value.(types.PredName); isName && module.Name == "Array" {
				array, prec := e.predicateJS(p.Arguments[0], names, function)
				return e.parenthesizeOperand(array, prec, precPostfix, false) + ".length", precPostfix
			}
		}
		if at, isAt := p.Function.(types.PredSelect); isAt && at.Field == "at" && len(p.Arguments) == 2 {
			if module, isName := at.Value.(types.PredName); isName && module.Name == "Array" {
				// The checker accepts a read only when the conjuncts before it entail
				// its bounds (design.md#predicate-demands). JavaScript `&&` and `||` skip
				// their right side in that same left-to-right order, so this read
				// never sees an index out of range.
				array, prec := e.predicateJS(p.Arguments[0], names, function)
				index, _ := e.predicateJS(p.Arguments[1], names, function)
				return e.parenthesizeOperand(array, prec, precPostfix, false) + "[" + index + "]", precPostfix
			}
		}
		refuse("checked build: %s states a call to %s, which a predicate outside a requires clause cannot render: it has no typed body from the checker, and only Array.length and Array.at are lowered by name", function, types.PredicateString(p, nil))
	}
	refuse("checked build: %s requires has a form the emitter does not render: %s", function, types.PredicateString(pred, nil))
	return "", precPostfix
}

// divisionJS renders `/` and `%` in a term of a clause, which a fact argument may hold
// (design.md#protocol-facts item 2). At int the operators are the expression emitter's:
// `/` truncates toward zero, and the added zero keeps -0 out of int. At float they are
// JavaScript's. An operand type that is not recorded, or is still open as in generic
// code, has one rendering for `%` only: JavaScript's `%` agrees with Quill's at int and
// float except in the sign of a zero result, which no fact reads. `/` has no such
// common form, so it refuses.
func (e *emitter) divisionJS(p types.PredBinary, names map[string]string, function string) (string, int) {
	left, leftPrec := e.predicateJS(p.Left, names, function)
	right, rightPrec := e.predicateJS(p.Right, names, function)
	known := p.Operand != nil && !types.HasFreeVariable(p.Operand)
	isInt := known && types.Equal(ordOperandBase(p.Operand), types.Int)
	isFloat := known && types.Equal(ordOperandBase(p.Operand), types.Float)
	text := e.parenthesizeOperand(left, leftPrec, precMul, false) + " " + p.Op + " " + e.parenthesizeOperand(right, rightPrec, precMul, true)
	switch {
	case p.Op == "%" && isInt:
		return "(" + text + " + 0)", precPostfix
	case p.Op == "%":
		return text, precMul
	case isInt:
		return "(Math.trunc(" + text + ") + 0)", precPostfix
	case isFloat:
		return text, precMul
	}
	refuse("checked build: %s requires divides %s by %s, whose operand type the checker did not record, so the emitter cannot choose between int and float", function, types.PredicateString(p.Left, nil), types.PredicateString(p.Right, nil))
	return "", precPostfix
}

// arithmeticIsInt reports whether a `*` or unary minus in a clause works on int
// operands, which need a normalised form to never yield -0, or on float, which
// keeps the plain operator. No single form is right for both (`+ 0` turns a float
// -0.0 into 0.0), so an operand type the checker did not record, or left open,
// refuses the build. right is nil for the unary form.
func arithmeticIsInt(operand types.Type, op string, left, right types.PredicateExpr, function string) bool {
	if operand == nil || types.HasFreeVariable(operand) {
		operands := types.PredicateString(left, nil)
		if right != nil {
			operands += " and " + types.PredicateString(right, nil)
		}
		refuse("checked build: %s requires applies %s to %s, whose operand type the checker did not record, so the emitter cannot choose between int and float", function, op, operands)
	}
	return types.Equal(ordOperandBase(operand), types.Int)
}

// nonzeroNumeral reports whether pred is an int or float literal that is not zero:
// its negation is never -0, so it needs no operand type. A float's exponent is
// not part of the test, since 0e5 is zero.
func nonzeroNumeral(pred types.PredicateExpr) bool {
	var text string
	switch literal := pred.(type) {
	case types.PredInt:
		text = literal.Text
	case types.PredFloat:
		text = literal.Text
	default:
		return false
	}
	mantissa, _, _ := strings.Cut(strings.ToLower(text), "e")
	return strings.Trim(mantissa, "0._") != ""
}

// equalityJS renders == and != the way the expression emitter does, from the operand
// type the checker recorded (equality in emit.go). A comparison whose operand type
// is missing or still open refuses the build, since the emitter cannot pick the
// operator. The operands of a scalar === take the same precedence rule as binary.
func (e *emitter) equalityJS(p types.PredBinary, names map[string]string, function string) (string, int) {
	if p.Operand == nil || types.HasFreeVariable(p.Operand) {
		refuse("checked build: %s requires compares %s and %s, whose operand type the checker did not record, so the emitter cannot choose the equality", function, types.PredicateString(p.Left, nil), types.PredicateString(p.Right, nil))
	}
	left, leftPrec := e.predicateJS(p.Left, names, function)
	right, rightPrec := e.predicateJS(p.Right, names, function)
	return e.equality(p.Operand, left, leftPrec, right, rightPrec, p.Op == "!=")
}

// factMember renders one fact of an implementation as a dictionary member: a function
// from the fact's arguments to the bool its body decides. label names the implementation
// in a refusal.
func (e *emitter) factMember(label string, fact checker.CheckedFact) string {
	names := make(map[string]string, len(fact.Params))
	parameters := make([]string, len(fact.Params))
	for i, parameter := range fact.Params {
		parameters[i] = e.fresh("fact")
		names[parameter] = parameters[i]
	}
	body, _ := e.predicateJS(fact.Body, names, label+"."+fact.Name)
	return checker.FactMember(fact.Name) + ": (" + strings.Join(parameters, ", ") + ") => (" + body + ")"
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

// checkedOperator is the JavaScript spelling of a predicate operator and the
// precedence level of that spelling.
type checkedOperator struct {
	js   string
	prec int
}

// checkedOperators maps the operators a predicate may use to the JavaScript
// operator with the same meaning. Equality is absent: equalityJS renders it from
// the operand type. Division and remainder are absent too: Quill's integer
// division is not JavaScript's, so divisionJS renders them.
var checkedOperators = map[string]checkedOperator{
	"and": {"&&", precAnd},
	"or":  {"||", precOr},
	"<":   {"<", precCompare},
	"<=":  {"<=", precCompare},
	">":   {">", precCompare},
	">=":  {">=", precCompare},
	"+":   {"+", precAdd},
	"-":   {"-", precAdd},
	"*":   {"*", precMul},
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
