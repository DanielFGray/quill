package checker

import (
	"path/filepath"
	"quill/internal/syntax"
	"quill/internal/types"
	"strings"
	"testing"
)

const contextEquality = `import "quill/prelude"
protocol Eq<a> { eq: (a, a) -> bool }
implement Eq<int> { eq = (x, y) -> x == y }
implement Eq<a> => Eq<Option<a>> { eq = (x, y) -> 0 == 0 }
`

func TestContextReductionAndDeclaredNonReducedSignature(t *testing.T) {
	file := parseModule(t, "reduction.quill", contextEquality+`compare : Eq<Option<a>> => (a, a) -> bool = (x, y) -> Eq.eq(x, y)
wrapped = (x, y) -> Eq.eq(Some { value: x }, Some { value: y })`)
	program, diagnostics := Check(file)
	if len(diagnostics) != 0 {
		t.Fatal(diagnostics)
	}
	for _, binding := range program.Bindings {
		// An imported constructor is a binding too, and it carries no dictionaries of its own.
		if binding.Imported {
			continue
		}
		if len(binding.Dictionaries) != 1 || binding.Dictionaries[0].Protocol != "Eq" {
			t.Fatalf("constraints = %#v", binding.Dictionaries)
		}
		if _, ok := binding.Dictionaries[0].Args[0].(types.Var); !ok {
			t.Fatalf("constraint did not reduce: %#v", binding.Dictionaries)
		}
	}
	use := program.Bindings[0].Value.(*Lambda).Body.(*Call).Function
	if source, ok := use.Info().Dictionaries[0].(ParameterDictionary); !ok || source.Index != 0 {
		t.Fatalf("declared reduced dictionary = %#v", use.Info().Dictionaries)
	}
}

func TestImplementationContextIsMethodDictionaryParameter(t *testing.T) {
	file := parseModule(t, "body-context.quill", `protocol Eq<a> { eq: (a, a) -> bool }
type Box<a> = | MkBox { value: a }
implement Eq<a> => Eq<Box<a>> { eq = (x, y) -> Eq.eq(x.value, y.value) }`)
	program, diagnostics := Check(file)
	if len(diagnostics) != 0 {
		t.Fatal(diagnostics)
	}
	implementation := program.Implementations[0]
	if len(implementation.Context) != 1 {
		t.Fatalf("implementation context = %#v", implementation)
	}
	method := implementation.Methods[0]
	use := method.Value.(*Lambda).Body.(*Call).Function
	source, ok := use.Info().Dictionaries[0].(ParameterDictionary)
	if !ok || source.Index != 0 {
		t.Fatalf("method context source = %#v", use.Info().Dictionaries)
	}
}

func TestImplementationContextsCrossModulesAndApplyRecursively(t *testing.T) {
	lib := parseModule(t, "lib.quill", `import "quill/prelude"
pub protocol Eq<a> { eq: (a, a) -> bool }
implement Eq<int> { eq = (x, y) -> x == y }
implement Eq<a> => Eq<Option<a>> { eq = (x, y) -> 0 == 0 }`)
	app := parseModule(t, "app.quill", `import "quill/prelude"
import "lib.quill" { Eq }
nested = Eq.eq(Some { value: Some { value: 1 } }, Some { value: Some { value: 2 } })`)
	programs, diagnostics := CheckAll([]*syntax.File{lib, app})
	if len(diagnostics) != 0 {
		t.Fatal(diagnostics)
	}
	use := programs["app.quill"].Bindings[0].Value.(*Call).Function
	outer, ok := use.Info().Dictionaries[0].(AppliedImplementationDictionary)
	if !ok || outer.Key != (ImplementationKey{Protocol: DeclarationID{Module: "lib.quill", Name: "Eq"}, Constructor: PreludeOptionDeclID}) || len(outer.Arguments) != 1 {
		t.Fatalf("outer = %#v", use.Info().Dictionaries)
	}
	inner, ok := outer.Arguments[0].(AppliedImplementationDictionary)
	if !ok || inner.Key != (ImplementationKey{Protocol: DeclarationID{Module: "lib.quill", Name: "Eq"}, Constructor: PreludeOptionDeclID}) || len(inner.Arguments) != 1 {
		t.Fatalf("inner = %#v", outer.Arguments)
	}
	leaf, ok := inner.Arguments[0].(ImplementationDictionary)
	if !ok || leaf.Key != (ImplementationKey{Protocol: DeclarationID{Module: "lib.quill", Name: "Eq"}, Constructor: DeclarationID{Module: coreModule, Name: "int"}}) {
		t.Fatalf("leaf = %#v", inner.Arguments)
	}
}

func TestSuperclassContextEntailedThroughProjection(t *testing.T) {
	// Rank stands in for a user protocol that requires Eq; core already binds Ord.
	file := parseModule(t, "superclass-context.quill", `import "quill/prelude"
protocol Eq<a> { eq: (a, a) -> bool }
protocol Rank<a> requires Eq<a> { less: (a, a) -> bool }
implement Eq<a> => Eq<Option<a>> { eq = (x, y) -> 0 == 0 }
implement Rank<a> => Rank<Option<a>> { less = (x, y) -> match x {
None -> 0 == 0,
Some { value: left } -> match y { None -> 0 == 1, Some { value: right } -> Eq.eq(left, right) }
} }`)
	program, diagnostics := Check(file)
	if len(diagnostics) != 0 {
		t.Fatal(diagnostics)
	}
	method := program.Implementations[1].Methods[0]
	use := method.Value.(*Lambda).Body.(*Match).Arms[1].Body.(*Match).Arms[1].Body.(*Call).Function
	projection, ok := use.Info().Dictionaries[0].(ProjectionDictionary)
	if !ok || projection.Index != 0 || len(projection.Path) != 1 || projection.Path[0] != (DeclarationID{Module: "superclass-context.quill", Name: "Eq"}) {
		t.Fatalf("projection = %#v", use.Info().Dictionaries)
	}
	superclass, ok := program.Implementations[1].Superclasses[0].(AppliedImplementationDictionary)
	if !ok || superclass.Key != (ImplementationKey{Protocol: DeclarationID{Module: "superclass-context.quill", Name: "Eq"}, Constructor: PreludeOptionDeclID}) || len(superclass.Arguments) != 1 {
		t.Fatalf("superclass applied dictionary = %#v", program.Implementations[1].Superclasses)
	}
	if projection, ok := superclass.Arguments[0].(ProjectionDictionary); !ok || projection.Index != 0 || len(projection.Path) != 1 || projection.Path[0] != (DeclarationID{Module: "superclass-context.quill", Name: "Eq"}) {
		t.Fatalf("superclass context argument = %#v", superclass.Arguments)
	}
}

func TestImplementationContextRegressionsHaveOneFault(t *testing.T) {
	paths, err := filepath.Glob("../../regress/protocol-context-*.quill")
	if err != nil || len(paths) != 6 {
		t.Fatalf("context regressions: %v, paths=%v", err, paths)
	}
	for _, path := range paths {
		t.Run(filepath.Base(path), func(t *testing.T) {
			declaration, err := syntax.LoadRegressFile(path)
			if err != nil {
				t.Fatal(err)
			}
			file, parseErrors := syntax.Parse(path, declaration.Source)
			if len(parseErrors) != 0 {
				t.Fatal(parseErrors)
			}
			_, diagnostics := Check(file)
			if declaration.Outcome == syntax.RegressAccepted {
				if len(diagnostics) != 0 {
					t.Fatal(diagnostics)
				}
				return
			}
			if len(diagnostics) != 1 || !strings.Contains(diagnostics[0].Message, declaration.Diagnostic) {
				t.Fatalf("want one %q diagnostic, got %v", declaration.Diagnostic, diagnostics)
			}
		})
	}
}

func TestAmbiguityCheckedAfterContextReduction(t *testing.T) {
	file := parseModule(t, "ambiguous-context.quill", `import "quill/prelude"
protocol Inspect<a> { inspect: a -> int }
implement Inspect<a> => Inspect<Option<a>> { inspect = x -> 0 }
ambiguous = ignored -> Inspect.inspect(None)`)
	_, diagnostics := Check(file)
	found := false
	for _, diagnostic := range diagnostics {
		found = found || strings.Contains(diagnostic.Message, "ambiguous constraint Inspect<")
	}
	if !found {
		t.Fatalf("no reduced ambiguity: %v", diagnostics)
	}
}
