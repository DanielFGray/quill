package emit

import (
	"strconv"
	"strings"
	"unicode"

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
	e.requiresDictionaries = bind.RequiresDictionaries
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
	if function.Precondition() == nil {
		return checks
	}
	e.attempt(func() {
		if check, ok := e.requiresCheck(bind, function, params, argumentsJSON); ok {
			checks = append(checks, check)
		}
	})
	return checks
}

// requiresCheck is the statement that tests the testable conjuncts of bind's `requires`
// clause. It reports false when no conjunct can be tested.
func (e *emitter) requiresCheck(bind checker.Binding, function types.Func, params []string, argumentsJSON string) (string, bool) {
	precondition := function.Precondition()
	if len(precondition.Params) != len(params) || len(function.Parameters()) != len(params) {
		refuse("checked build: %s has %d parameters but its requires names %d; the clause cannot be checked", bind.Name, len(params), len(precondition.Params))
	}
	names := make(map[string]string, len(params))
	for i, name := range precondition.Params {
		names[name] = params[i]
	}
	tested := e.testableConjuncts(bind.Requires)
	if len(tested) == 0 {
		return "", false
	}
	clause := types.PredicateString(conjoin(tested), nil)
	text, prec := e.predicateJS(conjoin(tested), names, bind.Name)
	condition := "!" + e.parenthesizeOperand(text, prec, precUnary, false)
	return violation(condition, strconv.Quote(bind.Name+" requires "+clause+"; arguments "), argumentsJSON), true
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
		return e.callJS(p, names, function), precPostfix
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

// callJS renders a call in a `requires` clause to a pure top-level function. The
// checker does not prove the function terminates, so a clause that calls one that
// does not makes the checked run hang at the call (design.md#checked-run). The
// call names the function the way
// the module body does: its own JavaScript, renamed when renameReserved renamed it,
// and imported when another module declares it. Every other callee refuses the
// build, and the refusal names it.
func (e *emitter) callJS(call types.PredCall, names map[string]string, function string) string {
	if call.Dictionary > 0 {
		return e.factCallJS(call, names, function)
	}
	callee, isName := call.Function.(types.PredName)
	if !isName {
		refuse("checked build: %s requires calls %s, which is not a named function the emitter renders", function, types.PredicateString(call, nil))
	}
	if _, isParam := names[callee.Name]; isParam {
		refuse("checked build: %s requires calls %s, a parameter, which is not a function", function, callee.Name)
	}
	// The lexer reads a constructor as UpperName and a function as LowerName. A
	// constructor value needs its declared field order and representation, which
	// the checked program does not carry, so the clause cannot render it.
	if unicode.IsUpper(rune(callee.Name[0])) {
		refuse("checked build: %s requires calls %s, a constructor; the emitter does not render a constructor in a clause, because the checked program does not carry its field order or representation", function, callee.Name)
	}
	signature, pure := e.pureSignature(callee.Name, names)
	if !pure {
		refuse("checked build: %s requires calls %s, which is not a pure top-level function, so the clause cannot be checked at run time", function, callee.Name)
	}
	// A polymorphic callee takes dictionary arguments that the clause does not pass.
	fn, isFunc := signature.(types.Func)
	if !isFunc || types.HasFreeVariable(signature) {
		refuse("checked build: %s requires calls %s, which is polymorphic, so its JavaScript takes dictionary arguments the clause does not pass", function, callee.Name)
	}
	if len(fn.Parameters()) != len(call.Arguments) {
		refuse("checked build: %s requires calls %s with %d arguments, but it takes %d", function, callee.Name, len(call.Arguments), len(fn.Parameters()))
	}
	id, imported := e.calleeIdentity(callee.Name)
	emitted := callee.Name
	if renamed, isRenamed := e.renamedTop[callee.Name]; isRenamed {
		emitted = renamed
	}
	if imported {
		e.valueReferences[id] = true
	}
	arguments := make([]string, len(call.Arguments))
	for i, argument := range call.Arguments {
		arguments[i], _ = e.predicateJS(argument, names, function)
	}
	return emitted + "(" + strings.Join(arguments, ", ") + ")"
}

// factCallJS renders a use of a protocol fact that no implementation expands as a call of
// the fact in the dictionary the function receives for the constraint the use names. The
// checker records that constraint on the use (types.PredCall.Dictionary), and every
// implementation's dictionary carries its facts in a checked build (factMember).
func (e *emitter) factCallJS(call types.PredCall, names map[string]string, function string) string {
	selected, isSelect := call.Function.(types.PredSelect)
	// A specialised copy knows some of its dictionaries, and names them by the constant
	// its operators come from; any other is the parameter at the use's position.
	var source checker.DictionaryArgument = checker.ParameterDictionary{Index: call.Dictionary - 1}
	if e.requiresDictionaries != nil && call.Dictionary <= len(e.requiresDictionaries) {
		source = e.requiresDictionaries[call.Dictionary-1]
	}
	if !isSelect {
		refuse("checked build: %s requires calls %s, whose dictionary the function does not receive", function, types.PredicateString(call, nil))
	}
	arguments := make([]string, len(call.Arguments))
	for i, argument := range call.Arguments {
		arguments[i], _ = e.predicateJS(argument, names, function)
	}
	return e.dictionaryValue(source) + "." + factMemberName(selected.Field) + "(" + strings.Join(arguments, ", ") + ")"
}

// factMemberName is the dictionary member that holds a protocol fact. The `$` keeps it
// apart from a method of the protocol.
func factMemberName(fact string) string {
	return "$fact_" + fact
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
	return factMemberName(fact.Name) + ": (" + strings.Join(parameters, ", ") + ") => (" + body + ")"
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

// pureSignature returns the type of a clause's callee when it is a top-level
// function whose result, after every arrow, is not an Effect. A name that is a
// parameter is never a callee.
func (e *emitter) pureSignature(name string, names map[string]string) (types.Type, bool) {
	if _, isParam := names[name]; isParam {
		return nil, false
	}
	signature, found := e.signatures[name]
	if !found {
		return nil, false
	}
	result := signature
	for {
		function, isFunc := result.(types.Func)
		if !isFunc {
			break
		}
		result = function.Result()
	}
	if isEffectType(result) {
		return nil, false
	}
	return signature, true
}

// signatures maps each top-level binding of the program, declared or imported,
// to its type.
func signatures(program *checker.Program) map[string]types.Type {
	out := make(map[string]types.Type, len(program.Bindings))
	for _, binding := range program.Bindings {
		out[binding.Name] = binding.Type
	}
	return out
}

// calleeIdentity is the declaration a clause name refers to: an import's declaring
// module, or this module. It reports whether the name is imported.
func (e *emitter) calleeIdentity(name string) (checker.DeclarationID, bool) {
	if from, imported := e.importedFrom[name]; imported {
		return checker.DeclarationID{Module: from, Name: name}, true
	}
	return checker.DeclarationID{Module: e.modulePath, Name: name}, false
}

// importedFrom maps each name a module imports to the module it comes from.
func importedFrom(program *checker.Program) map[string]string {
	from := map[string]string{}
	for _, imp := range program.Imports {
		for _, name := range imp.Names {
			from[name] = imp.Path
		}
	}
	return from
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

// testableConjuncts is the top-level conjuncts of a requires clause that a checked build
// can test. A conjunct naming a bodiless fact is left out: no body decides it at run time,
// so the checker's proof and the module's obligation list are the whole audit
// (design.md#assume).
func (e *emitter) testableConjuncts(clause types.PredicateExpr) []types.PredicateExpr {
	var tested []types.PredicateExpr
	for _, conjunct := range splitConjuncts(clause) {
		if !e.namesBodilessFact(conjunct) {
			tested = append(tested, conjunct)
		}
	}
	return tested
}

func (e *emitter) namesBodilessFact(pred types.PredicateExpr) bool {
	switch p := pred.(type) {
	case types.PredCall:
		if name, ok := p.Function.(types.PredName); ok && e.bodilessFacts[checker.FactKey{Module: name.Module, Name: name.Name}] {
			return true
		}
		for _, argument := range p.Arguments {
			if e.namesBodilessFact(argument) {
				return true
			}
		}
	case types.PredBinary:
		return e.namesBodilessFact(p.Left) || e.namesBodilessFact(p.Right)
	case types.PredUnary:
		return e.namesBodilessFact(p.Operand)
	}
	return false
}

func splitConjuncts(pred types.PredicateExpr) []types.PredicateExpr {
	if binary, ok := pred.(types.PredBinary); ok && binary.Op == "and" {
		return append(splitConjuncts(binary.Left), splitConjuncts(binary.Right)...)
	}
	return []types.PredicateExpr{pred}
}

func conjoin(parts []types.PredicateExpr) types.PredicateExpr {
	joined := parts[0]
	for _, part := range parts[1:] {
		joined = types.PredBinary{Op: "and", Left: joined, Right: part}
	}
	return joined
}
