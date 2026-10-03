package syntax_test

import (
	"os"
	"reflect"
	"testing"

	"quill/internal/checker"
	"quill/internal/emit"
	"quill/internal/syntax"
)

func TestApplicationPrecedence(t *testing.T) {
	for _, c := range []struct{ source, want string }{
		{"r = f x.y", "value r=call(name(f),select(name(x),y))"},
		{"r = f -x", "value r=-(name(f),name(x))"},
		{"r = f (-x)", "value r=call(name(f),-(name(x)))"},
		{"r = -f x * y", "value r=*(-(call(name(f),name(x))),name(y))"},
		{"r = f Some { value: 1 }", "value r=call(name(f),construct(name(Some),value:int(1)))"},
		{"r = f x + g y * 2", "value r=+(call(name(f),name(x)),*(call(name(g),name(y)),int(2)))"},
		{"r = f (x)", "value r=call(name(f),name(x))"},
		{"r = f(x)", "value r=call(name(f),name(x))"},
		{"r = f x (y)", "value r=call(call(name(f),name(x)),name(y))"},
		{"r = f x(y)", "value r=call(name(f),call(name(x),name(y)))"},
		{"r = map f (filter p xs)", "value r=call(call(name(map),name(f)),call(call(name(filter),name(p)),name(xs)))"},
		{"r = f x\n (y)", "value r=call(call(name(f),name(x)),name(y))"},
		{"r = f(x).y", "value r=select(call(name(f),name(x)),y)"},
		{"r = f (x).y", "value r=call(name(f),select(name(x),y))"},
		{"r = (f x) y", "value r=call(call(name(f),name(x)),name(y))"},
		{"r = f (x -> y)", "value r=call(name(f),lambda(x,name(y)))"},
		{"r = f (match x { Some -> y })", "value r=call(name(f),match(name(x),Some{}:name(y)))"},
		{"r = f (do { x })", "value r=call(name(f),do[name(x)])"},
		{"r = match f x { Some -> g\n x }", "value r=match(call(name(f),name(x)),Some{}:call(name(g),name(x)))"},
		{"r = do { x <- f\n  y, g\n  x }", "value r=do[x<-call(name(f),name(y)),call(name(g),name(x))]"},
		{"r = f\ny = 2", "value r=name(f);value y=int(2)"},
		{"r = f x\ny : int\ny = 2", "value r=call(name(f),name(x));signature y=int;value y=int(2)"},
		{"  r = f\n y = 2", "value r=name(f);value y=int(2)"},
		{"r = f x y = 2", "value r=call(name(f),name(x));value y=int(2)"},
		{"r = f x\n    y = 2", "value r=call(name(f),name(x));value y=int(2)"},
		{"r = f -- argument follows\n x", "value r=call(name(f),name(x))"},
	} {
		t.Run(c.source, func(t *testing.T) {
			file, diagnostics := syntax.Parse("application.quill", c.source)
			if len(diagnostics) != 0 {
				t.Fatal(diagnostics)
			}
			if got := describeFile(file); got != c.want {
				t.Fatalf("AST = %s, want %s", got, c.want)
			}
		})
	}
}

func TestApplicationRejectsSpacedTuple(t *testing.T) {
	_, diagnostics := syntax.Parse("application.quill", "r = f (x, y)")
	if len(diagnostics) == 0 || diagnostics[0].Message != "no tuples; write f(x, y)" {
		t.Fatalf("expected tuple hint, got %v", diagnostics)
	}
}

func TestGeometryApplicationReading(t *testing.T) {
	var trees []string
	for _, path := range []string{"../../program/geometry/lorentz.quill", "../../program/geometry/lorentz-applied.quill"} {
		source, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		file, parseDiagnostics := syntax.Parse("lorentz.quill", string(source))
		if len(parseDiagnostics) != 0 {
			t.Fatal(parseDiagnostics)
		}
		trees = append(trees, describeFile(file))
	}
	if trees[0] != trees[1] {
		t.Fatal("rewriting Lorentz calls changed its expression tree")
	}
}

func TestApplicationEmission(t *testing.T) {
	var emissions []string
	var curriedTree checker.Expr
	for _, source := range []string{
		"add = x -> y -> x + y\npartial = add(1)\nresult = add(1)(2) + partial(3)",
		"add = x -> y -> x + y\npartial = add(1)\nresult = add(1, 2) + partial(3)",
		"add = x -> y -> x + y\npartial = add 1\nresult = add 1 2 + partial 3",
	} {
		file, parseDiagnostics := syntax.Parse("application.quill", source)
		if len(parseDiagnostics) != 0 {
			t.Fatal(parseDiagnostics)
		}
		program, diagnostics := checker.Check(file)
		if len(diagnostics) != 0 {
			t.Fatal(diagnostics)
		}
		emissions = append(emissions, emit.Emit(program, "./runtime.mjs"))
		if len(emissions) != 2 {
			tree := program.Bindings[2].Value
			clearApplicationSpans(tree)
			if curriedTree == nil {
				curriedTree = tree
			} else if !reflect.DeepEqual(curriedTree, tree) {
				t.Fatal("whitespace application changed the checked curried tree")
			}
		}
	}
	if emissions[0] != emissions[1] || emissions[0] != emissions[2] {
		t.Fatal("call spelling changed emitted JavaScript")
	}
}

func clearApplicationSpans(expr checker.Expr) {
	expr.Info().Span = syntax.Span{}
	switch e := expr.(type) {
	case *checker.Call:
		clearApplicationSpans(e.Function)
		for _, argument := range e.Arguments {
			clearApplicationSpans(argument)
		}
	case *checker.Binary:
		clearApplicationSpans(e.Left)
		clearApplicationSpans(e.Right)
	}
}
