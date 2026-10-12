package checker

import (
	"strconv"

	"quill/internal/decider"
	"quill/internal/syntax"
)

// decide runs the decider on a demand with the facts in hand and the facts the
// language fixes about array lengths.
func (c *Checker) decide(demand syntax.Expr, facts []syntax.Expr) bool {
	roots := append([]syntax.Expr{demand}, facts...)
	known := append(append([]syntax.Expr(nil), facts...), c.arrayLengthFacts(roots, facts)...)
	return decider.Entails(demand, known, c.bindings, c.typing())
}

// arrayLengthFacts states what the language fixes about array lengths. Every length
// the demand or the facts mention is at least 0, and the length of an array literal
// is its element count plus the lengths of its spreads. A term that an established
// fact equates with an array literal has the literal's length; roots only say which
// lengths occur.
func (c *Checker) arrayLengthFacts(roots, established []syntax.Expr) []syntax.Expr {
	var bounds []syntax.Expr
	seen := map[string]struct{}{}
	literals := c.equatedLiterals(established)
	for _, root := range roots {
		walkSyntaxUntil(root, func(node syntax.Expr) bool {
			call, ok := node.(*syntax.Call)
			if !ok || !c.isArrayLength(call) {
				return false
			}
			key := c.exprKey(call)
			if _, done := seen[key]; !done {
				seen[key] = struct{}{}
				bounds = append(bounds, &syntax.Binary{Operator: syntax.LessEqual, Left: &syntax.Literal{Kind: syntax.IntLit, Value: "0"}, Right: call})
				if equation, ok := c.literalLengthEquation(call); ok {
					bounds = append(bounds, equation)
				}
				// A term known equal to a literal has the literal's length.
				for _, literal := range literals[c.exprKey(call.Arguments[0])] {
					literalLength := &syntax.Call{Function: call.Function, Arguments: []syntax.Expr{literal}}
					bounds = append(bounds, &syntax.Binary{Operator: syntax.Equal, Left: call, Right: literalLength, Identity: true})
					if equation, ok := c.literalLengthEquation(literalLength); ok {
						bounds = append(bounds, equation)
					}
				}
			}
			return false
		})
	}
	return bounds
}

// equatedLiterals maps the key of each term that an established fact equates
// with an array literal, on either side, to those literals. A fact is read
// through `and` only: an equation under `not`, `or`, `if`, `match` or a lambda
// is not established, and the demand is not a fact.
func (c *Checker) equatedLiterals(established []syntax.Expr) map[string][]*syntax.Array {
	literals := map[string][]*syntax.Array{}
	for _, fact := range established {
		for _, conjunct := range syntaxConjuncts(fact) {
			binary, ok := conjunct.(*syntax.Binary)
			if !ok || binary.Operator != syntax.Equal {
				continue
			}
			for _, sides := range [][2]syntax.Expr{{binary.Left, binary.Right}, {binary.Right, binary.Left}} {
				if literal, ok := sides[1].(*syntax.Array); ok {
					if _, isLiteral := sides[0].(*syntax.Array); !isLiteral {
						key := c.exprKey(sides[0])
						literals[key] = append(literals[key], literal)
					}
				}
			}
		}
	}
	return literals
}

func (c *Checker) isArrayLength(call *syntax.Call) bool {
	member, ok := call.Function.(*syntax.Select)
	if !ok || member.Field != "length" || len(call.Arguments) != 1 {
		return false
	}
	qualifier, ok := member.Value.(*syntax.Name)
	if !ok {
		return false
	}
	return qualifier.Text == "Array" && c.bindings[qualifier] == 0
}

// literalLengthEquation states the length of an array literal: each element adds
// one, and a spread adds the length of the array it spreads.
func (c *Checker) literalLengthEquation(length *syntax.Call) (syntax.Expr, bool) {
	array, ok := length.Arguments[0].(*syntax.Array)
	if !ok {
		return nil, false
	}
	count := 0
	var spreads []syntax.Expr
	for _, element := range array.Elements {
		if element.Spread {
			spreads = append(spreads, &syntax.Call{Function: length.Function, Arguments: []syntax.Expr{element.Value}})
		} else {
			count++
		}
	}
	var total syntax.Expr = &syntax.Literal{Kind: syntax.IntLit, Value: strconv.Itoa(count)}
	for _, spread := range spreads {
		total = &syntax.Binary{Operator: syntax.Plus, Left: total, Right: spread}
	}
	return &syntax.Binary{Operator: syntax.Equal, Left: length, Right: total, Identity: true}, true
}
