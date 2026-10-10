package inspect

import (
	"encoding/json"
	"strings"
	"testing"

	"quill/internal/emit"
)

func twoFiles() Input {
	return Input{Runtime: "./rt.js", Files: []SourceFile{
		{Name: "lib.quill", Source: "pub greeting = \"hi\"\n"},
		{Name: "app.quill", Source: "main = do {\n  out.printLine(greeting)\n}\nservice out : { printLine: string -> unit }\n"},
	}}
}

// A crash must not end the compiler for its caller: in the WASM build a panic stops the Go
// program, so every later compile in the page would fail with "Go program has already
// exited". It comes back as a Result, holding the shape a consumer always reads.
func TestAPanicBecomesAnInternalDiagnostic(t *testing.T) {
	in := twoFiles()

	r := recovered(in, func(Input) Result { panic("the emitter fell over") })

	if len(r.Diagnostics) != 1 {
		t.Fatalf("diagnostics = %+v", r.Diagnostics)
	}
	d := r.Diagnostics[0]
	if d.Phase != PhaseInternal {
		t.Errorf("phase = %q, want %q", d.Phase, PhaseInternal)
	}
	if !strings.HasPrefix(d.Message, "the compiler crashed: the emitter fell over\n") {
		t.Errorf("message = %q", d.Message)
	}
	if !strings.Contains(d.Message, "inspect.TestAPanicBecomesAnInternalDiagnostic") {
		t.Errorf("message carries no Go stack: %q", d.Message)
	}
	if d.File != "" {
		t.Errorf("file = %q, want no file", d.File)
	}
	if d.Span != (Span{}) {
		t.Errorf("span = %+v, want the zero span", d.Span)
	}
	if len(r.Files) != len(in.Files) {
		t.Fatalf("files = %+v", r.Files)
	}
	for i, f := range r.Files {
		if f.Name != in.Files[i].Name {
			t.Errorf("file %d = %q, want %q", i, f.Name, in.Files[i].Name)
		}
		if f.Parse != nil || f.Checked != nil || f.Emitted != "" || f.SourceMap != "" || len(f.Bindings) != 0 {
			t.Errorf("file %q holds work from the panicking step: %+v", f.Name, f)
		}
	}
	if _, err := json.Marshal(r); err != nil {
		t.Fatal(err)
	}
}

// A step that returns is passed through untouched: the recovery must not cost a clean
// compile its result, nor replace it with an empty one.
func TestRecoveredPassesACleanResultThrough(t *testing.T) {
	in := twoFiles()
	direct := jsonOf(t, Compile(in))

	got := jsonOf(t, recovered(in, func(in Input) Result { return Compile(in) }))

	if got != direct {
		t.Errorf("recovered result = %s, want %s", got, direct)
	}
}

func jsonOf(t *testing.T, r Result) string {
	t.Helper()
	out, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	return string(out)
}

// A refusal is named work the emitter does not do yet. It comes back as its
// reason alone, with no Go stack, because the reason is what the author needs.
func TestARefusalBecomesItsReasonAsAnInternalDiagnostic(t *testing.T) {
	in := twoFiles()

	r := recovered(in, func(Input) Result { panic(emit.Unlowerable{Reason: "checked build: f is emitted as a shared loop"}) })

	if len(r.Diagnostics) != 1 {
		t.Fatalf("diagnostics = %+v", r.Diagnostics)
	}
	if got := r.Diagnostics[0].Message; got != "checked build: f is emitted as a shared loop" {
		t.Errorf("message = %q, want the refusal's reason alone", got)
	}
}
