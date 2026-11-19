package emit

import (
	"os"
	"path/filepath"
	"testing"

	"quill/internal/checker"
	"quill/internal/syntax"
)

// pureGoldens pairs each hand-written design.md#type-directed-emission target with the source it mirrors.
// The emitter must reproduce these byte for byte: each golden pins the JavaScript
// a program gets, and emitted code is chosen for runtime speed and bundle size
// first, so a diff here is a change in what a program costs and not only in how it
// reads. A form that reads better and costs more is the wrong form here.
var pureGoldens = []struct {
	golden string
	source string
}{
	{"d-adt-match.js", "../../testdata/d-adt-match.quill"},
	{"emit-call-conventions.js", "../../regress/emit-call-conventions.quill"},
	{"emit-foreign-members.js", "../../regress/emit-foreign-members.quill"},
	{"emit-hazard-order.js", "../../regress/emit-hazard-order.quill"},
	{"effect-mutual-recursion.js", "../../regress/effect-mutual-recursion.quill"},
	{"emit-constructor-field-collision.js", "../../regress/emit-constructor-field-collision.quill"},
	{"b-do-block.js", "../../testdata/b-do-block.quill"},
	{"f-finalized.js", "../../testdata/f-finalized.quill"},
	{"j-do-failure.js", "../../testdata/j-do-failure.quill"},
	{"service-callback.js", "../../regress/emit-service-callback.quill"},
	{"emit-array-prelude.js", "../../regress/emit-array-prelude.quill"},
	{"option-doubled.js", "../../regress/emit-option-doubled.quill"},
	{"option-map.js", "../../regress/option-map.quill"},
	{"range-fold.js", "../../regress/range-fold.quill"},
	{"operator-specialise-sum.js", "../../regress/operator-specialise-sum.quill"},
	{"operator-primitive-multiply.js", "../../regress/operator-primitive-multiply.quill"},
	{"emit-tuples.js", "../../regress/emit-tuples.quill"},
	{"emit-unreachable.js", "../../regress/emit-unreachable.quill"},
	// Recursion without `stacksafe` emits no depth argument, generator copy or driver; the golden
	// was written by the emitter before stacksafe existed.
	{"unmarked-mutual.js", "testdata/unmarked-mutual.quill"},
}

// goldenRuntimeSpecifier is the specifier the goldens' import lines are written
// against: the golden directory's relative path to the runtime.
const goldenRuntimeSpecifier = "../../../../runtime/js/index.js"

// TestPureGoldensMatchByteForByte emits each pure source and compares it with
// its hand-written golden. consumer.js is not listed: it is a JavaScript
// consumer of d-adt-match.js, written by hand, with no Quill source.
func TestPureGoldensMatchByteForByte(t *testing.T) {
	for _, golden := range pureGoldens {
		t.Run(golden.golden, func(t *testing.T) {
			want, err := os.ReadFile(filepath.Join("testdata", "golden", golden.golden))
			if err != nil {
				t.Fatal(err)
			}
			source, err := os.ReadFile(golden.source)
			if err != nil {
				t.Fatal(err)
			}
			file, parseErrors := syntax.Parse(golden.source, string(source))
			if len(parseErrors) != 0 {
				t.Fatalf("parse: %v", parseErrors)
			}
			program, diagnostics := checker.Check(file)
			if len(diagnostics) != 0 {
				t.Fatalf("check: %v", diagnostics)
			}
			got := Emit(program, goldenRuntimeSpecifier)
			if string(want) != got {
				t.Errorf("emitted module differs from the golden:\n%s", firstDifference(string(want), got))
			}
		})
	}
}

// firstDifference names the first differing line pair, which is enough to see
// where an emission drifted from its target.
func firstDifference(want, got string) string {
	wantLines, gotLines := splitLines(want), splitLines(got)
	for i := 0; i < len(wantLines) || i < len(gotLines); i++ {
		var w, g string
		if i < len(wantLines) {
			w = wantLines[i]
		}
		if i < len(gotLines) {
			g = gotLines[i]
		}
		if w != g {
			return "line " + itoa(i+1) + ":\n  golden: " + w + "\n  emitted: " + g
		}
	}
	return "(files compare equal)"
}

func splitLines(text string) []string {
	var lines []string
	start := 0
	for i := 0; i < len(text); i++ {
		if text[i] == '\n' {
			lines = append(lines, text[start:i])
			start = i + 1
		}
	}
	if start < len(text) {
		lines = append(lines, text[start:])
	}
	return lines
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var digits []byte
	for n > 0 {
		digits = append([]byte{byte('0' + n%10)}, digits...)
		n /= 10
	}
	return string(digits)
}
