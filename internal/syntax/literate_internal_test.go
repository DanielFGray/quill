package syntax

import (
	"math/rand"
	"strings"
	"testing"
)

func TestLiterateSourcePreservesByteLength(t *testing.T) {
	source := "Heading\r\n```quill\r\nx = 1\r\n```\r\n"
	masked, diagnostics := literateSource("x.quill.md", source)
	if len(diagnostics) != 0 {
		t.Fatalf("diagnostics: %v", diagnostics)
	}
	if len(masked) != len(source) {
		t.Fatalf("masked length is %d, source length is %d", len(masked), len(source))
	}
	for i, b := range []byte(source) {
		if b == '\n' || b == '\r' {
			if masked[i] != b {
				t.Fatalf("line break at byte %d changed from %q to %q", i, b, masked[i])
			}
		}
	}
}

func TestLiterateFenceDoesNotNest(t *testing.T) {
	source := "```quill\n```quill\na = 1\n````\n"
	masked, diagnostics := literateSource("x.quill.md", source)
	if len(diagnostics) != 0 {
		t.Fatalf("diagnostics: %v", diagnostics)
	}
	if !strings.Contains(masked, "```quill\na = 1") {
		t.Fatalf("inner fence opener was removed from code: %q", masked)
	}
}

func TestLiterateSourceBlanksEachInitialBOMByte(t *testing.T) {
	source := "\xef\xbb\xbf```quill\nx = 1\n```\n"
	output, diagnostics := literateSource("bom.quill.md", source)
	if len(diagnostics) != 0 {
		t.Fatalf("diagnostics: %v", diagnostics)
	}
	if len(output) != len(source) || output[:3] != "   " {
		t.Fatalf("BOM output prefix or length is wrong: %q", output[:min(3, len(output))])
	}
}

func TestLiterateSourcePreservesLengthAndNewlineOffsetsForGeneratedLayouts(t *testing.T) {
	random := rand.New(rand.NewSource(20261009))
	lines := []string{
		"heading", "- prose", "```quill", "  ```quill \t", "```text", "````",
		"~~~", "~~~~text", "<!--", "comment -->", "x = 1", "-->", "```", "   ~~~ \t",
	}
	for sample := range 500 {
		var source strings.Builder
		for line := 0; line < random.Intn(40)+1; line++ {
			source.WriteString(lines[random.Intn(len(lines))])
			if random.Intn(2) == 0 {
				source.WriteString("\r\n")
			} else {
				source.WriteByte('\n')
			}
		}
		input := source.String()
		output, _ := literateSource("generated.quill.md", input)
		if len(output) != len(input) {
			t.Fatalf("sample %d: output length %d, input length %d", sample, len(output), len(input))
		}
		for offset, b := range []byte(input) {
			if b == '\n' && output[offset] != '\n' {
				t.Fatalf("sample %d: newline at offset %d moved", sample, offset)
			}
		}
	}
}
