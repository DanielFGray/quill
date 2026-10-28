package emit

import (
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"

	"quill/internal/syntax"
	"quill/internal/types"
)

func TestVLQKnownValues(t *testing.T) {
	// Values from the ECMA-426 examples and the base64 VLQ definition.
	for n, want := range map[int]string{0: "A", 1: "C", -1: "D", 15: "e", -15: "f", 16: "gB", -16: "hB", 123: "2H", 1024: "ggC"} {
		var b strings.Builder
		vlq(&b, n)
		if b.String() != want {
			t.Errorf("vlq(%d) = %q, want %q", n, b.String(), want)
		}
	}
}

func TestColumnsAreUTF16CodeUnits(t *testing.T) {
	// "😀" is one rune, four UTF-8 bytes and two UTF-16 code units.
	source := "a😀b\nc"
	origin := indexOrigin(Origin{Name: "m.quill", Source: source})
	// The b: rune column 3 (one-based), byte offset 5, UTF-16 column 3.
	line, col, ok := origin.position(syntax.Position{Line: 1, Column: 3, Offset: 5})
	if !ok || line != 0 || col != 3 {
		t.Errorf("position of b = %d:%d ok=%v, want 0:3", line, col, ok)
	}
	line, col, ok = origin.position(syntax.Position{Line: 2, Column: 1, Offset: 7})
	if !ok || line != 1 || col != 0 {
		t.Errorf("position of c = %d:%d ok=%v, want 1:0", line, col, ok)
	}

	w := newWriter(&Origin{Name: "m.quill", Source: source})
	w.str("😀\nx😀")
	if w.line != 1 || w.col != 3 {
		t.Errorf("writer is at %d:%d, want 1:3", w.line, w.col)
	}
}

func TestEmitModuleJavaScriptMatchesEmit(t *testing.T) {
	source, err := os.ReadFile("../../testdata/e-error-row-partial.quill")
	if err != nil {
		t.Fatal(err)
	}
	program := checkSource(t, "e.quill", string(source))
	module := EmitModule(program, "./rt.js", Origin{Name: "e.quill", Source: string(source)}, Options{})
	if module.JS != Emit(program, "./rt.js") {
		t.Fatal("recording a source map changed the emitted JavaScript")
	}
	if module.Map == nil || module.Map.Version != 3 || module.Map.Mappings == "" {
		t.Fatalf("map = %+v", module.Map)
	}
}

func TestPrimitivesMapToTheirQuillNodes(t *testing.T) {
	read := func(path string) string {
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	source := read("../../testdata/e-error-row-partial.quill")
	program := checkSource(t, "e.quill", source)
	module := EmitModule(program, "./rt.js", Origin{Name: "e.quill", Source: source, Declarations: declarations(t, source)}, Options{})
	segments := decodeMappings(t, module.Map.Mappings)

	js := module.JS
	base := 0
	lines := strings.Split(source, "\n")
	atSource := func(line, col int) string { return lines[line][col:] }

	// A Fail is either the error the example raises, or the fallthrough of the
	// match, which maps to the match because no arm took the failure.
	want := map[string][]string{"Fail": {"err(", "match"}, "Catch": {"match"}, "Service": {"file.readFile"}}
	found := map[string]int{}
	for _, m := range regexp.MustCompile(`\$(Fail|Catch|Service)\(`).FindAllStringSubmatchIndex(js, -1) {
		name := js[m[2]:m[3]]
		pos := base + m[0]
		line := strings.Count(module.JS[:pos], "\n")
		col := pos - (strings.LastIndex(module.JS[:pos], "\n") + 1)
		seg, ok := segments[[2]int{line, col}]
		if !ok {
			t.Errorf("%s at %d:%d has no mapping", name, line, col)
			continue
		}
		got := atSource(seg[0], seg[1])
		if !slices.ContainsFunc(want[name], func(prefix string) bool { return strings.HasPrefix(got, prefix) }) {
			t.Errorf("%s at %d:%d maps to %q, want text starting %q", name, line, col, got, want[name])
		}
		found[name]++
	}
	for name := range want {
		if found[name] == 0 {
			t.Errorf("the example has no %s call to check", name)
		}
	}
}

func TestRenamedReservedBindingMapsToItsDeclaration(t *testing.T) {
	source := "pub static : int\nstatic = 7\n"
	program := checkSource(t, "reserved.quill", source)
	module := EmitModule(program, "./rt.js", Origin{Name: "reserved.quill", Source: source, Declarations: declarations(t, source)}, Options{})
	generated := strings.Index(module.JS, "const $static")
	if generated < 0 {
		t.Fatalf("emitted module has no renamed binding:\n%s", module.JS)
	}
	line := strings.Count(module.JS[:generated], "\n")
	col := generated - strings.LastIndex(module.JS[:generated], "\n") - 1
	got, ok := decodeMappings(t, module.Map.Mappings)[[2]int{line, col}]
	if !ok {
		t.Fatalf("renamed binding at %d:%d has no source mapping", line, col)
	}
	want := declarations(t, source)["static"].Start
	if got != [2]int{want.Line - 1, want.Column - 1} {
		t.Fatalf("renamed binding maps to %d:%d, want declaration at %d:%d", got[0]+1, got[1]+1, want.Line, want.Column)
	}
}

func declarations(t *testing.T, source string) map[string]syntax.Span {
	t.Helper()
	file, diags := syntax.Parse("e.quill", source)
	if len(diags) > 0 {
		t.Fatal(diags)
	}
	spans := map[string]syntax.Span{}
	for _, d := range file.Declarations {
		switch d := d.(type) {
		case *syntax.ValueDecl:
			spans[d.Name] = d.Span
		case *syntax.ServiceDecl:
			record := d.Type.(types.RecordType)
			for row := record.Row(); ; {
				method, ok := row.(types.RowExtend)
				if !ok {
					break
				}
				spans[method.Label] = d.Span
				row = method.Tail()
			}
		}
	}
	return spans
}

// decodeMappings reads a "mappings" field back into segments keyed by generated
// (line, column); each value is the original (line, column).
func decodeMappings(t *testing.T, mappings string) map[[2]int][2]int {
	t.Helper()
	digit := func(c byte) int { return strings.IndexByte(base64Digits, c) }
	out := map[[2]int][2]int{}
	srcLine, srcCol := 0, 0
	for line, text := range strings.Split(mappings, ";") {
		genCol := 0
		for _, segment := range strings.Split(text, ",") {
			if segment == "" {
				continue
			}
			var fields []int
			value, shift := 0, 0
			for i := 0; i < len(segment); i++ {
				d := digit(segment[i])
				if d < 0 {
					t.Fatalf("bad base64 digit %q", segment[i])
				}
				value |= (d & 31) << shift
				shift += 5
				if d&32 == 0 {
					n := value >> 1
					if value&1 == 1 {
						n = -n
					}
					fields = append(fields, n)
					value, shift = 0, 0
				}
			}
			if len(fields) != 4 {
				t.Fatalf("segment %q has %d fields, want 4", segment, len(fields))
			}
			genCol += fields[0]
			srcLine += fields[2]
			srcCol += fields[3]
			out[[2]int{line, genCol}] = [2]int{srcLine, srcCol}
		}
	}
	return out
}
