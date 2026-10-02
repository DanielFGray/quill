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
	path := filepath.Join("..", "..", "examples", name+".quill")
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
	entries, err := filepath.Glob(filepath.Join("..", "..", "examples", "*.quill"))
	if err != nil || len(entries) == 0 {
		t.Fatalf("examples: %v %v", entries, err)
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
	if f := caps[0].Fields; len(f) != 1 || f[0].Name != "readFile" || f[0].Arity != 1 || f[0].Type != "string -> string" {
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
		{Name: "lib.quill", Source: "foreign readFile : string -> { file: { readFile: string -> bytes } }\npub load = path -> readFile(path)\n"},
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
