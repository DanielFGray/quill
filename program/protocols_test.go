package program_test

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"quill/internal/checker"
	"quill/internal/emit"
	"quill/internal/syntax"
	"quill/internal/types"
)

func TestProtocolsProgramChecksAndRecordsDictionaryChoices(t *testing.T) {
	source, err := os.ReadFile("protocols/core.quill")
	if err != nil {
		t.Fatal(err)
	}
	file, parseDiagnostics := syntax.Parse("protocols/core.quill", string(source))
	if len(parseDiagnostics) != 0 {
		t.Fatalf("parse diagnostics: %v", parseDiagnostics)
	}
	program, diagnostics := checker.Check(file)
	if len(diagnostics) != 0 {
		var messages []string
		for _, diagnostic := range diagnostics {
			messages = append(messages, diagnostic.Error())
		}
		t.Fatalf("check diagnostics:\n%s", strings.Join(messages, "\n"))
	}
	bindings := map[string]checker.Binding{}
	for _, binding := range program.Bindings {
		bindings[binding.Name] = binding
	}
	for name, protocol := range map[string]string{"sum": "Foldable", "mapThenFold": "Foldable", "sequencePair": "Monad"} {
		binding, ok := bindings[name]
		if !ok {
			t.Fatalf("missing generic binding %s", name)
		}
		found := false
		for _, predicate := range binding.Dictionaries {
			found = found || predicate.Protocol == protocol
		}
		if !found {
			t.Fatalf("%s dictionary parameters = %#v, want %s", name, binding.Dictionaries, protocol)
		}
	}
	for name, protocols := range map[string][]string{
		"map":     {"Functor"},
		"flatMap": {"Monad"},
		"fold":    {"Foldable"},
		"of":      {"Monad"},
		// Monad's requires Functor projects from its dictionary, so tryFold has
		// two parameters rather than a third. normalizePredicates sorts by the
		// protocol's module, then by name: Monad is a core protocol and Foldable
		// is this program's.
		"tryFold": {"Monad", "Foldable"},
	} {
		binding, ok := bindings[name]
		if !ok {
			t.Fatalf("missing generic binding %s", name)
		}
		if len(binding.Dictionaries) != len(protocols) {
			t.Fatalf("%s dictionary parameters = %#v, want exactly %v", name, binding.Dictionaries, protocols)
		}
		for index, protocol := range protocols {
			if binding.Dictionaries[index].Protocol != protocol {
				t.Fatalf("%s dictionary parameters = %#v, want exactly %v", name, binding.Dictionaries, protocols)
			}
		}
	}
	if source := findProtocolDictionary(bindings["optionTotal"].Value, "Foldable"); source != protocolFixtureKey("Foldable", "Option") {
		t.Fatalf("Option fold dictionary = %q", source)
	}
	if source := findProtocolDictionary(bindings["resultTotal"].Value, "Foldable"); source != protocolFixtureKey("Foldable", "Result") {
		t.Fatalf("Result fold dictionary = %q", source)
	}
	if source := findProtocolDictionary(bindings["treeTotal"].Value, "Foldable"); source != protocolFixtureKey("Foldable", "Tree") {
		t.Fatalf("Tree fold dictionary = %q", source)
	}
	if source := findProtocolDictionary(bindings["arrayTotal"].Value, "Foldable"); source != protocolFixtureKey("Foldable", "Array") {
		t.Fatalf("Array fold dictionary = %q", source)
	}
	if source := findProtocolDictionary(bindings["arrayMappedTotal"].Value, "Foldable"); source != protocolFixtureKey("Foldable", "Array") {
		t.Fatalf("Array mapped fold dictionary = %q", source)
	}
	if source := findProtocolDictionary(bindings["arrayMappedTotal"].Value, "Functor"); source != protocolFixtureKey("Functor", "Array") {
		t.Fatalf("Array mapped functor dictionary = %q", source)
	}
	if source := findProtocolDictionary(bindings["optionTryFold"].Value, "Foldable"); source != protocolFixtureKey("Foldable", "Option") {
		t.Fatalf("Option tryFold fold dictionary = %q", source)
	}
	if source := findProtocolDictionary(bindings["optionTryFold"].Value, "Monad"); source != protocolFixtureKey("Monad", "Option") {
		t.Fatalf("Option tryFold monad dictionary = %q", source)
	}
	if source := findProtocolDictionary(bindings["arrayTryFold"].Value, "Foldable"); source != protocolFixtureKey("Foldable", "Array") {
		t.Fatalf("Array tryFold fold dictionary = %q", source)
	}
	if source := findProtocolDictionary(bindings["arrayTryFold"].Value, "Monad"); source != protocolFixtureKey("Monad", "Option") {
		t.Fatalf("Array tryFold monad dictionary = %q", source)
	}
	if source := findProtocolDictionary(bindings["arrayTryFoldNone"].Value, "Foldable"); source != protocolFixtureKey("Foldable", "Array") {
		t.Fatalf("Array tryFoldNone fold dictionary = %q", source)
	}
	if source := findProtocolDictionary(bindings["arrayTryFoldNone"].Value, "Monad"); source != protocolFixtureKey("Monad", "Option") {
		t.Fatalf("Array tryFoldNone monad dictionary = %q", source)
	}
	if source := findProtocolDictionary(bindings["resultTryFold"].Value, "Foldable"); source != protocolFixtureKey("Foldable", "Array") {
		t.Fatalf("Result tryFold fold dictionary = %q", source)
	}
	if source := findProtocolDictionary(bindings["resultTryFold"].Value, "Monad"); source != protocolFixtureKey("Monad", "Result") {
		t.Fatalf("Result tryFold monad dictionary = %q", source)
	}
	if source := findProtocolDictionary(bindings["arrayTryFoldEmpty"].Value, "Foldable"); source != protocolFixtureKey("Foldable", "Array") {
		t.Fatalf("Array tryFoldEmpty fold dictionary = %q", source)
	}
	if source := findProtocolDictionary(bindings["arrayTryFoldEmpty"].Value, "Monad"); source != protocolFixtureKey("Monad", "Option") {
		t.Fatalf("Array tryFoldEmpty monad dictionary = %q", source)
	}
	for _, implementation := range program.Implementations {
		if implementation.Key.Protocol.Name == "Show" && strings.HasPrefix(types.Print(implementation.Head), "Result<") {
			if len(implementation.Context) != 2 {
				t.Fatalf("Result context = %#v", implementation.Context)
			}
			arms := implementation.Methods[0].Value.(*checker.Lambda).Body.(*checker.Match).Arms
			for index, arm := range arms {
				showCall := arm.Body.(*checker.Binary).Left.(*checker.Binary).Right.(*checker.Call)
				source := showCall.Function.Info().Dictionaries[0]
				if parameter, ok := source.(checker.ParameterDictionary); !ok || parameter.Index != index {
					t.Fatalf("Result method context argument %d = %#v", index, source)
				}
			}
		}
		if implementation.Key.Protocol.Name != "Functor" || types.Print(implementation.Head) != "Tree" {
			continue
		}
		for _, method := range implementation.Methods {
			if method.Name == "map" && findProtocolDictionary(method.Value, "Functor") != protocolFixtureKey("Functor", "Tree") {
				t.Fatalf("recursive Tree map dictionary = %q", findProtocolDictionary(method.Value, "Functor"))
			}
		}
	}
	constraint := bindings["equalOptions"].Dictionaries
	if len(constraint) != 1 || constraint[0].Protocol != "Eq" || len(constraint[0].Args) != 1 {
		t.Fatalf("equalOptions reduced constraints = %#v", constraint)
	}
	if _, ok := constraint[0].Args[0].(types.Var); !ok {
		t.Fatalf("equalOptions should require Eq<a>, got %s", types.Print(constraint[0].Args[0]))
	}
	use := bindings["nestedDescription"].Value.(*checker.Call).Function
	outer, ok := use.Info().Dictionaries[0].(checker.AppliedImplementationDictionary)
	if !ok || outer.Key != protocolFixtureKey("Show", "Option") || len(outer.Arguments) != 1 {
		t.Fatalf("nested Show dictionary = %#v", use.Info().Dictionaries)
	}
	tree, ok := outer.Arguments[0].(checker.AppliedImplementationDictionary)
	if !ok || tree.Key != protocolFixtureKey("Show", "Tree") || len(tree.Arguments) != 1 {
		t.Fatalf("Tree context dictionary = %#v", outer.Arguments)
	}
	leaf, ok := tree.Arguments[0].(checker.ImplementationDictionary)
	if !ok || leaf.Key != protocolFixtureKey("Show", "string") {
		t.Fatalf("leaf Show dictionary = %#v", tree.Arguments)
	}
	nestedEq := bindings["nestedEqual"].Value.(*checker.Call).Function.Info().Dictionaries[0]
	eqTree, ok := nestedEq.(checker.AppliedImplementationDictionary)
	if !ok || eqTree.Key != protocolFixtureKey("Eq", "Tree") || len(eqTree.Arguments) != 1 {
		t.Fatalf("nested equalOptions argument dictionary = %#v", nestedEq)
	}
	if leaf, ok := eqTree.Arguments[0].(checker.ImplementationDictionary); !ok || leaf.Key != protocolFixtureKey("Eq", "int") {
		t.Fatalf("nested equality leaf dictionary = %#v", eqTree.Arguments)
	}
}

func TestProtocolsProgramRunsThroughTheShippedRuntime(t *testing.T) {
	source, err := os.ReadFile("protocols/core.quill")
	if err != nil {
		t.Fatal(err)
	}
	file, parseDiagnostics := syntax.Parse("protocols/core.quill", string(source))
	if len(parseDiagnostics) != 0 {
		t.Fatalf("parse diagnostics: %v", parseDiagnostics)
	}
	// The program's Option and Result dictionaries come from the prelude, so the
	// prelude module is emitted beside it.
	programs, diagnostics := checker.CheckAll([]*syntax.File{file})
	if len(diagnostics) != 0 {
		t.Fatalf("check diagnostics: %v", diagnostics)
	}
	runtime, err := filepath.Abs("../runtime/js/index.js")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "package.json"), []byte(`{"type":"module"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	for name, program := range programs {
		path := filepath.Join(dir, strings.TrimSuffix(name, ".quill")+".js")
		if name == "protocols/core.quill" {
			path = filepath.Join(dir, "core.mjs")
		}
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(emit.Emit(program, runtime)), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	runner := `import * as p from "./core.mjs";
	import { Run } from ` + strconv.Quote(runtime) + `;
const [effectValue, effectOk] = (await Run(p.effectPair)).value();
console.log(JSON.stringify([
  p.optionTotal, p.resultTotal, p.treeTotal,
  p.optionMappedTotal, p.resultMappedTotal, p.treeMappedTotal,
  p.arrayTotal, p.arrayMappedTotal, p.optionTryFold, p.arrayTryFold,
  p.arrayTryFoldNone, p.resultTryFold, p.arrayTryFoldEmpty,
  p.optionPair, p.resultPair, p.projectedOption,
  effectValue, effectOk, p.nestedEqual, p.firstClassNestedEqual,
  p.nestedDescription, p.resultDescription
]));
`
	if err := os.WriteFile(filepath.Join(dir, "run.mjs"), []byte(runner), 0o600); err != nil {
		t.Fatal(err)
	}
	output, err := exec.Command("node", filepath.Join(dir, "run.mjs")).CombinedOutput()
	if err != nil {
		t.Fatalf("node: %v\n%s", err, output)
	}
	const want = `[7,11,49,6,10,46,6,12,{"_tag":"Some","value":5},{"_tag":"Some","value":6},{"_tag":"None"},{"_tag":"Success","value":6},{"_tag":"Some","value":0},{"_tag":"Some","value":{"left":"left","right":29}},{"_tag":"Success","value":{"left":"right","right":31}},{"_tag":"Some","value":4},{"left":"effect","right":37},true,true,true,"Some(Fork(Tip(left), Tip(right)))","Failure(missing)"]`
	if got := strings.TrimSpace(string(output)); got != want {
		t.Fatalf("protocol program result = %s, want %s", got, want)
	}
}

func TestProtocolImportAndExportedConstraintRunAcrossModules(t *testing.T) {
	lib, errors := syntax.Parse("lib.quill", `
pub protocol Show<a> { show: a -> string }
implement Show<string> { show = value -> "text:" ++ value }
pub describe = value -> Show.show(value)
`)
	if len(errors) != 0 {
		t.Fatalf("lib parse diagnostics: %v", errors)
	}
	app, errors := syntax.Parse("app.quill", `
import "lib.quill" { Show, describe }
result = describe("42")
`)
	if len(errors) != 0 {
		t.Fatalf("app parse diagnostics: %v", errors)
	}
	programs, diagnostics := checker.CheckAll([]*syntax.File{lib, app})
	if len(diagnostics) != 0 {
		var messages []string
		for _, diagnostic := range diagnostics {
			messages = append(messages, diagnostic.Error())
		}
		t.Fatalf("check diagnostics:\n%s", strings.Join(messages, "\n"))
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "package.json"), []byte(`{"type":"module"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	runtime, err := filepath.Abs("../runtime/js/index.js")
	if err != nil {
		t.Fatal(err)
	}
	for name, program := range programs {
		moduleName := strings.TrimSuffix(name, ".quill") + ".js"
		if err := os.WriteFile(filepath.Join(dir, moduleName), []byte(emit.Emit(program, runtime)), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	runner := `import { result } from "./app.js"; console.log(JSON.stringify(result));`
	if err := os.WriteFile(filepath.Join(dir, "run.mjs"), []byte(runner), 0o600); err != nil {
		t.Fatal(err)
	}
	output, err := exec.Command("node", filepath.Join(dir, "run.mjs")).CombinedOutput()
	if err != nil {
		t.Fatalf("node: %v\n%s", err, output)
	}
	if got := strings.TrimSpace(string(output)); got != `"text:42"` {
		t.Fatalf("cross-module protocol result = %s, want %q", got, "text:42")
	}
}

func TestProtocolCorrectionProbesRun(t *testing.T) {
	items := strings.TrimSuffix(strings.Repeat(`"x",`, 4096), ",")
	wantLinear := strings.Repeat("Sx", 4096)
	source := strings.ReplaceAll(`
import "quill/prelude"
protocol Show<a> { show: a -> string }
implement Show<string> { show = value -> "S" ++ value }
renderMethod : Show<a> => a -> string = Show.show
renderLocal = value -> Show.show(value)
renderLet : Show<a> => a -> string = let method = renderLocal in method
renderMatch : Show<a> => a -> string = match (0 == 0) { true -> renderLocal, false -> renderLocal }
let bounded renderLinear = (values, acc) -> match values { [] -> acc, [first, ...rest] -> renderLinear(rest, acc ++ Show.show(first)) }
let bounded even = (n, value) -> if n == 0 then Show.show(value) else odd(n - 1, value)
let bounded odd = (n, value) -> if n == 0 then Show.show(value) else even(n - 1, value)
let bounded countShow = (n, value) -> if n == 0 then Show.show(value) else countShow(n - 1, value)
renderAlias = value -> "A" ++ value
protocol AliasShow<a> { describe: a -> string }
implement AliasShow<string> { describe = renderAlias }
protocol Eq<a> { eq: (a, a) -> bool }
protocol Fancy<a> requires Eq<Option<a>> { fancy: a -> string }
implement Fancy<string> { fancy = value -> value }
implement Eq<a> => Eq<Option<a>> { eq = (left, right) -> match left { None -> 0 == 0, Some { value: x } -> match right { None -> 0 == 1, Some { value: y } -> Eq.eq(x, y) } } }
implement Eq<string> { eq = (left, right) -> left == right }
result = [renderMethod("m"), renderLet("l"), renderMatch("x"), if renderLinear([LINEAR_ITEMS], "") == "LINEAR_EXPECT" then "linear" else "bad", even(120000, "e"), countShow(120000, "c"), AliasShow.describe("r"), Fancy.fancy("f")]
`, "LINEAR_ITEMS", items)
	source = strings.ReplaceAll(source, "LINEAR_EXPECT", wantLinear)
	file, parseErrors := syntax.Parse("protocol-corrections.quill", source)
	if len(parseErrors) != 0 {
		t.Fatalf("parse diagnostics: %v", parseErrors)
	}
	program, diagnostics := checker.Check(file)
	if len(diagnostics) != 0 {
		var messages []string
		for _, diagnostic := range diagnostics {
			messages = append(messages, diagnostic.Error())
		}
		t.Fatalf("check diagnostics:\n%s", strings.Join(messages, "\n"))
	}
	runtime, err := filepath.Abs("../runtime/js/index.js")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "package.json"), []byte(`{"type":"module"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "program.mjs"), []byte(emit.Emit(program, runtime)), 0o600); err != nil {
		t.Fatal(err)
	}
	runner := `import { result } from "./program.mjs"; console.log(JSON.stringify(result));`
	if err := os.WriteFile(filepath.Join(dir, "run.mjs"), []byte(runner), 0o600); err != nil {
		t.Fatal(err)
	}
	output, err := exec.Command("node", filepath.Join(dir, "run.mjs")).CombinedOutput()
	if err != nil {
		t.Fatalf("node: %v\n%s", err, output)
	}
	const want = `["Sm","Sl","Sx","linear","Se","Sc","Ar","f"]`
	if got := strings.TrimSpace(string(output)); got != want {
		t.Fatalf("protocol corrections = %s, want %s", got, want)
	}
}

func TestProtocolInitializerDependenciesRunAtTheOwnerBoundary(t *testing.T) {
	probes := []struct {
		name, source, binding, want string
	}{
		{
			name: "dictionary alias reads a later value",
			source: `protocol Show<a> { show: a -> string }
implement Show<string> { show = render }
result = Show.show("ok")
render = value -> "S" ++ value
`,
			want: `"Sok"`,
		},
		{
			name: "invoked method reads a later value",
			source: `protocol Show<a> { show: a -> string }
implement Show<string> { show = value -> render(value) }
result = Show.show("ok")
render = value -> "S" ++ value
`,
			want: `"Sok"`,
		},
		{
			name: "method parameter shadows module value",
			source: `protocol Show<a> { show: a -> string }
implement Show<string> { show = value -> value }
value = Show.show("x")
`,
			binding: "value",
			want:    `"x"`,
		},
		{
			name: "invoked method dependencies are transitive",
			source: `protocol Show<a> { show: a -> string }
implement Show<string> { show = value -> render(value) }
result = Show.show("x")
render = value -> decorate(value)
decorate = value -> "T" ++ value
`,
			want: `"Tx"`,
		},
		{
			name: "mutual dictionary permutation",
			source: `protocol Show<a> { show: a -> string }
implement Show<string> { show = value -> "string" }
implement Show<int> { show = value -> "int" }
f : (Show<a>, Show<b>) => (int, a, b) -> string
let bounded f = (n, x, y) -> if n == 0 then Show.show(x) ++ Show.show(y) else g(n - 1, y, x)
g : (Show<a>, Show<b>) => (int, a, b) -> string
let bounded g = (n, x, y) -> if n == 0 then Show.show(x) ++ Show.show(y) else f(n - 1, y, x)
result = f(1, "ok", 7)
`,
			want: `"intstring"`,
		},
		{
			name: "inline mutual dictionary permutation",
			source: `protocol Show<a> { show: a -> string }
implement Show<string> { show = value -> "string" }
implement Show<int> { show = value -> "int" }
let bounded f : (Show<a>, Show<b>) => (int, a, b) -> string = (n, x, y) -> if n == 0 then Show.show(x) ++ Show.show(y) else g(n - 1, y, x)
let bounded g : (Show<a>, Show<b>) => (int, a, b) -> string = (n, x, y) -> if n == 0 then Show.show(x) ++ Show.show(y) else f(n - 1, y, x)
result = f(1, "ok", 7)
`,
			want: `"intstring"`,
		},
		{
			name: "closure keeps its dictionary across a mutual jump",
			source: `protocol Show<a> { show: a -> string }
implement Show<string> { show = value -> "string" }
implement Show<int> { show = value -> "int" }
let bounded f : (Show<a>, Show<b>) => (int, a, b, (string -> string)) -> string = (n, x, y, later) -> if n == 0 then later("") else g(n - 1, y, x, unused -> Show.show(x))
let bounded g : (Show<a>, Show<b>) => (int, a, b, (string -> string)) -> string = (n, x, y, later) -> if n == 0 then later("") else f(n - 1, y, x, unused -> Show.show(x))
result = f(1, "ok", 7, unused -> "unused")
`,
			want: `"string"`,
		},
	}
	runtime, err := filepath.Abs("../runtime/js/index.js")
	if err != nil {
		t.Fatal(err)
	}
	for _, probe := range probes {
		t.Run(probe.name, func(t *testing.T) {
			file, parseErrors := syntax.Parse("protocol-order.quill", probe.source)
			if len(parseErrors) != 0 {
				t.Fatalf("parse diagnostics: %v", parseErrors)
			}
			program, diagnostics := checker.Check(file)
			if len(diagnostics) != 0 {
				t.Fatalf("check diagnostics: %v", diagnostics)
			}
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, "package.json"), []byte(`{"type":"module"}`), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, "program.mjs"), []byte(emit.Emit(program, runtime)), 0o600); err != nil {
				t.Fatal(err)
			}
			binding := probe.binding
			if binding == "" {
				binding = "result"
			}
			runner := fmt.Sprintf(`import { %s } from "./program.mjs"; console.log(JSON.stringify(%s));`, binding, binding)
			if err := os.WriteFile(filepath.Join(dir, "run.mjs"), []byte(runner), 0o600); err != nil {
				t.Fatal(err)
			}
			output, err := exec.Command("node", filepath.Join(dir, "run.mjs")).CombinedOutput()
			if err != nil {
				t.Fatalf("node: %v\n%s", err, output)
			}
			if got := strings.TrimSpace(string(output)); got != probe.want {
				t.Fatalf("result = %s, want %s", got, probe.want)
			}
		})
	}
}

func protocolFixtureKey(protocol, constructor string) checker.ImplementationKey {
	module := "protocols/core.quill"
	switch constructor {
	case "Option":
		module = "quill/prelude"
	case "Array", "int", "string":
		module = "<core>"
	}
	return checker.NewImplementationKey(protocolFixtureID(protocol), checker.DeclarationID{Module: module, Name: constructor})
}

// protocolFixtureID names a protocol the fixture uses. Functor and Monad are core
// protocols; Foldable, Eq and Show are declared by the program.
func protocolFixtureID(protocol string) checker.DeclarationID {
	if protocol == "Functor" || protocol == "Monad" {
		return checker.DeclarationID{Module: "<core>", Name: protocol}
	}
	return checker.DeclarationID{Module: "protocols/core.quill", Name: protocol}
}

func findProtocolDictionary(expression checker.Expr, protocol string) checker.ImplementationKey {
	if expression == nil {
		return checker.ImplementationKey{}
	}
	for _, source := range expression.Info().Dictionaries {
		if implementation, ok := source.(checker.ImplementationDictionary); ok && implementation.Key.Protocol == protocolFixtureID(protocol) {
			return implementation.Key
		}
	}
	switch expression := expression.(type) {
	case *checker.Lambda:
		return findProtocolDictionary(expression.Body, protocol)
	case *checker.Call:
		if found := findProtocolDictionary(expression.Function, protocol); found != (checker.ImplementationKey{}) {
			return found
		}
		for _, argument := range expression.Arguments {
			if found := findProtocolDictionary(argument, protocol); found != (checker.ImplementationKey{}) {
				return found
			}
		}
	case *checker.Construct:
		for _, field := range expression.Fields {
			if found := findProtocolDictionary(field.Value, protocol); found != (checker.ImplementationKey{}) {
				return found
			}
		}
	case *checker.Select:
		return findProtocolDictionary(expression.Value, protocol)
	case *checker.Unary:
		return findProtocolDictionary(expression.Operand, protocol)
	case *checker.Binary:
		if found := findProtocolDictionary(expression.Left, protocol); found != (checker.ImplementationKey{}) {
			return found
		}
		return findProtocolDictionary(expression.Right, protocol)
	case *checker.Match:
		if found := findProtocolDictionary(expression.Value, protocol); found != (checker.ImplementationKey{}) {
			return found
		}
		for _, arm := range expression.Arms {
			if found := findProtocolDictionary(arm.Body, protocol); found != (checker.ImplementationKey{}) {
				return found
			}
		}
	case *checker.Do:
		for _, step := range expression.Steps {
			if found := findProtocolDictionary(step.Value, protocol); found != (checker.ImplementationKey{}) {
				return found
			}
		}
	}
	return checker.ImplementationKey{}
}
