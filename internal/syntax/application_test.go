package syntax_test

import (
	"testing"

	"quill/internal/syntax"
	"quill/internal/types"
)

func TestParameterListSyntax(t *testing.T) {
	for _, source := range []string{
		"f = (x, y) -> x\n",
		"f : (left: int, right: int) -> int\n",
		"f : (Stop | Go) -> int\n",
		"f = (a, b) -> a\n",
		"f = g (x)\n",
	} {
		t.Run(source, func(t *testing.T) {
			_, diagnostics := syntax.Parse("parameter-list.quill", source)
			if len(diagnostics) != 0 {
				t.Fatal(diagnostics)
			}
		})
	}
}

func TestUnionParameterIsOneParameter(t *testing.T) {
	file, diagnostics := syntax.Parse("union-parameter.quill", "f : (a | b) -> c\n")
	if len(diagnostics) != 0 {
		t.Fatal(diagnostics)
	}
	signature, ok := file.Declarations[0].(*syntax.TypeSig)
	if !ok {
		t.Fatalf("declaration is %T, want a type signature", file.Declarations[0])
	}
	function, ok := signature.Type.(types.Func)
	if !ok {
		t.Fatalf("type is %s, want a function", types.Print(signature.Type))
	}
	if got := len(function.Parameters()); got != 1 {
		t.Fatalf("the union parameter split into %d parameters", got)
	}
}

func TestSpacedCallSuffixHasSameTree(t *testing.T) {
	spaced, diagnostics := syntax.Parse("calls.quill", "result = f (x)\n")
	if len(diagnostics) != 0 {
		t.Fatal(diagnostics)
	}
	adjacent, diagnostics := syntax.Parse("calls.quill", "result = f(x)\n")
	if len(diagnostics) != 0 {
		t.Fatal(diagnostics)
	}
	if describeFile(spaced) != describeFile(adjacent) {
		t.Fatalf("spaced call differs: %s != %s", describeFile(spaced), describeFile(adjacent))
	}
}
