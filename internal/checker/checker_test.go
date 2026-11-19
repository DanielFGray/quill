package checker

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"quill/internal/decider"
	"quill/internal/syntax"
	"quill/internal/types"
)

func TestPureCallDoesNotUseShadowedGlobalType(t *testing.T) {
	callee := &syntax.Name{Text: "f"}
	checker := testChecker(map[string]types.Type{"f": types.Function([]types.Type{types.Int}, types.Int)})
	checker.bindings = decider.Bindings{callee: 1}
	if checker.pureCall(&syntax.Call{Function: callee}) {
		t.Fatal("a local binding must not use the global function's purity")
	}
}

// The shipped examples define the checker boundary: nine fragments/programs
// must infer successfully, while each intentionally invalid example has its
// own named semantic diagnostic.
func TestExampleCorpus(t *testing.T) {
	files, err := filepath.Glob("../../testdata/*.quill")
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range files {
		t.Run(filepath.Base(path), func(t *testing.T) {
			source, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			parsed, parseErrors := syntax.Parse(path, string(source))
			if len(parseErrors) > 0 {
				t.Fatalf("parse errors: %v", parseErrors)
			}
			program, diagnostics := Check(parsed)
			base := filepath.Base(path)
			if base == "g-rejected.quill" {
				if !hasDiagnostic(diagnostics, "main", "S4") {
					t.Fatalf("expected main boundary diagnostic, got %v", diagnostics)
				}
				return
			}
			if base == "h-non-exhaustive-match.quill" {
				if !hasDiagnostic(diagnostics, "Rect", "non-exhaustive") {
					t.Fatalf("expected missing Rect diagnostic, got %v", diagnostics)
				}
				return
			}
			if len(diagnostics) > 0 {
				t.Fatalf("unexpected diagnostics: %v", diagnostics)
			}
			if base == "c-service-call.quill" {
				for _, binding := range program.Bindings {
					if binding.Name != "measure" {
						continue
					}
					function := binding.Type.(types.Func)
					requirements, errors, value, ok := types.EffectParts(function.Result())
					if !ok || !types.Equal(errors, types.RowEmpty{}) || !types.Equal(value, types.Int) {
						t.Fatalf("measure must still return an infallible int effect: %s", types.Print(binding.Type))
					}
					record, ok := requirements.(types.RecordType)
					if !ok || !RowHasLabel(record, "file") || !RowHasLabel(record, "stat") {
						t.Fatalf("measure lost its file/stat requirement record: %s", types.Print(requirements))
					}
					members, _ := flattenRecordType(record.Row().(types.RowExtend))
					if len(members) != 2 {
						t.Fatalf("measure requires %d capabilities, want file and stat", len(members))
					}
				}
			}
		})
	}
}

func TestStaticRules(t *testing.T) {
	cases := []struct {
		name, source, rule string
		wantError          bool
	}{
		{"S3 accepts ADT match", "type T = A\nx = match A { A -> 1 }", "S3", false},
		{"S5 rejects a constructor pattern on int", "x : int = 1\ny = match x { A -> 1 }", "S5", true},
		{"S5 accepts matching constructor", "type T = A | B\nx : T = A\ny = match x { A -> 1, B -> 2 }", "S5", false},
		{"S5 rejects unrelated constructor", "type T = A\ntype U = | B\nx : T = A\ny = match x { B -> 1 }", "S5", true},
		{"S7 accepts distinct declarations", "type T = A\nx = A", "S7", false},
		{"S7 rejects duplicate constructor", "type T = A\ntype U = | A", "S7", true},
		{"S8 accepts single constructor field", "type BoxType = Box { value: int }\nbox = Box { value: 3 }\nvalue = box.value", "S8", false},
		{"S8 accepts record argument field", "get : { value: int } -> int\nget = record -> record.value", "S8", false},
		{"S8 rejects multi constructor field", "type T = A { value: int } | B\nget : T -> int = t -> t.value", "S8", true},
		{"S9 accepts one service", "service network : { send: string -> int }", "S9", false},
		{"S9 accepts multiple methods in a surface", "service network : { send: string -> int, receive: bytes -> int }", "S9", false},
		{"S7 rejects duplicate service names", "service network : { send: string -> int }\nservice network : { receive: bytes -> int }", "S7", true},
		{"S7 rejects a value with a service name", "service network : { send: string -> int }\nnetwork = 1", "S7", true},
		{"S11 accepts declared application", "type Box<a> = Wrap { value: a }\nx : Box<int> = Wrap { value: 1 }", "S11", false},
		{"S11 rejects undeclared application", "x : Missing<int> = 1", "S11", true},
		{"S11 rejects wrong arity", "type Box<a> = Wrap { value: a }\nx : Box<int,string> = Wrap { value: 1 }", "S11", true},
		{"S12 accepts distinct labels", "type T = Pair { left: int, right: string }", "S12", false},
		{"S12 rejects duplicate labels", "x : { value: int, value: string } = 1", "S12", true},
		{"S12 rejects duplicate union labels", "error A {}\nerror B {}\nx : (A | A) -> int", "S12", true},
		{"S12 accepts distinct parameters", "type Pair<a,b> = MkPair { left: a, right: b }", "S12", false},
		{"S12 rejects duplicate parameters", "type Pair<a,a> = MkPair { left: a }", "S12", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, diagnostics := checkSource(t, tc.source)
			found := false
			for _, diagnostic := range diagnostics {
				if strings.HasPrefix(diagnostic.Message, tc.rule+":") {
					found = true
				}
			}
			if tc.wantError && !found {
				t.Fatalf("expected %s diagnostic, got %v", tc.rule, diagnostics)
			}
			if !tc.wantError && len(diagnostics) > 0 {
				t.Fatalf("unexpected diagnostics: %v", diagnostics)
			}
		})
	}
}

func TestLocalValueShadowsServiceLabelInSelection(t *testing.T) {
	program, diagnostics := checkSource(t, `service users : { count: unit -> int }
count : { count: int } -> int
count = users -> users.count
main = ok(count({ count: 7 }))`)
	if len(diagnostics) != 0 {
		t.Fatalf("diagnostics: %v", diagnostics)
	}
	if program.Main == nil {
		t.Fatal("main was not checked")
	}
	if requirements, _, _, ok := types.EffectParts(program.Main.Type); ok {
		if record, ok := requirements.(types.RecordType); ok && RowHasLabel(record, "users") {
			t.Fatalf("local selection unexpectedly reads service users: %s", types.Print(requirements))
		}
	}
}

func TestDuplicateServiceNameUsesS7Diagnostic(t *testing.T) {
	_, diagnostics := checkSource(t, `service network : { send: string -> int }
service network : { receive: bytes -> int }`)
	for _, diagnostic := range diagnostics {
		if diagnostic.Message == "S7: duplicate declaration" {
			return
		}
	}
	t.Fatalf("diagnostics = %v, want exact S7 duplicate declaration message", diagnostics)
}

func TestOrderLayersPreservesAcyclicPrefixAndNamesCycleLabels(t *testing.T) {
	definitions := map[string]*layerDefinition{
		"zLayer":   {name: "zLayer", needs: map[string]types.Type{}, provides: []types.Entry{{Label: "ready", Type: types.Int}}},
		"aLayer":   {name: "aLayer", needs: map[string]types.Type{"ready": types.Int}, provides: []types.Entry{{Label: "later", Type: types.Int}}},
		"cycleOne": {name: "cycleOne", needs: map[string]types.Type{"cycleTwo": types.Int}, provides: []types.Entry{{Label: "cycleOne", Type: types.Int}}},
		"cycleTwo": {name: "cycleTwo", needs: map[string]types.Type{"cycleOne": types.Int}, provides: []types.Entry{{Label: "cycleTwo", Type: types.Int}}},
	}
	providers := map[string]string{"ready": "zLayer", "later": "aLayer", "cycleOne": "cycleOne", "cycleTwo": "cycleTwo"}
	ordered, cycles := orderLayers([]string{"zLayer", "aLayer", "cycleOne", "cycleTwo"}, definitions, providers)
	if got := strings.Join(ordered, ","); got != "zLayer,aLayer" {
		t.Fatalf("acyclic prefix = %s, want build order zLayer,aLayer", got)
	}
	if got := strings.Join(cycles, ","); got != "cycleOne,cycleTwo" {
		t.Fatalf("cycle labels = %s, want cycleOne,cycleTwo", got)
	}
}

func TestOrderKeepsMutualRecursionInsideIfBranchesInOneGroup(t *testing.T) {
	program, diagnostics := checkSource(t, `
let rec isEven = n -> if n == 0 then 1 else isOdd(n - 1)
let rec isOdd = n -> if n == 0 then 0 else isEven(n - 1)
`)
	if len(diagnostics) != 0 {
		t.Fatalf("diagnostics: %v", diagnostics)
	}
	for _, group := range program.Order {
		if len(group) == 2 && ((group[0] == "isEven" && group[1] == "isOdd") || (group[0] == "isOdd" && group[1] == "isEven")) {
			return
		}
	}
	t.Fatalf("recursive functions were not kept in one SCC: %v", program.Order)
}

func TestGenericConstructorSubstitution(t *testing.T) {
	source := "type Chain<a> = End | Link { head: a, tail: Chain<a> }\nfirst : Chain<int> -> int\nfirst = xs -> match xs { End -> 0, Link { head: h } -> h }\nvalue : Chain<int> = Link { head: 7, tail: End }"
	_, diagnostics := checkSource(t, source)
	if len(diagnostics) > 0 {
		t.Fatalf("generic constructor parameters were not specialized: %v", diagnostics)
	}
}

// TestCheckedErrorBoundary pins S4: a program cannot leave the typed world with
// an unhandled typed error. Each case that can leave main's error row non-empty
// is a named subtest, plus the two accepted controls that keep it empty.
func TestCheckedErrorBoundary(t *testing.T) {
	cases := []struct {
		name, source string
		wantReject   bool
	}{
		{
			name: "direct raise leaves typed error unhandled",
			source: `
error Oops { why: string }
main = err(Oops { why: "x" })
`,
			wantReject: true,
		},
		{
			name: "call leaves callee error row on main",
			source: `
error ParseError { message: string, line: int }
error NoSuchFile { path: string }
load : string -> Effect<{}, (ParseError | NoSuchFile), string>
load = path -> match path == "missing" {
  true -> err(NoSuchFile { path: path }),
  false -> match path == "" {
    true -> err(ParseError { message: "bad", line: 0 }),
    false -> ok(path)
  }
}
main = load("missing")
`,
			wantReject: true,
		},
		{
			name: "partial match leaves residual error on main",
			source: `
error ParseError { message: string, line: int }
error NoSuchFile { path: string }
service out : { printLine: string -> unit }
load : string -> Effect<{}, (ParseError | NoSuchFile), string>
load = path -> match path == "missing" {
  true -> err(NoSuchFile { path: path }),
  false -> match path == "" {
    true -> err(ParseError { message: "bad", line: 0 }),
    false -> ok(path)
  }
}
main = match load("missing") {
  ParseError { message: m } -> do { out.printLine(m), ok(m) }
}
`,
			wantReject: true,
		},
		{
			name: "fully handled error row is accepted",
			source: `
error ParseError { message: string, line: int }
error NoSuchFile { path: string }
service out : { printLine: string -> unit }
load : string -> Effect<{}, (ParseError | NoSuchFile), string>
load = path -> match path == "missing" {
  true -> err(NoSuchFile { path: path }),
  false -> match path == "" {
    true -> err(ParseError { message: "bad", line: 0 }),
    false -> ok(path)
  }
}
main = match load("missing") {
  ParseError { message: m } -> do { out.printLine(m), ok(m) },
  NoSuchFile { path: p } -> do { out.printLine(p), ok(p) }
}
`,
			wantReject: false,
		},
		{
			name: "empty error row from the start is accepted",
			source: `
main = ok(1)
`,
			wantReject: false,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, diagnostics := checkSource(t, tc.source)
			found := hasDiagnostic(diagnostics, "main", "S4: main leaves a typed error unhandled")
			if tc.wantReject && !found {
				t.Fatalf("expected S4 unhandled-error diagnostic, got %v", diagnostics)
			}
			if !tc.wantReject && len(diagnostics) > 0 {
				t.Fatalf("expected no diagnostics, got %v", diagnostics)
			}
		})
	}
}

func TestPartialMatchKeepsResidualInErrorRow(t *testing.T) {
	program, diagnostics := checkSource(t, `
error ParseError { message: string, line: int }
error NoSuchFile { path: string }
service file : { readFile: string -> string }
load : string -> Effect<{ file: { readFile: string -> string } }, (ParseError | NoSuchFile), string>
load = path -> match path == "missing" {
  true -> err(NoSuchFile { path: path }),
  false -> match path == "" {
    true -> err(ParseError { message: "empty", line: 0 }),
    false -> file.readFile(path)
  }
}
partial = match load("in.txt") {
  ParseError { message: m } -> ok(m)
}
`)
	if len(diagnostics) > 0 {
		t.Fatalf("unexpected diagnostics: %v", diagnostics)
	}
	for _, b := range program.Bindings {
		if b.Name != "partial" {
			continue
		}
		r, e, _, ok := types.EffectParts(b.Type)
		if !ok {
			t.Fatalf("partial is not an Effect: %s", types.Print(b.Type))
		}
		if _, found := findCase(e, "NoSuchFile"); !found {
			t.Errorf("NoSuchFile missing from E: %s", types.Print(b.Type))
		}
		if _, found := findCase(e, "ParseError"); found {
			t.Errorf("handled ParseError still in E: %s", types.Print(b.Type))
		}
		if strings.Contains(types.Print(r), "NoSuchFile") || !strings.Contains(types.Print(r), "file") {
			t.Errorf("R must hold only the file capability: %s", types.Print(b.Type))
		}
		return
	}
	t.Fatal("partial binding missing")
}

func TestRefOperationsUseDeclaredTypes(t *testing.T) {
	program, diagnostics := checkSource(t, `
cell : Ref<int> = Ref.new(1)
read : int = Ref.get(cell)
write : unit = Ref.set(cell, 2)
same : bool = Ref.eq(cell, cell)
`)
	if len(diagnostics) > 0 {
		t.Fatalf("Ref operations did not type-check: %v", diagnostics)
	}
	if len(program.Bindings) != 4 {
		t.Fatalf("checker returned %d bindings, want the four Ref operation results", len(program.Bindings))
	}
}

func TestRefIntAndStringDoNotUnify(t *testing.T) {
	_, diagnostics := checkSource(t, `
intCell : Ref<int> = Ref.new(1)
stringCell : Ref<string> = Ref.new("value")
wrong = Ref.eq(intCell, stringCell)
`)
	for _, diagnostic := range diagnostics {
		if diagnostic.Name == "call" && strings.Contains(diagnostic.Message, "Ref") {
			return
		}
	}
	t.Fatalf("Ref.eq accepted Ref<int> and Ref<string>, or failed for an unrelated reason: %v", diagnostics)
}

func TestMapOperationsUseDeclaredTypes(t *testing.T) {
	_, diagnostics := checkSource(t, `
table : Map<int,string> = Map.new(())
write : unit = Map.set(table, 1, "found")
read : string = Map.get(table, 1, "absent")
present : bool = Map.has(table, 1)
held : Ref<Map<int,string>> = Ref.new(table)
`)
	if len(diagnostics) != 0 {
		t.Fatalf("map operations did not type-check: %v", diagnostics)
	}
	for _, source := range []string{
		`table : Map<int,string> = Map.new(())
wrong = Map.set(table, "key", "value")`,
		`table : Map<int,string> = Map.new(())
wrong = Map.set(table, 1, 2)`,
		`table : Map<int,string> = Map.new(())
wrong = Map.get(table, 1, 2)`,
	} {
		_, diagnostics := checkSource(t, source)
		if !hasDiagnostic(diagnostics, "call", "expects") {
			t.Fatalf("map accepted an incorrect key/value type: %v", diagnostics)
		}
	}
}

func TestFloatOrderingRequiresTwoFloats(t *testing.T) {
	_, diagnostics := checkSource(t, `result : bool = 1.0 < 2.0`)
	if len(diagnostics) != 0 {
		t.Fatalf("float ordering did not type-check: %v", diagnostics)
	}

	_, diagnostics = checkSource(t, `result : bool = 1.0 < 2`)
	if !hasDiagnostic(diagnostics, "operator", "do not unify") {
		t.Fatalf("float ordering accepted a float and an int: %v", diagnostics)
	}
}

func checkSource(t *testing.T, source string) (*Program, []Diagnostic) {
	t.Helper()
	file, parseErrors := syntax.Parse("static-rule.quill", source)
	if len(parseErrors) > 0 {
		t.Fatalf("parse errors: %v", parseErrors)
	}
	return Check(file)
}

// An unbound name names itself and, when a close in-scope value exists, suggests it.
func TestUnboundNameSuggestsCloseInScopeName(t *testing.T) {
	_, diagnostics := checkSource(t, `
length = n -> n
m = lenght
`)
	if !hasDiagnostic(diagnostics, "lenght", `unbound name lenght; did you mean length?`) {
		t.Fatalf("diagnostics = %v, want unbound name with length suggestion", diagnostics)
	}
}

// An undeclared type head names the type under S11.
func TestUndeclaredTypeNamesTheType(t *testing.T) {
	_, diagnostics := checkSource(t, `
b : Nope = 1
`)
	if !hasDiagnostic(diagnostics, "Nope", "S11: type Nope is undeclared") {
		t.Fatalf("diagnostics = %v, want S11 naming Nope", diagnostics)
	}
}

// An annotated binding whose value disagrees marks the value expression and
// names the binding, the annotation and the value's type — not the whole
// declaration and not the unifier's generic pair phrase.
func TestAnnotatedBindingMismatchNamesValue(t *testing.T) {
	_, diagnostics := checkSource(t, `
a : int = "x"
`)
	if len(diagnostics) != 1 {
		t.Fatalf("diagnostics = %v, want one", diagnostics)
	}
	d := diagnostics[0]
	want := `a is declared int, but "x" has type string`
	if d.Message != want {
		t.Fatalf("message = %q, want %q", d.Message, want)
	}
	if d.Name != "a" || d.Span.Start.Line != 2 || d.Span.Start.Column != 11 {
		t.Fatalf("span name=%q at %d:%d, want a at 2:11", d.Name, d.Span.Start.Line, d.Span.Start.Column)
	}
	_, diagnostics = checkSource(t, `
a : {x: int} = {x: "y"}
`)
	if len(diagnostics) != 1 || !strings.Contains(diagnostics[0].Message, `x expects int, but "y" has type string`) {
		t.Fatalf("record-field mismatch = %v", diagnostics)
	}
}

func TestParameterListCallsReportMissingAndExtraArguments(t *testing.T) {
	source := `
add : (left: int, right: int) -> int = (a, b) -> a + b
tooFew = add(1)
tooMany = add(1, 2, 3)
`
	_, diagnostics := checkSource(t, source)
	if !hasDiagnostic(diagnostics, "call", "missing argument right") {
		t.Fatalf("missing named argument diagnostic: %v", diagnostics)
	}
	if !hasDiagnostic(diagnostics, "call", "extra argument 3") {
		t.Fatalf("extra argument diagnostic: %v", diagnostics)
	}
	if len(diagnostics) != 2 || hasDiagnostic(diagnostics, "call", "expects") {
		t.Fatalf("wrong arity must report only its arity diagnostic: %v", diagnostics)
	}
}

func TestWrongArityFillsArgumentsAroundLambdas(t *testing.T) {
	_, diagnostics := checkSource(t, `
apply : (int -> int, int) -> int = (f, x) -> f(x)
tooFew = apply(x -> x)
tooMany = apply(x -> x, 1, y -> y)
`)
	if len(diagnostics) != 2 || !hasDiagnostic(diagnostics, "call", "missing argument 2") || !hasDiagnostic(diagnostics, "call", "extra argument 3") {
		t.Fatalf("wrong-arity calls with lambda arguments should report only arity diagnostics: %v", diagnostics)
	}
}

func TestNonLambdaMismatchReportsOnceBesideLambda(t *testing.T) {
	_, diagnostics := checkSource(t, `
apply : (int, int -> int) -> int = (value, f) -> f(value)
bad = apply("wrong", x -> x)
`)
	if len(diagnostics) != 1 || !strings.Contains(diagnostics[0].Message, "expects int") {
		t.Fatalf("want one argument type mismatch beside a checked lambda, got %v", diagnostics)
	}
}

func TestLambdaMismatchReportsOnceBesideNonLambda(t *testing.T) {
	_, diagnostics := checkSource(t, `
apply : (int -> int, int) -> int = (f, value) -> f(value)
bad = apply(x -> "wrong", 1)
`)
	if len(diagnostics) != 1 {
		t.Fatalf("want one lambda body mismatch diagnostic, got %v", diagnostics)
	}
}

func TestWrongCallArgumentReportsResolvedTypesAndArgumentSpan(t *testing.T) {
	source := "say : int -> string = s -> \"some\"\nother : int -> string = n -> \"other\"\nx = say(other(1))"
	_, diagnostics := checkSource(t, source)
	if len(diagnostics) != 1 {
		t.Fatalf("wrong argument must report one diagnostic: %v", diagnostics)
	}
	diagnostic := diagnostics[0]
	for _, part := range []string{"say", "int", "other(1)", "string"} {
		if !strings.Contains(diagnostic.Message, part) {
			t.Fatalf("diagnostic %q does not name %q", diagnostic.Message, part)
		}
	}
	start := strings.Index(source, "other(1)")
	if diagnostic.Span.Start.Offset != start || diagnostic.Span.End.Offset != start+len("other(1)") {
		t.Fatalf("diagnostic span is %v, want argument span [%d,%d)", diagnostic.Span, start, start+len("other(1)"))
	}

	_, diagnostics = checkSource(t, "say : string -> string = s -> s\nother : int -> string = n -> \"other\"\nx = say(other(1))")
	if len(diagnostics) != 0 {
		t.Fatalf("well-typed call was rejected: %v", diagnostics)
	}
}

func TestFunctionTypeArityMustMatch(t *testing.T) {
	_, diagnostics := checkSource(t, `
one : (a: int) -> int = x -> x
two : (left: int, right: int) -> int = one
`)
	if !hasDiagnostic(diagnostics, "two", "is declared (int, int) -> int, but one has type int -> int") {
		t.Fatalf("different function arities unified: %v", diagnostics)
	}
}

func TestArrowResultCanBeAFunction(t *testing.T) {
	program, diagnostics := checkSource(t, `
add : int -> int -> int = x -> y -> x + y
total : int = add(2)(3)
`)
	if len(diagnostics) != 0 {
		t.Fatalf("function result did not remain a function: %v", diagnostics)
	}
	if got := types.Print(program.Bindings[0].Type); got != "int -> int -> int" {
		t.Fatalf("type = %s", got)
	}
}

func hasDiagnostic(ds []Diagnostic, name, part string) bool {
	for _, d := range ds {
		if d.Name == name && strings.Contains(d.Message, part) {
			return true
		}
	}
	return false
}

// Bindings in one reference group share a type: a mutual pair that disagrees on
// its result is rejected, where a copy per use would let it through.
func TestMutualGroupSharesTypes(t *testing.T) {
	_, diagnostics := checkSource(t, `
down = n -> match n == 0 {
  true -> 0,
  false -> up(n - 1)
}
up = n -> match n == 0 {
  true -> "one",
  false -> down(n - 1)
}
`)
	if len(diagnostics) == 0 {
		t.Fatal("mutually recursive bindings with different result types were accepted")
	}
}

// A use declared before an unannotated binding still sees that binding's Effect type.
func TestForwardReferenceKeepsEffectType(t *testing.T) {
	program, diagnostics := checkSource(t, `
error Stop { message: string }
service out : { printLine: string -> unit }
main = match work {
  Stop { message: m } -> out.printLine(m)
}

work = do {
  out.printLine("before"),
  err(Stop { message: "x" }),
  out.printLine("after")
}

`)
	if len(diagnostics) > 0 {
		t.Fatalf("unexpected diagnostics: %v", diagnostics)
	}
	scrutinee := program.Main.Value.(*Match).Value.Info().Type
	if _, _, _, ok := types.EffectParts(scrutinee); !ok {
		t.Fatalf("scrutinee type is %s, want an Effect", types.Print(scrutinee))
	}
}

// TestErrIsScopedAndTypedByArgument pins the err rules from design.md#e-scoped-labels:
// the builtin err resolves through scope like any name, and its error row is the
// argument's resolved type as one Case whose label is that type's name. A local or
// top-level err shadows the builtin, so a call to it is the shadowing function.
func TestErrIsScopedAndTypedByArgument(t *testing.T) {
	cases := []struct {
		name, source string
	}{
		{
			name: "error held in a variable is raised and caught",
			source: `
error Boom { why: string }
boom = Boom { why: "x" }
main = match err(boom) {
  Boom { why: w } -> ok(0)
}

`,
		},
		{
			name: "raise is a function over the error type",
			source: `
error Boom { why: string }
raise : Boom -> Effect<{}, (Boom), a> = e -> err(e)
boom = Boom { why: "x" }
main = match raise(boom) {
  Boom { why: w } -> ok(0)
}
`,
		},
		{
			name: "a top-level err shadows the builtin",
			source: `
err = x -> ok(x)
main = err(1)
`,
		},
		{
			name: "a local err shadows the builtin",
			source: `
main = let err = x -> ok(x) in err(1)
`,
		},
		{
			name: "an expression argument raises and catches",
			source: `
error Boom { why: string }
main = match err(Boom { why: "x" }) {
  Boom { why: w } -> ok(0)
}
`,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, diagnostics := checkSource(t, tc.source)
			if len(diagnostics) > 0 {
				t.Fatalf("unexpected diagnostics: %v", diagnostics)
			}
		})
	}
}

func TestCoreNameShadowingMatchesHead(t *testing.T) {
	cases := []struct {
		name, top, local, topDiagnostic, localDiagnostic string
	}{
		{"ok", "ok = x -> x\nvalue = ok(1)", "value = let ok = x -> x in ok(1)", "", ""},
		{"err", "err = x -> x\nvalue = ok(1)", "value = let err = x -> x in ok(1)", "", ""},
		{"proof", "proof = x -> x\nvalue = ok(1)", "value = let proof = x -> x in ok(1)", "S7: duplicate declaration", ""},
		{"acquireRelease", "acquireRelease = x -> x\nvalue = err(1)", "value = let acquireRelease = x -> x in ok(1)", "", ""},
		{"Array", "type Array = ArrayValue\nvalue = ok(1)", "value = let array = x -> x in ok(1)", "S7: duplicate declaration", ""},
		{"Map", "type Map = MapValue\nvalue = ok(1)", "value = let map = x -> x in ok(1)", "S7: duplicate declaration", ""},
		{"Ref", "type Ref = RefValue\nvalue = ok(1)", "value = let ref = x -> x in ok(1)", "S7: duplicate declaration", ""},
		{"Seq", "type Seq = SeqValue\nvalue = ok(1)", "value = let seq = x -> x in ok(1)", "S7: duplicate declaration", ""},
		{"Exit", "type Exit = ExitValue\nvalue = ok(1)", "value = let exit = x -> x in ok(1)", "S7: duplicate declaration", ""},
		{"true", "true = 1\nvalue = ok(1)", "value = let truth = x -> x in ok(1)", "P12", ""},
		{"false", "false = 1\nvalue = ok(1)", "value = let falsity = x -> x in ok(1)", "P12", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			assertSourceDiagnostics(t, tc.top, tc.topDiagnostic)
			assertSourceDiagnostics(t, tc.local, tc.localDiagnostic)
		})
	}
}

func assertSourceDiagnostics(t *testing.T, source, want string) {
	t.Helper()
	file, parseDiagnostics := syntax.Parse("core-shadowing.quill", source)
	if len(parseDiagnostics) > 0 {
		if want == "" || !strings.Contains(parseDiagnostics[0].Error(), want) {
			t.Fatalf("parse diagnostics %v, want %q", parseDiagnostics, want)
		}
		return
	}
	_, diagnostics := Check(file)
	if want == "" && len(diagnostics) != 0 {
		t.Fatalf("checker diagnostics: %v", diagnostics)
	}
	if want != "" && !diagnosticsContain(diagnostics, want) {
		t.Fatalf("checker diagnostics %v do not contain %q", diagnostics, want)
	}
}

func diagnosticsContain(diagnostics []Diagnostic, part string) bool {
	for _, diagnostic := range diagnostics {
		if strings.Contains(diagnostic.Message, part) {
			return true
		}
	}
	return false
}

func TestErrCannotBeUsedAsAValue(t *testing.T) {
	_, diagnostics := checkSource(t, `
error Boom { why: string }
raise = err
main : Effect<{}, never, int> = raise(Boom { why: "x" })
`)
	for _, diagnostic := range diagnostics {
		if strings.Contains(diagnostic.Message, "err-as-a-value") {
			return
		}
	}
	t.Fatalf("err as a value must report err-as-a-value, got %v", diagnostics)
}

func TestDefaultLayerErrorsAreRejectedAtTheDefault(t *testing.T) {
	source, err := os.ReadFile("../../regress/service-default-tag-error-unhandled.quill")
	if err != nil {
		t.Fatal(err)
	}
	_, diagnostics := checkSource(t, string(source))
	for _, diagnostic := range diagnostics {
		if strings.Contains(diagnostic.Message, "S18: service logger default layer defaultLogger has errors") &&
			strings.Contains(diagnostic.Message, "DefaultError") &&
			strings.Contains(diagnostic.Message, "the default must handle its errors or the service must be supplied with provide") {
			return
		}
	}
	t.Fatalf("missing S18 default error diagnostic: %v", diagnostics)
}

func TestDeclaredTypeApplicationsPropagateRowParameterKinds(t *testing.T) {
	tests := []struct {
		name    string
		source  string
		wantErr string
	}{
		{
			name: "nested declared type",
			source: "type Handler<e> = H { run: Effect<{}, e, unit> }\n" +
				"type Wrapper<e> = W { handler: Handler<e> }\n" +
				"wrapped : Wrapper<never> = W { handler: H { run: ok(()) } }\n" +
				"main = ok(())",
		},
		{
			name: "declaration order",
			source: "type Wrapper<e> = W { handler: Handler<e> }\n" +
				"type Handler<e> = H { run: Effect<{}, e, unit> }\n" +
				"wrapped : Wrapper<never> = W { handler: H { run: ok(()) } }\n" +
				"main = ok(())",
		},
		{
			name: "value type for row parameter",
			source: "type Handler<e> = H { run: Effect<{}, e, unit> }\n" +
				"wrong : Handler<int> = H { run: ok(()) }\n" +
				"main = ok(())",
			wantErr: "kind mismatch",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, diagnostics := checkSource(t, tc.source)
			if tc.wantErr == "" && len(diagnostics) > 0 {
				t.Fatalf("unexpected diagnostics: %v", diagnostics)
			}
			if tc.wantErr != "" && !checkDiagHas(diagnostics, tc.wantErr) {
				t.Fatalf("expected %q diagnostic, got %v", tc.wantErr, diagnostics)
			}
		})
	}
}

func TestUnionVariableCasesUseDistinctBindingLabels(t *testing.T) {
	program, diagnostics := checkSource(t, `
unionCases : (check: Effect<r, e, bool>, first: f, second: g) -> Effect<r, (e | f | g), unit>
unionCases = (check, first, second) -> ok(())
main = ok(())
`)
	if len(diagnostics) > 0 {
		t.Fatalf("unexpected diagnostics: %v", diagnostics)
	}
	var binding *Binding
	for i := range program.Bindings {
		if program.Bindings[i].Name == "unionCases" {
			binding = &program.Bindings[i]
			break
		}
	}
	if binding == nil {
		t.Fatal("missing unionCases binding")
	}
	function, ok := binding.Type.(types.Func)
	if !ok {
		t.Fatalf("unionCases type = %T, want function", binding.Type)
	}
	_, errorRow, _, ok := types.EffectParts(function.Result())
	if !ok {
		t.Fatalf("unionCases result = %s, want Effect", types.Print(function.Result()))
	}
	firstCase, ok := errorRow.(types.RowCase)
	if !ok {
		t.Fatalf("error row = %s, want first case", types.Print(errorRow))
	}
	secondCase, ok := firstCase.Tail().(types.RowCase)
	if !ok {
		t.Fatalf("error row tail = %s, want second case", types.Print(firstCase.Tail()))
	}
	if firstCase.Label == secondCase.Label {
		t.Fatalf("distinct variable cases share stored label %q", firstCase.Label)
	}
	if firstCase.Label != "f" || secondCase.Label != "g" {
		t.Fatalf("stored labels = %q and %q, want binding names f and g", firstCase.Label, secondCase.Label)
	}
}

// testChecker is a bare Checker whose module binds each name in values as a
// value of that type, for a unit test of one rule.
func testChecker(values map[string]types.Type) *Checker {
	c := &Checker{u: types.New(), scope: newModuleScope(), objects: map[DeclarationID]*object{}}
	for name, typ := range values {
		c.scope.bind(name, DeclarationID{Module: c.file, Name: name})
		c.define(name).typ = typ
	}
	return c
}
