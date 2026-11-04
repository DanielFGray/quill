package syntax_test

import (
	"reflect"
	"testing"

	"quill/internal/syntax"
	"quill/internal/types"
)

func TestFunctionalDependencyHeader(t *testing.T) {
	file, diagnostics := syntax.Parse("fundep.quill", `protocol Relation<a, b, c, d, e> | a -> b | c, d -> e requires Witness<a> { relate: (a, b, c, d) -> e }`)
	if len(diagnostics) != 0 {
		t.Fatal(diagnostics)
	}
	protocol := file.Declarations[0].(*syntax.ProtocolDecl)
	if len(protocol.Fundeps) != 2 || !reflect.DeepEqual(protocol.Fundeps[0].Determining, []string{protocol.Params[0].Name}) || !reflect.DeepEqual(protocol.Fundeps[0].Determined, []string{protocol.Params[1].Name}) || !reflect.DeepEqual(protocol.Fundeps[1].Determining, []string{protocol.Params[2].Name, protocol.Params[3].Name}) || !reflect.DeepEqual(protocol.Fundeps[1].Determined, []string{protocol.Params[4].Name}) || len(protocol.Requires) != 1 {
		t.Fatalf("dependency header lost its boundaries: %#v", protocol)
	}
	// Parameter membership belongs to the checker.
	if _, diagnostics := syntax.Parse("unknown-fundep.quill", `protocol P<a> | missing -> a { p: a -> a }`); len(diagnostics) != 0 {
		t.Fatal(diagnostics)
	}
}

func TestProtocolSyntaxRetainsDeclarationsAndConstraints(t *testing.T) {
	source := `protocol Functor<f> requires Witness<f> { map: (a -> b) -> f<a> -> f<b>, fold: (a -> b) -> f<a> -> b }
protocol Traversable<t> { traverse: Applicative<g> => (a -> g<b>) -> t<a> -> g<t<b>> }
protocol Monad<m> requires Functor<m> { pure: a -> m<a>, flatMap: (a -> m<b>) -> m<a> -> m<b> }
protocol Foldable<f> { fold: ((b, a) -> b) -> b -> f<a> -> b }
implement Functor<Array> { map = (f, xs) -> xs }
implement Functor<Option> { map = (f, xs) -> xs }
implement Functor<Map<string>> { map = (f, xs) -> xs }
implement Functor<Map<k, k>> { map = (f, xs) -> xs }
implement Monad<Array> { pure = x -> x, flatMap = (f, xs) -> xs }
implement Foldable<Array> { fold = (f, z, xs) -> z }
single : Foldable<f> => f<int> -> int
multiple : (Functor<f>, Foldable<f>) => f<int> -> int
inline: Foldable<f> => f<int> = xs -> xs
grouped : (a -> b) -> int
qualified = Functor.map(f, xs)`
	file, diagnostics := syntax.Parse("protocol.quill", source)
	if len(diagnostics) != 0 {
		t.Fatalf("parse diagnostics: %v", diagnostics)
	}
	if len(file.Declarations) != 15 {
		t.Fatalf("got %d declarations, want 15", len(file.Declarations))
	}
	protocol, ok := file.Declarations[0].(*syntax.ProtocolDecl)
	if !ok || protocol.Name != "Functor" || len(protocol.Params) != 1 || protocol.Params[0].Name == "" || len(protocol.Methods) != 2 || protocol.Span.End.Offset <= protocol.Span.Start.Offset {
		t.Fatalf("protocol declaration = %#v", file.Declarations[0])
	}
	parameter := protocol.Params[0]
	required, ok := protocol.Requires[0].Args[0].(types.Var)
	if !ok || required != parameter {
		t.Fatalf("requirement parameter = %#v, want declaration variable %#v", protocol.Requires[0].Args[0], parameter)
	}
	for _, methodIndex := range []int{0, 1} {
		methodType := protocol.Methods[methodIndex].Type.(types.Func)
		methodArgument := methodType.Result().(types.Func).Parameters()[0].(types.ApplyVar)
		if methodArgument.Head != parameter {
			t.Errorf("method %s uses %#v, want declaration variable %#v", protocol.Methods[methodIndex].Name, methodArgument.Head, parameter)
		}
	}
	traversable, ok := file.Declarations[1].(*syntax.ProtocolDecl)
	if !ok || traversable.Name != "Traversable" || len(traversable.Methods) != 1 || len(traversable.Methods[0].Constraints) != 1 || traversable.Methods[0].Constraints[0].Protocol != "Applicative" {
		t.Fatalf("constrained protocol method = %#v", file.Declarations[1])
	}
	monad, ok := file.Declarations[2].(*syntax.ProtocolDecl)
	if !ok || monad.Name != "Monad" || len(monad.Requires) != 1 || monad.Requires[0].Protocol != "Functor" || len(monad.Methods) != 2 {
		t.Fatalf("required protocol declaration = %#v", file.Declarations[2])
	}
	foldable, ok := file.Declarations[3].(*syntax.ProtocolDecl)
	if !ok || foldable.Name != "Foldable" || len(foldable.Methods) != 1 {
		t.Fatalf("Foldable protocol declaration = %#v", file.Declarations[3])
	}
	impl, ok := file.Declarations[4].(*syntax.ImplementDecl)
	if !ok || impl.Protocol != "Functor" || len(impl.Args) != 1 || len(impl.Methods) != 1 || impl.Span.End.Offset <= impl.Span.Start.Offset {
		t.Fatalf("implementation declaration = %#v", file.Declarations[1])
	}
	if got, ok := impl.Args[0].(types.Apply); !ok || got.Con.Name != "Array" {
		t.Fatalf("Array implementation argument = %#v", impl.Args[0])
	}
	mapImpl, ok := file.Declarations[6].(*syntax.ImplementDecl)
	if !ok || mapImpl.Protocol != "Functor" || len(mapImpl.Args) != 1 {
		t.Fatalf("partially applied Map implementation = %#v", file.Declarations[6])
	}
	if got, ok := mapImpl.Args[0].(types.Apply); !ok || got.Con.Name != "Map" || len(got.Args) != 1 {
		t.Fatalf("partially applied constructor argument = %#v", mapImpl.Args[0])
	}
	variableImpl := file.Declarations[7].(*syntax.ImplementDecl)
	mapType := variableImpl.Args[0].(types.Apply)
	first, firstOK := mapType.Args[0].(types.Var)
	second, secondOK := mapType.Args[1].(types.Var)
	if !firstOK || !secondOK || first != second {
		t.Fatalf("implementation type argument did not reuse its variable: %#v", mapType.Args)
	}
	single := file.Declarations[10].(*syntax.TypeSig)
	if len(single.Constraints) != 1 || single.Constraints[0].Protocol != "Foldable" || single.Constraints[0].Span.End.Offset <= single.Constraints[0].Span.Start.Offset {
		t.Fatalf("single constraint = %#v", single.Constraints)
	}
	multiple := file.Declarations[11].(*syntax.TypeSig)
	if len(multiple.Constraints) != 2 || multiple.Constraints[0].Protocol != "Functor" || multiple.Constraints[1].Protocol != "Foldable" {
		t.Fatalf("multiple constraints = %#v", multiple.Constraints)
	}
	inline := file.Declarations[12].(*syntax.ValueDecl)
	if len(inline.Constraints) != 1 || inline.Constraints[0].Protocol != "Foldable" {
		t.Fatalf("inline annotation constraints = %#v", inline.Constraints)
	}
	grouped := file.Declarations[13].(*syntax.TypeSig)
	if len(grouped.Constraints) != 0 {
		t.Fatalf("grouped function type became a constraint: %#v", grouped.Constraints)
	}
	qualified := file.Declarations[14].(*syntax.ValueDecl)
	callExpr, ok := qualified.Body.(*syntax.Call)
	if !ok {
		t.Fatalf("qualified method call = %#v", qualified.Body)
	}
	if selectExpr, ok := callExpr.Function.(*syntax.Select); !ok || selectExpr.Field != "map" {
		t.Fatalf("qualified method access = %#v", qualified.Body)
	}
	for _, sample := range []struct {
		source string
		valid  func(*syntax.File) bool
	}{
		{`service io: { fetch: unit -> int } default ioLayer`, func(f *syntax.File) bool { return f.Declarations[0].(*syntax.ServiceDecl).Default == "ioLayer" }},
		{`main: Foldable<f> => int = 1`, func(f *syntax.File) bool { return len(f.Declarations[0].(*syntax.MainDecl).Constraints) == 1 }},
		{`let rec value: Foldable<f> => int = 1`, func(f *syntax.File) bool { return len(f.Declarations[0].(*syntax.RecDecl).Constraints) == 1 }},
	} {
		parsed, diagnostics := syntax.Parse("annotation.quill", sample.source)
		if len(diagnostics) != 0 || !sample.valid(parsed) {
			t.Errorf("annotation did not retain constraints for %q: %v", sample.source, diagnostics)
		}
	}
	if _, diagnostics := syntax.Parse("field.quill", `type Box = Box{value: Foldable<f> => int}`); len(diagnostics) == 0 {
		t.Fatal("record field parsed a signature-only constraint prefix")
	}
}

func TestImplementationContextSyntaxSharesHeadVariablesAndDefersRules(t *testing.T) {
	file, diagnostics := syntax.Parse("context.quill", `implement Eq<a>, Show<b> => Show<Result<a, b>> { show = value -> value }`)
	if len(diagnostics) != 0 {
		t.Fatal(diagnostics)
	}
	declaration := file.Declarations[0].(*syntax.ImplementDecl)
	head := declaration.Args[0].(types.Apply)
	if len(declaration.Context) != 2 || declaration.Context[0].Protocol != "Eq" || declaration.Context[1].Protocol != "Show" {
		t.Fatalf("context = %#v", declaration.Context)
	}
	for i, predicate := range declaration.Context {
		if !types.Equal(predicate.Args[0], head.Args[i]) || predicate.Span.End.Offset <= predicate.Span.Start.Offset {
			t.Fatalf("context/head variables or span differ: %#v", declaration)
		}
	}
	for _, source := range []string{
		`implement Eq<Option<a>> => Eq<Option<a>> { eq = (x, y) -> x }`,
		`implement Missing<b> => Eq<Option<a>> { eq = (x, y) -> x }`,
	} {
		if _, diagnostics := syntax.Parse("invalid-context.quill", source); len(diagnostics) != 0 {
			t.Fatalf("checker rule was enforced by parser: %v", diagnostics)
		}
	}
}

func TestProtocolFactsStayOutOfTheMethods(t *testing.T) {
	file, diagnostics := syntax.Parse("facts.quill", `protocol Div<a, b, out> | a, b -> out {
  quot: (x: a, y: b) -> out requires divisible(x, y),
  fact divisible(x: a, y: b),
  fact: a -> a
}
implement Div<float, float, float> {
  fact divisible(x, y) = true,
  fact = x -> x,
  quot = (x, y) -> x
}`)
	if len(diagnostics) != 0 {
		t.Fatal(diagnostics)
	}
	protocol := file.Declarations[0].(*syntax.ProtocolDecl)
	if len(protocol.Facts) != 1 || protocol.Facts[0].Name != "divisible" || !reflect.DeepEqual(protocol.Facts[0].Params, []string{"x", "y"}) || len(protocol.Facts[0].Types) != 2 {
		t.Fatalf("protocol fact lost: %#v", protocol.Facts)
	}
	if len(protocol.Methods) != 2 || protocol.Methods[0].Name != "quot" || protocol.Methods[1].Name != "fact" {
		t.Fatalf("a method named fact must stay a method: %#v", protocol.Methods)
	}
	function, ok := protocol.Methods[0].Type.(types.Func)
	if !ok || function.Precondition() == nil {
		t.Fatalf("the method lost its requires: %#v", protocol.Methods[0].Type)
	}
	implementation := file.Declarations[1].(*syntax.ImplementDecl)
	if len(implementation.Facts) != 1 || implementation.Facts[0].Name != "divisible" || len(implementation.Methods) != 2 {
		t.Fatalf("implementation fact lost: %#v", implementation)
	}
}
