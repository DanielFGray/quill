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
// build or for a function with no demand. A demand the emitter cannot render
// refuses the build, so no demand is dropped without a word.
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
		ref, known := e.refinements[refined.Name]
		if !known {
			refuse("checked build: %s takes %s, a refined type this module neither declares nor imports, so its predicate is not emitted", bind.Name, refined.Name)
		}
		// An imported type's predicate is emitted once, in its declaring module. This
		// module imports the namespace and calls check, so no predicate text is copied.
		if ref.Module != e.modulePath {
			e.valueReferences[checker.DeclarationID{Module: ref.Module, Name: refined.Name}] = true
		}
		checks = append(checks, violation(
			refined.Name+".check("+params[i]+")._tag === \"None\"",
			strconv.Quote(bind.Name+" expects "+refined.Name+" ("+ref.Text+"); arguments "), argumentsJSON))
	}
	precondition := function.Precondition()
	if precondition == nil {
		return checks
	}
	if len(precondition.Params) != len(params) {
		refuse("checked build: %s has %d parameters but its requires names %d; the clause cannot be checked", bind.Name, len(params), len(precondition.Params))
	}
	names := make(map[string]string, len(params))
	for i, name := range precondition.Params {
		names[name] = params[i]
	}
	clause := types.PredicateString(precondition.Predicate, nil)
	condition := "!(" + predicateJS(bind.Requires, names, bind.Name) + ")"
	return append(checks, violation(condition, strconv.Quote(bind.Name+" requires "+clause+"; arguments "), argumentsJSON))
}

// predicateJS renders a `requires` predicate as a JavaScript expression over the
// function's own parameters. names maps each predicate parameter name to the
// JavaScript name that holds its value. The predicate is the checker's form, so
// the emitter sees no source text; every form it cannot render is a refusal that
// names the function.
func predicateJS(pred types.PredicateExpr, names map[string]string, function string) string {
	switch p := pred.(type) {
	case types.PredName:
		text, ok := names[p.Name]
		if !ok {
			refuse("checked build: %s requires names %s, which is not a parameter", function, p.Name)
		}
		return text
	case types.PredInt:
		return p.Text
	case types.PredString:
		return strconv.Quote(p.Text)
	case types.PredUnary:
		switch p.Op {
		case "not":
			return "!(" + predicateJS(p.Operand, names, function) + ")"
		case "-":
			return "-(" + predicateJS(p.Operand, names, function) + ")"
		}
		refuse("checked build: %s requires uses the unary operator %q, which is not emitted", function, p.Op)
	case types.PredBinary:
		operator, ok := checkedOperators[p.Op]
		if !ok {
			refuse("checked build: %s requires uses the operator %q, which is not emitted", function, p.Op)
		}
		return "(" + predicateJS(p.Left, names, function) + " " + operator + " " + predicateJS(p.Right, names, function) + ")"
	case types.PredCall:
		if length, isLength := p.Function.(types.PredSelect); isLength && length.Field == "length" && len(p.Arguments) == 1 {
			if module, isName := length.Value.(types.PredName); isName && module.Name == "Array" {
				return "(" + predicateJS(p.Arguments[0], names, function) + ").length"
			}
		}
		if at, isAt := p.Function.(types.PredSelect); isAt && at.Field == "at" && len(p.Arguments) == 2 {
			if module, isName := at.Value.(types.PredName); isName && module.Name == "Array" {
				// The checker accepts a read only when the conjuncts before it entail
				// its bounds (design.md#predicate-demands). JavaScript `&&` and `||` skip
				// their right side in that same left-to-right order, so this read
				// never sees an index out of range.
				return "(" + predicateJS(p.Arguments[0], names, function) + ")[" + predicateJS(p.Arguments[1], names, function) + "]"
			}
		}
		refuse("checked build: %s requires calls %s, which is not a pure form the emitter renders", function, types.PredicateString(p, nil))
	}
	refuse("checked build: %s requires has a form the emitter does not render: %s", function, types.PredicateString(pred, nil))
	return ""
}

// checkedOperators maps the operators a predicate may use to the JavaScript
// operator with the same meaning. Division and remainder are absent: Quill's
// integer division is not JavaScript's, and a clause that uses it is refused.
var checkedOperators = map[string]string{
	"and": "&&",
	"or":  "||",
	"==":  "===",
	"!=":  "!==",
	"<":   "<",
	"<=":  "<=",
	">":   ">",
	">=":  ">=",
	"+":   "+",
	"-":   "-",
	"*":   "*",
}

// violation is the JavaScript statement that throws when condition holds. The
// thrown value is an Error named RefinementViolation: the runtime reads a thrown
// Error's name and message into the JsError it reports, so the name is what a
// caller matches on (design.md#checked-run).
func violation(condition, message, arguments string) string {
	return "if (" + condition + ") throw Object.assign(new Error(" + message + " + " + arguments + "), { name: \"RefinementViolation\" });"
}
