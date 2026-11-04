package checker

import (
	"strings"
	"testing"

	"quill/internal/syntax"
)

func TestProtocolDeclarationAndImplementationValidation(t *testing.T) {
	tests := []struct {
		name, source, diagnostic string
	}{
		{
			name:       "duplicate method",
			source:     `protocol Mappable<f> { map: ((a -> b), f<a>) -> f<b>, map: a -> f<a> }`,
			diagnostic: "duplicate method",
		},
		{
			name:       "method omits parameter",
			source:     `protocol Identity<f> { id: a -> a }`,
			diagnostic: "does not mention parameter",
		},
		{
			name:       "unknown superclass",
			source:     `protocol Chainable<m> requires Missing<m> { pure: a -> m<a> }`,
			diagnostic: "unknown protocol",
		},
		{
			name:       "superclass cycle",
			source:     "protocol A<f> requires B<f> { a: f<x> -> f<x> }\nprotocol B<f> requires A<f> { b: f<x> -> f<x> }",
			diagnostic: "cyclic requires",
		},
		{
			name:       "missing implementation method",
			source:     "import \"quill/prelude\"\nprotocol Mappable<f> { map: ((a -> b), f<a>) -> f<b> }\nimplement Mappable<Option> {}",
			diagnostic: "missing implementation method",
		},
		{
			name:       "extra implementation method",
			source:     "import \"quill/prelude\"\nprotocol Mappable<f> { map: ((a -> b), f<a>) -> f<b> }\nimplement Mappable<Option> { nope = x -> x }",
			diagnostic: "extra implementation method",
		},
		{
			name: "duplicate implementation",
			source: `protocol Eq<a> { eq: (a, a) -> bool }
implement Eq<int> { eq = (x, y) -> x == y }
implement Eq<int> { eq = (x, y) -> x == y }`,
			diagnostic: "duplicate implementation",
		},
		{
			name: "implementation kind mismatch",
			source: `import "quill/prelude"
protocol Eq<a> { eq: (a, a) -> bool }
implement Eq<Option> { eq = (x, y) -> x == y }`,
			diagnostic: "implementation head kind mismatch",
		},
		{
			name: "capability implementation rejected",
			source: `protocol P<f> { use: f<a> -> f<a> }
implement P<{ read: int }> { use = x -> x }`,
			diagnostic: "implementation over a capability or row is forbidden",
		},
		{
			name: "missing superclass implementation",
			source: `protocol Mappable<f> { map: ((a -> b), f<a>) -> f<b> }
protocol Chainable<m> requires Mappable<m> { flatMap: ((a -> m<b>), m<a>) -> m<b> }
type Box<a> = MkBox{ value: a }
implement Chainable<Box> { flatMap = (f, xs) -> xs }`,
			diagnostic: "missing superclass implementation Mappable",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			file, parseDiagnostics := syntax.Parse("protocol-test.quill", test.source)
			if len(parseDiagnostics) != 0 {
				t.Fatalf("parse diagnostics: %v", parseDiagnostics)
			}
			_, diagnostics := Check(file)
			for _, diagnostic := range diagnostics {
				if strings.Contains(diagnostic.Message, test.diagnostic) {
					return
				}
			}
			t.Fatalf("missing diagnostic %q in %v", test.diagnostic, diagnostics)
		})
	}
}

func TestQualifiedMethodInfersConstraintOnFunctionBinding(t *testing.T) {
	source := `import "quill/prelude"
protocol Mappable<f> { map: ((a -> b), f<a>) -> f<b> }
implement Mappable<Option> { map = (f, xs) -> xs }
id = x -> x
mapped = x -> Mappable.map(id, x)
forwarded = xs -> mapped(xs)`
	file, parseDiagnostics := syntax.Parse("protocol-inference.quill", source)
	if len(parseDiagnostics) != 0 {
		t.Fatalf("parse diagnostics: %v", parseDiagnostics)
	}
	program, diagnostics := Check(file)
	if len(diagnostics) != 0 {
		t.Fatalf("check diagnostics: %v", diagnostics)
	}
	found := map[string]bool{}
	for _, binding := range program.Bindings {
		if binding.Name == "mapped" || binding.Name == "forwarded" {
			if len(binding.Dictionaries) != 1 || binding.Dictionaries[0].Protocol != "Mappable" {
				t.Fatalf("mapped constraints = %#v", binding.Dictionaries)
			}
			found[binding.Name] = true
			if binding.Name == "mapped" {
				use := findProtocolUse(binding.Value, true)
				if use == nil || len(use.Info().Dictionaries) != 1 {
					t.Fatalf("mapped method elaboration = %#v", use)
				}
				source, ok := use.Info().Dictionaries[0].(ParameterDictionary)
				if !ok || source.Index != 0 {
					t.Fatalf("mapped method dictionary = %#v, want parameter 0", use.Info().Dictionaries[0])
				}
			}
			if binding.Name == "forwarded" {
				use := findProtocolUse(binding.Value, false)
				if use == nil || len(use.Info().Dictionaries) != 1 {
					t.Fatalf("forwarded name elaboration = %#v", use)
				}
				if source, ok := use.Info().Dictionaries[0].(ParameterDictionary); !ok || source.Index != 0 {
					t.Fatalf("forwarded name dictionary = %#v, want parameter 0", use.Info().Dictionaries[0])
				}
			}
		}
	}
	if !found["mapped"] || !found["forwarded"] {
		t.Fatalf("missing checked constrained bindings: %#v", found)
	}
}

func TestImplementationMethodGetsDictionaryForConstrainedAlias(t *testing.T) {
	source := `protocol Mappable<f> { map: (a -> b, f<a>) -> f<b> }
map : (Mappable<f>) => (a -> b, f<a>) -> f<b> = Mappable.map
type Tree<a> = Tip { value: a } | Fork { left: Tree<a>, right: Tree<a> }
implement Mappable<Tree> {
  map = (f, tree) -> match tree {
    Tip { value: value } -> Tip { value: f(value) },
    Fork { left: left, right: right } -> Fork { left: map(f, left), right: map(f, right) }
  }
}`
	file, parseDiagnostics := syntax.Parse("protocol-instance-alias.quill", source)
	if len(parseDiagnostics) != 0 {
		t.Fatalf("parse diagnostics: %v", parseDiagnostics)
	}
	program, diagnostics := Check(file)
	if len(diagnostics) != 0 {
		t.Fatalf("check diagnostics: %v", diagnostics)
	}
	if len(program.Implementations) != 1 || len(program.Implementations[0].Methods) != 1 {
		t.Fatalf("checked implementations = %#v", program.Implementations)
	}
	use := findProtocolUse(program.Implementations[0].Methods[0].Value, false)
	if use == nil || len(use.Info().Dictionaries) != 1 {
		t.Fatalf("bare alias dictionary = %#v, want one resolved dictionary", use)
	}
	if dictionary, ok := use.Info().Dictionaries[0].(ImplementationDictionary); !ok || dictionary.Key != (NewImplementationKey(DeclarationID{Module: "protocol-instance-alias.quill", Name: "Mappable"}, DeclarationID{Module: "protocol-instance-alias.quill", Name: "Tree"})) {
		t.Fatalf("bare alias dictionary = %#v, want Mappable/Tree implementation", use.Info().Dictionaries[0])
	}
}

func TestProtocolConstraintRules(t *testing.T) {
	tests := []struct {
		name, source, diagnostic string
	}{
		{
			name: "superclass entails method requirement",
			source: `protocol Mappable<f> { map: ((a -> b), f<a>) -> f<b> }
protocol Chainable<m> requires Mappable<m> { flatMap: ((a -> m<b>), m<a>) -> m<b> }
id = x -> x
mapped : Chainable<m> => m<int> -> m<int> = xs -> Mappable.map(id, xs)`,
		},
		{
			name: "signature missing inferred constraint",
			source: `protocol Mappable<f> { map: ((a -> b), f<a>) -> f<b> }
id = x -> x
bad : f<int> -> f<int> = xs -> Mappable.map(id, xs)`,
			diagnostic: "missing constraint Mappable",
		},
		{
			name: "unresolved value binding",
			source: `protocol Mappable<f> { map: ((a -> b), f<a>) -> f<b> }
value = Mappable.map`,
			diagnostic: "value binding has unresolved constraint",
		},
		{
			name:       "unknown written protocol",
			source:     `value : Missing<a> => a -> a = x -> x`,
			diagnostic: "unknown protocol",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			file, parseDiagnostics := syntax.Parse("protocol-rules.quill", test.source)
			if len(parseDiagnostics) != 0 {
				t.Fatalf("parse diagnostics: %v", parseDiagnostics)
			}
			_, diagnostics := Check(file)
			if test.diagnostic == "" {
				if len(diagnostics) != 0 {
					t.Fatalf("unexpected diagnostics: %v", diagnostics)
				}
				return
			}
			for _, diagnostic := range diagnostics {
				if strings.Contains(diagnostic.Message, test.diagnostic) {
					return
				}
			}
			t.Fatalf("missing diagnostic %q in %v", test.diagnostic, diagnostics)
		})
	}
}

func TestProtocolFaultsReportOnceAndSkipInvalidImplementationBodies(t *testing.T) {
	tests := []struct {
		name, source, diagnostic string
	}{
		{
			name: "missing concrete implementation",
			source: `protocol Eq<a> { eq: (a, a) -> bool }
implement Eq<int> { eq = (x, y) -> x == y }
same = x -> Eq.eq(x, x)
n = same("s")`,
			diagnostic: "no implementation for Eq<string>",
		},
		{
			name: "wrong implementation kind",
			source: `protocol P<f> { use: f<int> -> int }
implement P<int> { use = x -> 1 }`,
			diagnostic: "implementation head kind mismatch",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			file, parseDiagnostics := syntax.Parse("protocol-single-fault.quill", test.source)
			if len(parseDiagnostics) != 0 {
				t.Fatalf("parse diagnostics: %v", parseDiagnostics)
			}
			_, diagnostics := Check(file)
			matches := 0
			for _, diagnostic := range diagnostics {
				if strings.Contains(diagnostic.Message, test.diagnostic) {
					matches++
				}
				if strings.Contains(diagnostic.Message, "no dictionary source") {
					t.Fatalf("elaboration repeated a resolver failure: %v", diagnostics)
				}
				if test.name == "wrong implementation kind" && strings.Contains(diagnostic.Message, "do not unify") {
					t.Fatalf("invalid implementation body was checked: %v", diagnostics)
				}
			}
			if matches != 1 || len(diagnostics) != 1 {
				t.Fatalf("want exactly one %q diagnostic, got %v", test.diagnostic, diagnostics)
			}
		})
	}
}

func TestSuperclassElaboratesToProjectionOfConstraintParameter(t *testing.T) {
	source := `protocol Mappable<f> { map: ((a -> b), f<a>) -> f<b> }
protocol Chainable<m> requires Mappable<m> { flatMap: ((a -> m<b>), m<a>) -> m<b> }
id = x -> x
mapped : Chainable<m> => m<int> -> m<int> = xs -> Mappable.map(id, xs)`
	file, parseDiagnostics := syntax.Parse("protocol-projection.quill", source)
	if len(parseDiagnostics) != 0 {
		t.Fatalf("parse diagnostics: %v", parseDiagnostics)
	}
	program, diagnostics := Check(file)
	if len(diagnostics) != 0 {
		t.Fatalf("check diagnostics: %v", diagnostics)
	}
	for _, binding := range program.Bindings {
		if binding.Name != "mapped" {
			continue
		}
		use := findProtocolUse(binding.Value, true)
		if use == nil || len(use.Info().Dictionaries) != 1 {
			t.Fatalf("superclass use elaboration = %#v", use)
		}
		projection, ok := use.Info().Dictionaries[0].(ProjectionDictionary)
		if !ok || projection.Index != 0 || len(projection.Path) != 1 || projection.Path[0] != (DeclarationID{Module: "protocol-projection.quill", Name: "Mappable"}) {
			t.Fatalf("superclass dictionary = %#v", use.Info().Dictionaries[0])
		}
		return
	}
	t.Fatal("mapped binding not checked")
}

func TestConcreteQualifiedUseResolvesItsImplementation(t *testing.T) {
	source := `protocol Mappable<f> { map: ((a -> b), f<a>) -> f<b> }
type Box<a> = MkBox{ value: a }
implement Mappable<Box> { map = (f, xs) -> xs }
id = x -> x
result = Mappable.map(id, MkBox{value: 1})`
	file, parseDiagnostics := syntax.Parse("protocol-concrete.quill", source)
	if len(parseDiagnostics) != 0 {
		t.Fatalf("parse diagnostics: %v", parseDiagnostics)
	}
	program, diagnostics := Check(file)
	if len(diagnostics) != 0 {
		t.Fatalf("check diagnostics: %v", diagnostics)
	}
	for _, binding := range program.Bindings {
		if binding.Name == "result" {
			if len(binding.Dictionaries) != 0 {
				t.Fatalf("concrete use retained constraints: %#v", binding.Dictionaries)
			}
			use := findProtocolUse(binding.Value, true)
			if use == nil || len(use.Info().Dictionaries) != 1 {
				t.Fatalf("concrete method elaboration = %#v", use)
			}
			if source, ok := use.Info().Dictionaries[0].(ImplementationDictionary); !ok || source.Key != (NewImplementationKey(DeclarationID{Module: "protocol-concrete.quill", Name: "Mappable"}, DeclarationID{Module: "protocol-concrete.quill", Name: "Box"})) {
				t.Fatalf("concrete method dictionary = %#v", use.Info().Dictionaries[0])
			}
			return
		}
	}
	t.Fatal("result binding not checked")
}

func findProtocolUse(expression Expr, method bool) Expr {
	if expression == nil {
		return nil
	}
	if _, ok := expression.(*Select); ok == method {
		if use, ok := expression.(*Select); ok && use.Protocol == "Mappable" {
			return use
		}
	}
	if _, ok := expression.(*Name); ok && !method {
		if len(expression.Info().Predicates) > 0 {
			return expression
		}
	}
	switch expression := expression.(type) {
	case *Lambda:
		return findProtocolUse(expression.Body, method)
	case *Call:
		if found := findProtocolUse(expression.Function, method); found != nil {
			return found
		}
		for _, argument := range expression.Arguments {
			if found := findProtocolUse(argument, method); found != nil {
				return found
			}
		}
	case *Construct:
		for _, field := range expression.Fields {
			if found := findProtocolUse(field.Value, method); found != nil {
				return found
			}
		}
	case *Select:
		return findProtocolUse(expression.Value, method)
	case *Unary:
		return findProtocolUse(expression.Operand, method)
	case *Binary:
		if found := findProtocolUse(expression.Left, method); found != nil {
			return found
		}
		return findProtocolUse(expression.Right, method)
	case *Match:
		if found := findProtocolUse(expression.Value, method); found != nil {
			return found
		}
		for _, arm := range expression.Arms {
			if found := findProtocolUse(arm.Body, method); found != nil {
				return found
			}
		}
	case *Do:
		for _, step := range expression.Steps {
			if found := findProtocolUse(step.Value, method); found != nil {
				return found
			}
		}
	case *Provide:
		if found := findProtocolUse(expression.LayersExpr, method); found != nil {
			return found
		}
		return findProtocolUse(expression.Body, method)
	}
	return nil
}
