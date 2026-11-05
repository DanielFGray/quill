package checker

import (
	"quill/internal/syntax"
	"strings"
	"testing"
)

func TestPreludeOperatorInstancesStayInImportClosure(t *testing.T) {
	a := parseModule(t, "importer.quill", "import \"quill/prelude\"\nmain = ok(\"str\" / \"\")")
	b := parseModule(t, "unrelated.quill", "main = ok(\"str\" / \"\")")
	_, diagnostics := CheckAll([]*syntax.File{a, b})
	if len(diagnostics) != 1 || diagnostics[0].File != b.Name || !strings.Contains(diagnostics[0].Message, "no implementation for Div<string, string, out>") {
		t.Fatalf("instance escaped its import closure: %v", diagnostics)
	}
}

func TestAmbiguousOperandsListCandidates(t *testing.T) {
	_, diagnostics := checkSource(t, `import "quill/prelude"
type Count = { value: int }
implement Add<Count, Count, int> { add = (a, b) -> a.value + b.value }
empty : Option<int> = Option.map(None, x -> x + x)`)
	if len(diagnostics) != 1 || !strings.Contains(diagnostics[0].Message, "Add<int, int, int>") || !strings.Contains(diagnostics[0].Message, "Add<Count, Count, int>") || !strings.Contains(diagnostics[0].Message, "annotate operand types") {
		t.Fatalf("ambiguous candidates: %v", diagnostics)
	}
}

func TestDependencyRejectsUnifiableButDifferentOutputs(t *testing.T) {
	_, diagnostics := checkSource(t, `type Box<a> = { value: a }
implement Mul<Box<a>, float, a> { mul = (box, s) -> box.value }
implement Mul<Box<a>, float, int> { mul = (box, s) -> 0 }`)
	if len(diagnostics) == 0 || !strings.Contains(diagnostics[0].Message, "functional dependency conflict") {
		t.Fatalf("output narrowed its determining input: %v", diagnostics)
	}
}

func TestRepeatedGenericOperatorHasOneDeterminedOutput(t *testing.T) {
	program, diagnostics := checkSource(t, `pub twice = (a, b) -> let ignored = a * b in a * b`)
	if len(diagnostics) != 0 {
		t.Fatal(diagnostics)
	}
	for _, binding := range program.Bindings {
		if binding.Name == "twice" && len(binding.Dictionaries) != 1 {
			t.Fatalf("repeated operand pair retained different outputs: %v", binding.Dictionaries)
		}
	}
}

func TestDependencyChainImprovesIntermediateArgument(t *testing.T) {
	_, diagnostics := checkSource(t, `protocol Chain<a,b,c> | a -> b | b -> c { chain: a -> { middle: b, value: c } }
implement Chain<int,string,bool> {chain=a->{ middle: "known", value: true }}
main = ok(Chain.chain(1).value)`)
	if len(diagnostics) != 0 {
		t.Fatal(diagnostics)
	}
}

func TestFunctionalDependencyDeclarationRules(t *testing.T) {
	for _, probe := range []struct{ name, source, diagnostic string }{
		{"unknown parameter", `protocol P<a> | missing -> a { p: a -> a }`, "dependency names unknown parameter"},
		{"uncovered output", `type Vec = { x: float }
implement Mul<Vec,float,a> {mul=(v,s)->v}`, "determined output variable must occur"},
		{"output ownership", `type Result = { value: int }
implement Mul<int,float,Result> {mul=(i,f)->Result { value: i }}`, "orphan implementation"},
		{"independent dependencies", `protocol P<a,b,c> | a -> b | c -> b {p:(a,c)->b}
implement P<int,int,string> {p=(a,c)->a}
implement P<int,string,int> {p=(a,c)->"different"}`, "functional dependency conflict"},
	} {
		t.Run(probe.name, func(t *testing.T) {
			_, diagnostics := checkSource(t, probe.source)
			if len(diagnostics) == 0 || !strings.Contains(diagnostics[0].Message, probe.diagnostic) {
				t.Fatalf("want %s, got %v", probe.diagnostic, diagnostics)
			}
		})
	}
}

func TestDeclaredConstraintFixesChainedOperatorOutput(t *testing.T) {
	const prelude = `import "quill/prelude"
`
	_, diagnostics := checkSource(t, prelude+`chained : (Add<a, a, a>, Sub<a, a, a>) => (n: a, m: a) -> a
chained = (n, m) -> (n + m) - m`)
	if len(diagnostics) != 0 {
		t.Fatalf("declared Add<a, a, a> left the inner output open: %v", diagnostics)
	}
	_, diagnostics = checkSource(t, prelude+`chained : Sub<a, a, a> => (n: a, m: a) -> a
chained = (n, m) -> (n + m) - m`)
	if len(diagnostics) == 0 || !strings.Contains(diagnostics[0].Message, "ambiguous Add<a,a,?>") {
		t.Fatalf("no declared constraint fixes the output: %v", diagnostics)
	}
}
