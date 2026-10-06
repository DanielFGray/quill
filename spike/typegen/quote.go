// Package typegen demonstrates a type-level program that constructs the
// compiler's existing syntax tree. The quoted constructors are ordinary
// internal/types applications; Interpret returns internal/syntax nodes.
package typegen

import (
	"fmt"

	"quill/internal/syntax"
	"quill/internal/types"
)

func app(name string, args ...types.Type) types.Type {
	return types.Apply{Con: types.NewCon(name), Args: args}
}

func atom(value string) types.Type { return app("$" + value) }

// Example is quoted as types.Type data: inc = x -> x + 1; answer = inc(41);
// main = succeed(answer). It uses only existing grammar forms.
func Example() types.Type {
	incBody := app("Lambda", atom("x"), app("Binary+", app("Name", atom("x")), app("Int", atom("1"))))
	answerBody := app("Call", app("Name", atom("inc")), app("Int", atom("41")))
	mainBody := app("Call", app("Name", atom("succeed")), app("Name", atom("answer")))
	return app("File",
		app("Value", atom("inc"), incBody),
		app("Value", atom("answer"), answerBody),
		app("Main", mainBody),
	)
}

// Interpret evaluates the small quoted language directly into the syntax
// package's public AST. It intentionally supports only this spike's nodes.
func Interpret(quoted types.Type) (*syntax.File, error) {
	root, ok := quoted.(types.Apply)
	if !ok || root.Con.Name != "File" {
		return nil, fmt.Errorf("typegen: expected File, got %s", types.Print(quoted))
	}
	file := &syntax.File{Name: "generated.quill"}
	var next int
	for _, decl := range root.Args {
		node, err := declaration(decl, &next)
		if err != nil {
			return nil, err
		}
		file.Declarations = append(file.Declarations, node)
	}
	return file, nil
}

func declaration(t types.Type, next *int) (syntax.Decl, error) {
	app, ok := t.(types.Apply)
	if !ok {
		return nil, fmt.Errorf("typegen: expected declaration, got %s", types.Print(t))
	}
	switch app.Con.Name {
	case "Value":
		if err := arity(app, 2); err != nil {
			return nil, err
		}
		name, err := text(app.Args[0])
		if err != nil {
			return nil, err
		}
		body, err := expression(app.Args[1], next)
		if err != nil {
			return nil, err
		}
		return &syntax.ValueDecl{Name: name, Type: types.Var{Name: "generated/value/" + name}, Body: body}, nil
	case "Main":
		if err := arity(app, 1); err != nil {
			return nil, err
		}
		body, err := expression(app.Args[0], next)
		if err != nil {
			return nil, err
		}
		return &syntax.MainDecl{Type: fresh(next), Body: body}, nil
	default:
		return nil, fmt.Errorf("typegen: unknown declaration constructor %q", app.Con.Name)
	}
}

func expression(t types.Type, next *int) (syntax.Expr, error) {
	app, ok := t.(types.Apply)
	if !ok {
		return nil, fmt.Errorf("typegen: expected expression, got %s", types.Print(t))
	}
	switch app.Con.Name {
	case "Name", "Int":
		if err := arity(app, 1); err != nil {
			return nil, err
		}
		value, err := text(app.Args[0])
		if err != nil {
			return nil, err
		}
		if app.Con.Name == "Name" {
			return &syntax.Name{ExprInfo: info(next), Text: value, Kind: syntax.LowerName}, nil
		}
		return &syntax.Literal{ExprInfo: info(next), Kind: syntax.IntLit, Value: value}, nil
	case "Lambda":
		if err := arity(app, 2); err != nil {
			return nil, err
		}
		name, err := text(app.Args[0])
		if err != nil {
			return nil, err
		}
		body, err := expression(app.Args[1], next)
		if err != nil {
			return nil, err
		}
		return &syntax.Lambda{ExprInfo: info(next), Parameters: []syntax.Binding{{Name: name, Type: fresh(next)}}, Body: body}, nil
	case "Binary+":
		if err := arity(app, 2); err != nil {
			return nil, err
		}
		left, err := expression(app.Args[0], next)
		if err != nil {
			return nil, err
		}
		right, err := expression(app.Args[1], next)
		if err != nil {
			return nil, err
		}
		return &syntax.Binary{ExprInfo: info(next), Operator: syntax.Plus, Left: left, Right: right}, nil
	case "Call":
		if err := arity(app, 2); err != nil {
			return nil, err
		}
		fn, err := expression(app.Args[0], next)
		if err != nil {
			return nil, err
		}
		arg, err := expression(app.Args[1], next)
		if err != nil {
			return nil, err
		}
		return &syntax.Call{ExprInfo: info(next), Function: fn, Arguments: []syntax.Expr{arg}}, nil
	default:
		return nil, fmt.Errorf("typegen: unknown expression constructor %q", app.Con.Name)
	}
}

func info(next *int) syntax.ExprInfo { return syntax.ExprInfo{Type: fresh(next)} }

func fresh(next *int) types.Var {
	*next++
	return types.Var{Name: fmt.Sprintf("generated/t%d", *next)}
}

func text(t types.Type) (string, error) {
	a, ok := t.(types.Apply)
	if !ok || len(a.Args) != 0 || len(a.Con.Name) < 2 || a.Con.Name[0] != '$' {
		return "", fmt.Errorf("typegen: expected quoted text, got %s", types.Print(t))
	}
	return a.Con.Name[1:], nil
}

func arity(a types.Apply, want int) error {
	if len(a.Args) != want {
		return fmt.Errorf("typegen: %s takes %d arguments, got %d", a.Con.Name, want, len(a.Args))
	}
	return nil
}
