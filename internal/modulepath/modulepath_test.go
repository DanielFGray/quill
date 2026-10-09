package modulepath

import "testing"

func TestResolve(t *testing.T) {
	cases := []struct {
		name     string
		importer string
		path     string
		want     string
	}{
		{"root import stays", "entry.quill", "lib/a.quill", "lib/a.quill"},
		{"nested import joins its importer", "lib/a.quill", "b.quill", "lib/b.quill"},
		{"spellings clean to one identity", "entry.quill", "lib/./b.quill", "lib/b.quill"},
		{"dot segments clean", "lib/a.quill", "./b.quill", "lib/b.quill"},
		{"absolute import stays absolute", "lib/a.quill", "/shared/x.quill", "/shared/x.quill"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := Resolve(c.importer, c.path); got != c.want {
				t.Fatalf("Resolve(%q, %q) = %q, want %q", c.importer, c.path, got, c.want)
			}
		})
	}
}

func TestStem(t *testing.T) {
	cases := []struct {
		name  string
		input string
		want  string
	}{
		{"plain Quill module", "lib.quill", "lib"},
		{"literate Quill module", "lib.quill.md", "lib"},
		{"other suffix", "lib.md", "lib.md"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := Stem(c.input); got != c.want {
				t.Fatalf("Stem(%q) = %q, want %q", c.input, got, c.want)
			}
		})
	}
}
