package inspect

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func compileExample(t *testing.T, name string) Result {
	t.Helper()
	path := filepath.Join("..", "..", "testdata", name+".quill")
	source, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return Compile(Input{Files: []SourceFile{{Name: name + ".quill", Source: string(source)}}, Runtime: "./rt.js"})
}

func binding(t *testing.T, r Result, name string) Binding {
	t.Helper()
	for _, b := range r.Files[0].Bindings {
		if b.Name == name {
			return b
		}
	}
	t.Fatalf("no binding %q in %+v", name, r.Files[0].Bindings)
	return Binding{}
}

func TestEveryExampleCompilesThroughTheBridge(t *testing.T) {
	entries, err := filepath.Glob(filepath.Join("..", "..", "testdata", "*.quill"))
	if err != nil || len(entries) == 0 {
		t.Fatalf("testdata: %v %v", entries, err)
	}
	for _, path := range entries {
		name := strings.TrimSuffix(filepath.Base(path), ".quill")
		t.Run(name, func(t *testing.T) {
			r := compileExample(t, name)
			f := r.Files[0]
			if f.Parse == nil || len(f.Parse.Children) == 0 {
				t.Fatalf("no parse tree")
			}
			if len(r.Diagnostics) == 0 && (f.Checked == nil || f.Emitted == "") {
				t.Fatalf("clean file lacks checked tree or emitted JS")
			}
			if len(r.Diagnostics) != 0 && f.Emitted != "" {
				t.Fatalf("emitted JS despite diagnostics")
			}
			if _, err := json.Marshal(r); err != nil {
				t.Fatal(err)
			}
		})
	}
}

// The playground compiles whatever a person types, so every regress file, accepted
// or rejected, must come back through the bridge as a result rather than a panic: a
// panic in the WASM build ends the compiler for the rest of the page's session.
func TestEveryRegressFileCompilesThroughTheBridge(t *testing.T) {
	entries, err := filepath.Glob(filepath.Join("..", "..", "regress", "*.quill"))
	if err != nil || len(entries) == 0 {
		t.Fatalf("regress: %v %v", entries, err)
	}
	for _, path := range entries {
		name := filepath.Base(path)
		t.Run(strings.TrimSuffix(name, ".quill"), func(t *testing.T) {
			source, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			r := Compile(Input{Files: []SourceFile{{Name: name, Source: string(source)}}, Runtime: "./rt.js"})
			f := r.Files[0]
			hasMain := f.Parse != nil && slices.ContainsFunc(f.Parse.Children, func(child *Node) bool { return child.Kind == "main" })
			if len(r.Diagnostics) == 0 && hasMain && (f.Checked == nil || f.Emitted == "") {
				t.Fatalf("clean regression with main lacks checked tree or emitted JS")
			}
			if len(r.Diagnostics) != 0 && f.Emitted != "" {
				t.Fatalf("emitted JS despite diagnostics")
			}
			if _, err := json.Marshal(r); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestPartialErrorRowSplitsTagsAndCapabilities(t *testing.T) {
	r := compileExample(t, "e-error-row-partial")
	if len(r.Diagnostics) != 0 {
		t.Fatalf("diagnostics: %+v", r.Diagnostics)
	}
	load := binding(t, r, "load")
	if load.Effect == nil {
		t.Fatalf("load is not an Effect: %s", load.Type)
	}
	if load.Effect.Arity != 1 {
		t.Errorf("arity = %d", load.Effect.Arity)
	}
	if want := []string{"NoSuchFile", "ParseError"}; !slices.Equal(load.Effect.E.Tags, want) {
		t.Errorf("E tags = %v, want %v", load.Effect.E.Tags, want)
	}
	caps := load.Effect.R.Capabilities
	if len(caps) != 1 || caps[0].Label != "file" {
		t.Fatalf("R = %+v", load.Effect.R)
	}
	if f := caps[0].Fields; len(f) != 1 || f[0].Name != "readFile" || f[0].Type != "string -> string" || !slices.Equal(f[0].Params, []string{"string"}) || f[0].Result != "string" {
		t.Errorf("file fields = %+v", f)
	}
}

func TestFinalizedMainHasEmptyErrorRow(t *testing.T) {
	r := compileExample(t, "f-finalized")
	main := binding(t, r, "main")
	if main.Effect == nil {
		t.Fatalf("main is not an Effect: %s", main.Type)
	}
	if len(main.Effect.E.Tags) != 0 || main.Effect.E.Tail != "" {
		t.Errorf("main E = %+v", main.Effect.E)
	}
}

func TestRejectedExamplesProduceSpannedCheckDiagnostics(t *testing.T) {
	for _, name := range []string{"g-rejected", "h-non-exhaustive-match"} {
		t.Run(name, func(t *testing.T) {
			r := compileExample(t, name)
			if len(r.Diagnostics) == 0 {
				t.Fatal("no diagnostics")
			}
			for _, d := range r.Diagnostics {
				if d.Phase != PhaseCheck || d.File != name+".quill" || d.Message == "" {
					t.Errorf("diagnostic = %+v", d)
				}
				if d.Span.Start.Line == 0 || d.Span.End.Offset <= d.Span.Start.Offset {
					t.Errorf("diagnostic lacks a real span: %+v", d.Span)
				}
			}
			if r.Files[0].Emitted != "" {
				t.Error("emitted JS despite diagnostics")
			}
		})
	}
}

func TestParseErrorIsReportedAndStopsChecking(t *testing.T) {
	r := Compile(Input{Files: []SourceFile{{Name: "bad.quill", Source: "x = = 1\n"}}})
	if len(r.Diagnostics) == 0 || r.Diagnostics[0].Phase != PhaseParse {
		t.Fatalf("diagnostics = %+v", r.Diagnostics)
	}
	if r.Files[0].Checked != nil || r.Files[0].Emitted != "" {
		t.Error("checked a file that did not parse")
	}
}

func TestModuleRowsAcrossImports(t *testing.T) {
	r := Compile(Input{Runtime: "./rt.js", Files: []SourceFile{
		{Name: "lib.quill", Source: "pub service file : { readFile: string -> bytes }\npub load = path -> file.readFile(path)\n"},
		{Name: "app.quill", Source: "import \"lib.quill\" { load }\nmain = do {\n  load(\"in.txt\")\n}\n"},
	}})
	if len(r.Diagnostics) != 0 {
		t.Fatalf("diagnostics: %+v", r.Diagnostics)
	}
	lib, app := r.Files[0], r.Files[1]
	if len(lib.PublicRow.Capabilities) != 1 || lib.PublicRow.Capabilities[0].Label != "file" {
		t.Errorf("lib PublicRow = %+v", lib.PublicRow)
	}
	if len(app.Requirements.Capabilities) != 1 || app.Requirements.Capabilities[0].Label != "file" {
		t.Errorf("app Requirements = %+v", app.Requirements)
	}
	if lib.Emitted == "" || app.Emitted == "" {
		t.Error("clean set lacks emitted JS")
	}
}

// A namespaced name is one node whose span covers the qualifier, so a hover over it shows
// the name as written with the member's type, the import binds it under its qualified
// name, and the namespace node covers only the namespace (design.md#namespace-imports).
func TestNamespacedNameIsOneHoverableNode(t *testing.T) {
	app := "import \"lib.quill\" as Lib\ntwice = n -> Lib.double(Lib.double(n))\n"
	r := Compile(Input{Runtime: "./rt.js", Files: []SourceFile{
		{Name: "lib.quill", Source: "pub double : int -> int\ndouble = n -> n * 2\n"},
		{Name: "app.quill", Source: app},
	}})
	if len(r.Diagnostics) != 0 {
		t.Fatalf("diagnostics: %+v", r.Diagnostics)
	}
	namespaces := nodesWhere(r.Files[1].Parse, func(n *Node) bool { return n.Role == "namespace" })
	if len(namespaces) != 1 || app[namespaces[0].Span.Start.Offset:namespaces[0].Span.End.Offset] != "Lib" {
		t.Errorf("the import's namespace nodes are %+v, want one that covers Lib", namespaces)
	}
	names := nodesWhere(r.Files[1].Checked, func(n *Node) bool { return n.Kind == "name" && n.Text == "Lib.double" })
	if len(names) != 2 {
		t.Fatalf("found %d Lib.double nodes, want 2", len(names))
	}
	for _, n := range names {
		if written := app[n.Span.Start.Offset:n.Span.End.Offset]; written != "Lib.double" || n.Type != "int -> int" {
			t.Errorf("node covers %q with type %q, want \"Lib.double\" with int -> int", written, n.Type)
		}
	}
	var imported []string
	for _, b := range r.Files[1].Bindings {
		if b.Imported {
			imported = append(imported, b.Name)
		}
	}
	if !slices.Equal(imported, []string{"Lib.double"}) {
		t.Errorf("imported bindings = %v, want [Lib.double]", imported)
	}
}

// A binding's span is its declaration's span, the same one its node in the checked tree has.
func TestBindingSpanIsTheDeclarationSpan(t *testing.T) {
	r := Compile(Input{Runtime: "./rt.js", Files: []SourceFile{
		{Name: "lib.quill", Source: "pub greeting = \"hi\"\n"},
		{Name: "app.quill", Source: "import \"lib.quill\" { greeting }\nanswer = 40 + 2\nmain = do {\n  out.printLine(greeting)\n}\nservice out : { printLine: string -> unit }\n"},
	}})
	if len(r.Diagnostics) != 0 {
		t.Fatalf("diagnostics: %+v", r.Diagnostics)
	}
	app := r.Files[1]
	nodes := map[string]*Node{}
	for _, n := range app.Checked.Children {
		nodes[n.Text] = n
	}
	for _, b := range app.Bindings {
		if b.Imported {
			if b.Span != nil || nodes[b.Name] != nil {
				t.Errorf("imported %s has a span or a checked node in the importing file", b.Name)
			}
			continue
		}
		node := nodes[b.Name]
		if node == nil || b.Span == nil {
			t.Fatalf("%s: node %v span %v", b.Name, node, b.Span)
		}
		if *b.Span != node.Span {
			t.Errorf("%s: binding span %+v, checked node span %+v", b.Name, *b.Span, node.Span)
		}
		if b.Name == "answer" && *b.Span == node.Children[0].Span {
			t.Errorf("answer: span is the body's span %+v, not the declaration's", *b.Span)
		}
	}
}

func TestCleanFileCarriesASourceMapAndTheRowsOfItsEffectNodes(t *testing.T) {
	r := compileExample(t, "e-error-row-partial")
	f := r.Files[0]
	var m struct {
		Version        int      `json:"version"`
		Sources        []string `json:"sources"`
		SourcesContent []string `json:"sourcesContent"`
		Mappings       string   `json:"mappings"`
	}
	if err := json.Unmarshal([]byte(f.SourceMap), &m); err != nil {
		t.Fatalf("sourceMap is not JSON: %v", err)
	}
	if m.Version != 3 || !slices.Equal(m.Sources, []string{"e-error-row-partial.quill"}) || len(m.SourcesContent) != 1 || m.Mappings == "" {
		t.Errorf("map = %+v", m)
	}

	// The match's scrutinee still carries ParseError and NoSuchFile; the match
	// itself, after the handled tag, carries the residual.
	matches := nodesWhere(f.Checked, func(n *Node) bool { return n.Kind == "match" && n.Effect != nil })
	if len(matches) == 0 {
		t.Fatal("no checked match node carries an effect")
	}
	partial := matches[len(matches)-1]
	if want := []string{"NoSuchFile"}; !slices.Equal(partial.Effect.E.Tags, want) {
		t.Errorf("match E = %v, want %v", partial.Effect.E.Tags, want)
	}
	if scrutinee := partial.Children[0]; scrutinee.Effect == nil || len(scrutinee.Effect.E.Tags) != 2 {
		t.Errorf("scrutinee effect = %+v", scrutinee.Effect)
	}
}

func TestDirtyFileHasNoSourceMap(t *testing.T) {
	r := compileExample(t, "g-rejected")
	if r.Files[0].SourceMap != "" {
		t.Error("a file with diagnostics has a source map")
	}
}

// nodesWhere lists the nodes of tree that satisfy keep, in preorder.
func nodesWhere(tree *Node, keep func(*Node) bool) []*Node {
	var found []*Node
	var walk func(*Node)
	walk = func(n *Node) {
		if keep(n) {
			found = append(found, n)
		}
		for _, child := range n.Children {
			walk(child)
		}
	}
	walk(tree)
	return found
}
