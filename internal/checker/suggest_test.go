package checker

import (
	"testing"

	"quill/internal/syntax"
)

func TestSuggestNameDistanceLimitsTiesAndMisses(t *testing.T) {
	cases := []struct {
		want       string
		candidates []string
		got        string
	}{
		{"lenght", []string{"length"}, "length"},
		{"ab", []string{"ac", "ad"}, ""},       // length 2: a third is 0
		{"abc", []string{"abd", "abx"}, "abd"}, // length 3: distance 1 only; tie → sorted first
		{"abcd", []string{"abxd"}, "abxd"},     // length 4: max 1
		{"abcd", []string{"axyd"}, ""},         // distance 2 > floor(4/3)
		{"lenght", []string{"longer", "length"}, "length"},
		{"test", []string{"tost", "tast"}, "tast"}, // tie → sorted order
		{"zzzzzz", []string{"length", "string"}, ""},
		{"Nope", []string{"Note", "Node", "int"}, "Node"},
	}
	for _, c := range cases {
		if got := suggestName(c.want, c.candidates); got != c.got {
			t.Errorf("suggestName(%q, %v) = %q, want %q", c.want, c.candidates, got, c.got)
		}
	}
}

func TestDamerauLevenshteinTransposition(t *testing.T) {
	if got := damerauLevenshtein("lenght", "length"); got != 1 {
		t.Fatalf("damerauLevenshtein(lenght, length) = %d, want 1", got)
	}
}

// An ambiguous import says which imports collide; a close name in scope must
// not replace that with a suggestion.
func TestAmbiguousImportWinsOverSuggestion(t *testing.T) {
	one := parseModule(t, "one.quill", "pub answer = 1\n")
	other := parseModule(t, "other.quill", "pub answer = 2\n")
	app := parseModule(t, "app.quill", "import \"one.quill\"\nimport \"other.quill\"\nanswers = 3\nx = answer\n")
	_, diags := CheckAll([]*syntax.File{one, other, app})
	if !diagnosticsContain(diags, "S15") || diagnosticsContain(diags, "did you mean") {
		t.Fatalf("want the S15 message and no suggestion, got %v", diags)
	}
}
