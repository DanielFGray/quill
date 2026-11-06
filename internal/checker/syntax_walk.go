package checker

import (
	"fmt"
	"strconv"
	"strings"

	"quill/internal/decider"
	"quill/internal/syntax"
)

func walkSyntaxUntil(expression syntax.Expr, visit func(syntax.Expr) bool) bool {
	stack := []syntax.Expr{expression}
	for len(stack) > 0 {
		last := len(stack) - 1
		node := stack[last]
		stack = stack[:last]
		if node == nil {
			continue
		}
		if visit(node) {
			return true
		}
		children := syntaxChildren(node)
		for i := len(children) - 1; i >= 0; i-- {
			stack = append(stack, children[i])
		}
	}
	return false
}

func syntaxChildren(expression syntax.Expr) []syntax.Expr {
	var children []syntax.Expr
	add := func(child syntax.Expr) {
		if child != nil {
			children = append(children, child)
		}
	}
	switch n := expression.(type) {
	case *syntax.Lambda:
		add(n.Body)
	case *syntax.Call:
		add(n.Function)
		children = append(children, n.Arguments...)
	case *syntax.Construct:
		add(n.Constructor)
		for _, field := range n.Fields {
			add(field.Value)
		}
	case *syntax.RecordExpr:
		add(n.Base)
		add(n.Overlay)
		for _, field := range n.Fields {
			add(field.Value)
		}
	case *syntax.Select:
		add(n.Value)
	case *syntax.Unary:
		add(n.Operand)
	case *syntax.Binary:
		add(n.Left)
		add(n.Right)
	case *syntax.RangeExpr:
		add(n.Lo)
		add(n.Hi)
	case *syntax.Array:
		for _, element := range n.Elements {
			add(element.Value)
		}
	case *syntax.Tuple:
		for _, element := range n.Elements {
			add(element)
		}
	case *syntax.IfExpr:
		add(n.Condition)
		add(n.Then)
		add(n.Else)
	case *syntax.MatchExpr:
		add(n.Value)
		for _, arm := range n.Arms {
			add(arm.Body)
		}
	case *syntax.LetExpr:
		for _, binding := range n.Bindings {
			add(binding.Value)
		}
		add(n.Body)
	case *syntax.DoExpr:
		for _, step := range n.Steps {
			add(step.Value)
		}
		add(n.Result)
	case *syntax.ProvideExpr:
		add(n.Layers)
		add(n.Body)
	}
	return children
}

// exprKey is structuralExprKey over this checker's bindings, computed once per node.
func (c *Checker) exprKey(expression syntax.Expr) string {
	if key, ok := c.exprKeys[expression]; ok {
		return key
	}
	key := structuralExprKey(expression, c.bindings)
	c.exprKeys[expression] = key
	return key
}

func structuralExprKey(expression syntax.Expr, bindings decider.Bindings) string {
	var key strings.Builder
	writeExprKey(&key, expression, bindings)
	return key.String()
}

func writeExprKey(key *strings.Builder, expression syntax.Expr, bindings decider.Bindings) {
	writeText := func(value string) {
		key.WriteString(strconv.Itoa(len(value)))
		key.WriteByte(':')
		key.WriteString(value)
	}
	switch n := expression.(type) {
	case *syntax.Name:
		key.WriteByte('n')
		key.WriteString(strconv.Itoa(bindings[n]))
		key.WriteByte(':')
		writeText(n.Text)
	case *syntax.Literal:
		key.WriteByte('l')
		key.WriteString(strconv.Itoa(int(n.Kind)))
		key.WriteByte(':')
		writeText(n.Value)
	case *syntax.Call:
		key.WriteByte('c')
		writeExprKey(key, n.Function, bindings)
		for _, argument := range n.Arguments {
			writeExprKey(key, argument, bindings)
		}
		key.WriteByte(';')
	case *syntax.Construct:
		key.WriteByte('C')
		writeExprKey(key, n.Constructor, bindings)
		writeFieldsKey(key, n.Fields, bindings)
	case *syntax.RecordExpr:
		key.WriteByte('r')
		writeExprKey(key, n.Base, bindings)
		writeExprKey(key, n.Overlay, bindings)
		writeFieldsKey(key, n.Fields, bindings)
	case *syntax.Select:
		key.WriteByte('s')
		writeText(n.Field)
		writeText(n.Constructor)
		writeExprKey(key, n.Value, bindings)
	case *syntax.Unary:
		key.WriteByte('u')
		key.WriteString(strconv.Itoa(int(n.Operator)))
		key.WriteByte(':')
		writeExprKey(key, n.Operand, bindings)
	case *syntax.Binary:
		key.WriteByte('b')
		key.WriteString(strconv.Itoa(int(n.Operator)))
		key.WriteByte(':')
		writeExprKey(key, n.Left, bindings)
		writeExprKey(key, n.Right, bindings)
	case *syntax.RangeExpr:
		key.WriteByte('g')
		writeExprKey(key, n.Lo, bindings)
		writeExprKey(key, n.Hi, bindings)
	case *syntax.Array:
		key.WriteByte('a')
		for _, element := range n.Elements {
			key.WriteString(strconv.FormatBool(element.Spread))
			writeExprKey(key, element.Value, bindings)
		}
		key.WriteByte(';')
	case *syntax.Tuple:
		key.WriteByte('T')
		for _, element := range n.Elements {
			writeExprKey(key, element, bindings)
		}
		key.WriteByte(';')
	case *syntax.IfExpr:
		key.WriteByte('i')
		writeExprKey(key, n.Condition, bindings)
		writeExprKey(key, n.Then, bindings)
		writeExprKey(key, n.Else, bindings)
	case *syntax.MatchExpr:
		key.WriteByte('m')
		writeExprKey(key, n.Value, bindings)
		for _, arm := range n.Arms {
			writePatternKey(key, arm.Pattern)
			writeExprKey(key, arm.Body, bindings)
		}
		key.WriteByte(';')
	case *syntax.LetExpr:
		key.WriteByte('t')
		for _, binding := range n.Bindings {
			writeText(binding.Name)
			writeExprKey(key, binding.Value, bindings)
		}
		writeExprKey(key, n.Body, bindings)
	case *syntax.DoExpr:
		key.WriteByte('d')
		for _, step := range n.Steps {
			if step.Binding != nil {
				writeText(step.Binding.Name)
			}
			writeExprKey(key, step.Value, bindings)
		}
		writeExprKey(key, n.Result, bindings)
		key.WriteByte(';')
	case *syntax.ProvideExpr:
		key.WriteByte('p')
		writeExprKey(key, n.Layers, bindings)
		writeExprKey(key, n.Body, bindings)
	default:
		key.WriteByte('?')
		key.WriteString(fmt.Sprintf("%T", expression))
	}
}

func writeFieldsKey(key *strings.Builder, fields []syntax.PayloadField, bindings decider.Bindings) {
	for _, field := range fields {
		key.WriteString(strconv.Itoa(len(field.Name)))
		key.WriteByte(':')
		key.WriteString(field.Name)
		writeExprKey(key, field.Value, bindings)
	}
	key.WriteByte(';')
}

func writePatternKey(key *strings.Builder, pattern syntax.Pattern) {
	key.WriteString(strconv.Itoa(int(pattern.Kind)))
	key.WriteByte(':')
	key.WriteString(pattern.Name)
	key.WriteByte(':')
	if pattern.Binding != nil {
		key.WriteString(pattern.Binding.Name)
	}
	for _, field := range pattern.Fields {
		key.WriteString(field.Name)
		key.WriteByte('=')
		key.WriteString(field.Binding.Name)
	}
	for _, element := range pattern.Elements {
		writePatternKey(key, element)
	}
	key.WriteByte(';')
}
