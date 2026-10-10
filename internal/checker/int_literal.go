package checker

import (
	"math/big"

	"quill/internal/syntax"
	"quill/internal/types"
)

var maxSafeInteger, _ = new(big.Int).SetString("9007199254740991", 10)

// intLiteralInSafeRange compares the absolute written value before binary64 can round it.
func intLiteralInSafeRange(text string) bool {
	value, ok := new(big.Int).SetString(text, 10)
	return ok && value.CmpAbs(maxSafeInteger) <= 0
}

func (c *Checker) validateIntPredicate(predicate types.PredicateExpr, span syntax.Span) {
	switch value := predicate.(type) {
	case types.PredInt:
		if !intLiteralInSafeRange(value.Text) {
			c.report(span, value.Text, "int literal out of safe range: "+value.Text, nil, nil)
		}
	case types.PredUnary:
		c.validateIntPredicate(value.Operand, span)
	case types.PredBinary:
		c.validateIntPredicate(value.Left, span)
		c.validateIntPredicate(value.Right, span)
	case types.PredSelect:
		c.validateIntPredicate(value.Value, span)
	case types.PredRecord:
		for _, field := range value.Fields {
			c.validateIntPredicate(field.Value, span)
		}
	case types.PredArray:
		for _, element := range value.Elements {
			c.validateIntPredicate(element, span)
		}
	case types.PredCall:
		c.validateIntPredicate(value.Function, span)
		for _, argument := range value.Arguments {
			c.validateIntPredicate(argument, span)
		}
	case types.PredImplies:
		c.validateIntPredicate(value.Left, span)
		c.validateIntPredicate(value.Right, span)
	}
}
