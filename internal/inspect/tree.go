package inspect

import (
	"quill/internal/checker"
	"quill/internal/syntax"
	"quill/internal/types"
)

// Node is one item of a syntax tree or a checked tree. Kind names the construct
// ("value", "call", "match"). Role says what the node is to its parent ("body",
// "argument", "arm"). Text is the item's own text: a name, a literal, an
// operator, a field. Type is the printed type of an expression or binding.
// Effect is that type split into A, E and R, set only on a checked node whose
// type is an Effect: it is how a consumer reads the node's error and capability
// rows from structure rather than from the printed Type.
type Node struct {
	Kind     string  `json:"kind"`
	Role     string  `json:"role,omitempty"`
	Span     Span    `json:"span"`
	Text     string  `json:"text,omitempty"`
	Type     string  `json:"type,omitempty"`
	Effect   *Effect `json:"effect,omitempty"`
	Public   bool    `json:"public,omitempty"`
	Children []*Node `json:"children,omitempty"`
}

func parseTree(file *syntax.File) *Node {
	root := &Node{Kind: "file", Text: file.Name}
	for _, d := range file.Declarations {
		root.Children = append(root.Children, declNode(d))
	}
	if n := len(root.Children); n > 0 {
		root.Span = Span{Start: root.Children[0].Span.Start, End: root.Children[n-1].Span.End}
	}
	return root
}

func declNode(d syntax.Decl) *Node {
	switch d := d.(type) {
	case *syntax.ValueDecl:
		return valueNode("value", d.Span, d.Public, d.Name, d.Type, d.Body)
	case *syntax.RecDecl:
		return valueNode("rec", d.Span, d.Public, d.Name, d.Type, d.Body)
	case *syntax.MainDecl:
		return valueNode("main", d.Span, false, "main", d.Type, d.Body)
	case *syntax.TypeSig:
		return &Node{Kind: "signature", Span: spanOf(d.Span), Public: d.Public, Text: d.Name, Type: types.Print(d.Type)}
	case *syntax.ServiceDecl:
		return &Node{Kind: "service", Span: spanOf(d.Span), Public: d.Public, Text: d.Name, Type: types.Print(d.Type)}
	case *syntax.ImportDecl:
		n := &Node{Kind: "import", Span: spanOf(d.Span), Text: d.Path}
		if d.Namespace != "" {
			n.Children = append(n.Children, &Node{Kind: "name", Role: "namespace", Span: spanOf(d.NamespaceSpan), Text: d.Namespace})
		}
		for _, name := range d.Names {
			n.Children = append(n.Children, &Node{Kind: "name", Role: "imported", Span: spanOf(name.Span), Text: name.Text})
		}
		return n
	case *syntax.TypeDecl:
		n := &Node{Kind: "type", Span: spanOf(d.Span), Public: d.Public, Text: d.Name}
		for _, c := range d.Constructors {
			n.Children = append(n.Children, fieldsNode("constructor", "", c.Span, c.Name, c.Fields))
		}
		return n
	case *syntax.ErrorDecl:
		return fieldsNode("error", "", d.Span, d.Name, d.Fields, withPublic(d.Public))
	}
	return &Node{Kind: "unknown"}
}

func withPublic(public bool) func(*Node) { return func(n *Node) { n.Public = public } }

func fieldsNode(kind, role string, span syntax.Span, name string, fields []syntax.TypeField, opts ...func(*Node)) *Node {
	n := &Node{Kind: kind, Role: role, Span: spanOf(span), Text: name}
	for _, f := range fields {
		n.Children = append(n.Children, &Node{Kind: "field", Span: spanOf(f.Span), Text: f.Name, Type: types.Print(f.Type)})
	}
	for _, opt := range opts {
		opt(n)
	}
	return n
}

func valueNode(kind string, span syntax.Span, public bool, name string, typ types.Type, body syntax.Expr) *Node {
	return &Node{
		Kind: kind, Span: spanOf(span), Public: public, Text: name, Type: types.Print(typ),
		Children: []*Node{exprNode(body, "body")},
	}
}

func exprNode(e syntax.Expr, role string) *Node {
	info := e.Info()
	n := &Node{Role: role, Span: spanOf(info.Span), Type: types.Print(info.Type)}
	switch e := e.(type) {
	case *syntax.Name:
		n.Kind, n.Text = "name", e.Text
	case *syntax.Literal:
		n.Kind, n.Text = "literal", e.Value
		if e.Kind == syntax.Unit {
			n.Text = "()"
		}
	case *syntax.Lambda:
		n.Kind = "lambda"
		for _, parameter := range e.Parameters {
			n.Children = append(n.Children, &Node{Kind: "parameter", Text: parameter.Name, Span: spanOf(parameter.Span)})
		}
		n.Children = append(n.Children, exprNode(e.Body, "body"))
	case *syntax.Call:
		n.Kind = "call"
		n.Children = []*Node{exprNode(e.Function, "function")}
		for _, a := range e.Arguments {
			n.Children = append(n.Children, exprNode(a, "argument"))
		}
	case *syntax.Construct:
		n.Kind = "construct"
		n.Children = []*Node{exprNode(e.Constructor, "constructor")}
		for _, f := range e.Fields {
			n.Children = append(n.Children, &Node{
				Kind: "field", Span: spanOf(f.Span), Text: f.Name,
				Children: []*Node{exprNode(f.Value, "value")},
			})
		}
	case *syntax.Select:
		n.Kind, n.Text = "select", e.Field
		n.Children = []*Node{exprNode(e.Value, "value")}
	case *syntax.Unary:
		n.Kind, n.Text = "unary", e.Operator.String()
		n.Children = []*Node{exprNode(e.Operand, "operand")}
	case *syntax.Binary:
		n.Kind, n.Text = "binary", e.Operator.String()
		n.Children = []*Node{exprNode(e.Left, "left"), exprNode(e.Right, "right")}
	case *syntax.RangeExpr:
		n.Kind, n.Text = "range", ".."
		n.Children = []*Node{exprNode(e.Lo, "lo"), exprNode(e.Hi, "hi")}
	case *syntax.MatchExpr:
		n.Kind = "match"
		n.Children = []*Node{exprNode(e.Value, "scrutinee")}
		for _, arm := range e.Arms {
			n.Children = append(n.Children, armNode(spanOf(arm.Span), arm.Pattern, exprNode(arm.Body, "body")))
		}
	case *syntax.DoExpr:
		n.Kind = "do"
		for _, s := range e.Steps {
			step := &Node{Kind: "step", Span: spanOf(s.Span), Children: []*Node{exprNode(s.Value, "value")}}
			if s.Binding != nil {
				step.Text = s.Binding.Name
			}
			n.Children = append(n.Children, step)
		}
		if e.Result != nil {
			n.Children = append(n.Children, exprNode(e.Result, "result"))
		}
	default:
		n.Kind = "unknown"
	}
	return n
}

func armNode(span Span, p syntax.Pattern, body *Node) *Node {
	pattern := &Node{Kind: "pattern", Span: spanOf(p.Span), Text: p.Name}
	for _, f := range p.Fields {
		pattern.Children = append(pattern.Children, &Node{Kind: "field", Span: spanOf(f.Span), Text: f.Name + ": " + f.Binding.Name})
	}
	return &Node{Kind: "arm", Span: span, Children: []*Node{pattern, body}}
}

// armSpan covers a checked arm, which keeps no span of its own: from its
// pattern to the end of its body.
func armSpan(pattern syntax.Span, body *Node) Span {
	return Span{Start: positionOf(pattern.Start), End: body.Span.End}
}

// declarationSpans maps each binding the file declares to its declaration's span.
// The checker's Binding carries no span, so both the checked tree and the binding
// list take it from the parse tree: one concept, one span. A binding the file only
// imports has no entry.
func declarationSpans(file *syntax.File) map[string]syntax.Span {
	spans := map[string]syntax.Span{}
	for _, d := range file.Declarations {
		switch d := d.(type) {
		case *syntax.ValueDecl:
			spans[d.Name] = d.Span
		case *syntax.RecDecl:
			spans[d.Name] = d.Span
		case *syntax.MainDecl:
			spans["main"] = d.Span
		case *syntax.ServiceDecl:
			spans[d.Name] = d.Span
		}
	}
	return spans
}

// checkedTree holds one node per binding the file declares, spanned by its
// declaration, with the checker's own expression tree below it. An imported
// binding belongs to another file's tree.
func (p printer) checkedTree(file *syntax.File, program *checker.Program, spans map[string]syntax.Span) *Node {
	root := &Node{Kind: "program", Text: file.Name}
	add := func(b checker.Binding) {
		span, declared := spans[b.Name]
		if !declared {
			return
		}
		n := &Node{Kind: "binding", Span: spanOf(span), Text: b.Name, Type: p.modules.Print(b.Type), Effect: p.effectOfValue(b.Type), Public: b.Public}
		if b.Value != nil {
			n.Children = []*Node{p.checkedExpr(b.Value, "body")}
		}
		root.Children = append(root.Children, n)
	}
	for _, b := range program.Bindings {
		add(b)
	}
	if program.Main != nil {
		add(*program.Main)
	}
	if n := len(root.Children); n > 0 {
		root.Span = Span{Start: root.Children[0].Span.Start, End: root.Children[n-1].Span.End}
	}
	return root
}

func (p printer) checkedExpr(e checker.Expr, role string) *Node {
	info := e.Info()
	n := &Node{Role: role, Span: spanOf(info.Span), Type: p.modules.Print(info.Type), Effect: p.effectOfValue(info.Type)}
	switch e := e.(type) {
	case *checker.Name:
		n.Kind, n.Text = "name", e.Text
	case *checker.Literal:
		n.Kind, n.Text = "literal", e.Value
	case *checker.Lambda:
		n.Kind = "lambda"
		for _, parameter := range e.Parameters {
			n.Children = append(n.Children, &Node{Kind: "parameter", Text: parameter})
		}
		n.Children = append(n.Children, p.checkedExpr(e.Body, "body"))
	case *checker.Call:
		n.Kind = "call"
		n.Children = []*Node{p.checkedExpr(e.Function, "function")}
		for _, a := range e.Arguments {
			n.Children = append(n.Children, p.checkedExpr(a, "argument"))
		}
	case *checker.Construct:
		n.Kind, n.Text = "construct", e.Constructor
		for _, field := range e.Fields {
			value := p.checkedExpr(field.Value, "value")
			n.Children = append(n.Children, &Node{Kind: "field", Span: value.Span, Text: field.Label, Children: []*Node{value}})
		}
	case *checker.Select:
		// A qualified read names its service or protocol and has no value expression.
		switch {
		case e.ServiceLabel != "":
			n.Kind, n.Text = "service-read", e.ServiceLabel+"."+e.Field
		case e.Protocol != "":
			n.Kind, n.Text = "protocol-read", e.Protocol+"."+e.Field
		default:
			n.Kind, n.Text = "select", e.Field
			n.Children = []*Node{p.checkedExpr(e.Value, "value")}
		}
	case *checker.Unary:
		n.Kind, n.Text = "unary", e.Operator.String()
		n.Children = []*Node{p.checkedExpr(e.Operand, "operand")}
	case *checker.Binary:
		n.Kind, n.Text = "binary", e.Operator.String()
		n.Children = []*Node{p.checkedExpr(e.Left, "left"), p.checkedExpr(e.Right, "right")}
	case *checker.Match:
		n.Kind = "match"
		n.Children = []*Node{p.checkedExpr(e.Value, "scrutinee")}
		for _, arm := range e.Arms {
			body := p.checkedExpr(arm.Body, "body")
			n.Children = append(n.Children, armNode(armSpan(arm.Pattern.Span, body), arm.Pattern, body))
		}
	case *checker.Do:
		n.Kind = "do"
		for _, s := range e.Steps {
			value := p.checkedExpr(s.Value, "value")
			n.Children = append(n.Children, &Node{Kind: "step", Span: value.Span, Text: s.Name, Children: []*Node{value}})
		}
	default:
		n.Kind = "unknown"
	}
	return n
}
