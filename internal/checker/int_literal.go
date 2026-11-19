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

// recordFieldNames returns the set of field names for a record type, or nil if
// the type is not a concrete record.
func (c *Checker) recordFieldNames(t types.Type) map[string]bool {
	resolved := c.u.Resolve(t)
	switch rt := resolved.(type) {
	case types.RecordType:
		if row, ok := rt.Row().(types.RowExtend); ok {
			return c.rowFieldNames(row)
		}
		return nil
	case types.RowExtend:
		return c.rowFieldNames(rt)
	case types.Apply:
		// A named record type has the fields of its one constructor.
		entries := c.fieldsOf(rt)
		if len(entries) == 0 {
			return nil
		}
		fields := make(map[string]bool, len(entries))
		for _, entry := range entries {
			fields[entry.Label] = true
		}
		return fields
	}
	return nil
}

func (c *Checker) rowFieldNames(row types.RowExtend) map[string]bool {
	fields := map[string]bool{}
	for {
		fields[row.Label] = true
		tail := c.u.Resolve(row.Tail())
		if next, ok := tail.(types.RowExtend); ok {
			row = next
			continue
		}
		if _, isVar := tail.(types.RowVar); isVar {
			return nil // open row, can't determine all fields
		}
		break
	}
	return fields
}

// validatePredicateFieldAccess checks that PredSelect nodes in the predicate
// that refer to the binder name access fields that exist in the base record.
// If the base is not a record, any field access on the binder is an error.
func (c *Checker) validatePredicateFieldAccess(base types.Type, binder string, predicate types.PredicateExpr, span syntax.Span) {
	fields := c.recordFieldNames(base)
	if fields == nil {
		// Base is not a concrete record. Check that the binder is not used for field access.
		c.walkPredicateForInvalidFieldAccess(binder, base, predicate, span)
		return
	}
	c.walkPredicateForFieldAccess(binder, fields, predicate, span)
}

func (c *Checker) walkPredicateForInvalidFieldAccess(binder string, base types.Type, predicate types.PredicateExpr, span syntax.Span) {
	switch p := predicate.(type) {
	case types.PredInt:
		if !intLiteralInSafeRange(p.Text) {
			c.report(span, p.Text, "int literal out of safe range: "+p.Text, nil, nil)
		}
	case types.PredUnary:
		c.walkPredicateForInvalidFieldAccess(binder, base, p.Operand, span)
	case types.PredBinary:
		c.walkPredicateForInvalidFieldAccess(binder, base, p.Left, span)
		c.walkPredicateForInvalidFieldAccess(binder, base, p.Right, span)
	case types.PredSelect:
		c.walkPredicateForInvalidFieldAccess(binder, base, p.Value, span)
		// If the value is the binder name, field access is invalid on non-record base
		if name, ok := p.Value.(types.PredName); ok && name.Name == binder {
			c.report(syntaxSpan(p.At), p.Field, "field access on non-record type "+types.Print(base), nil, nil)
		}
	case types.PredRecord:
		for _, field := range p.Fields {
			c.walkPredicateForInvalidFieldAccess(binder, base, field.Value, span)
		}
	case types.PredArray:
		for _, element := range p.Elements {
			c.walkPredicateForInvalidFieldAccess(binder, base, element, span)
		}
	case types.PredCall:
		c.walkPredicateForInvalidFieldAccess(binder, base, p.Function, span)
		for _, argument := range p.Arguments {
			c.walkPredicateForInvalidFieldAccess(binder, base, argument, span)
		}
	case types.PredImplies:
		c.walkPredicateForInvalidFieldAccess(binder, base, p.Left, span)
		c.walkPredicateForInvalidFieldAccess(binder, base, p.Right, span)
	}
}

func (c *Checker) walkPredicateForFieldAccess(binder string, fields map[string]bool, predicate types.PredicateExpr, span syntax.Span) {
	switch p := predicate.(type) {
	case types.PredInt:
		if !intLiteralInSafeRange(p.Text) {
			c.report(span, p.Text, "int literal out of safe range: "+p.Text, nil, nil)
		}
	case types.PredUnary:
		c.walkPredicateForFieldAccess(binder, fields, p.Operand, span)
	case types.PredBinary:
		c.walkPredicateForFieldAccess(binder, fields, p.Left, span)
		c.walkPredicateForFieldAccess(binder, fields, p.Right, span)
	case types.PredSelect:
		c.walkPredicateForFieldAccess(binder, fields, p.Value, span)
		// If the value is the binder name, check that the field exists
		if name, ok := p.Value.(types.PredName); ok && name.Name == binder {
			if !fields[p.Field] {
				c.report(syntaxSpan(p.At), p.Field, "record has no such field: "+p.Field, nil, nil)
			}
		}
	case types.PredRecord:
		for _, field := range p.Fields {
			c.walkPredicateForFieldAccess(binder, fields, field.Value, span)
		}
	case types.PredArray:
		for _, element := range p.Elements {
			c.walkPredicateForFieldAccess(binder, fields, element, span)
		}
	case types.PredCall:
		c.walkPredicateForFieldAccess(binder, fields, p.Function, span)
		for _, argument := range p.Arguments {
			c.walkPredicateForFieldAccess(binder, fields, argument, span)
		}
	case types.PredImplies:
		c.walkPredicateForFieldAccess(binder, fields, p.Left, span)
		c.walkPredicateForFieldAccess(binder, fields, p.Right, span)
	}
}

// validateIntPredicate validates integer literals in a predicate. Kept for
// callers that only need int literal validation (e.g., preconditions).
func (c *Checker) validateIntPredicate(predicate types.PredicateExpr, span syntax.Span) {
	c.walkPredicateForIntLiterals(predicate, span)
}

func (c *Checker) walkPredicateForIntLiterals(predicate types.PredicateExpr, span syntax.Span) {
	switch value := predicate.(type) {
	case types.PredInt:
		if !intLiteralInSafeRange(value.Text) {
			c.report(span, value.Text, "int literal out of safe range: "+value.Text, nil, nil)
		}
	case types.PredUnary:
		c.walkPredicateForIntLiterals(value.Operand, span)
	case types.PredBinary:
		c.walkPredicateForIntLiterals(value.Left, span)
		c.walkPredicateForIntLiterals(value.Right, span)
	case types.PredSelect:
		c.walkPredicateForIntLiterals(value.Value, span)
	case types.PredRecord:
		for _, field := range value.Fields {
			c.walkPredicateForIntLiterals(field.Value, span)
		}
	case types.PredArray:
		for _, element := range value.Elements {
			c.walkPredicateForIntLiterals(element, span)
		}
	case types.PredCall:
		c.walkPredicateForIntLiterals(value.Function, span)
		for _, argument := range value.Arguments {
			c.walkPredicateForIntLiterals(argument, span)
		}
	case types.PredImplies:
		c.walkPredicateForIntLiterals(value.Left, span)
		c.walkPredicateForIntLiterals(value.Right, span)
	}
}
