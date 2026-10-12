package checker

import (
	"slices"
	"testing"

	"quill/internal/syntax"
)

// The rule under test: a brace-less import brings each public name whose
// identity no other brace-less import brings differently. The file's own
// declarations and braced imports take precedence over it.
func TestWildcardImportsBindsUniqueNamesAndReportsAmbiguity(t *testing.T) {
	file, diagnostics := syntax.Parse("main.quill", "import \"a.quill\"\nimport \"b.quill\"\nimport \"c.quill\" { shared }\nimport \"d.quill\"\n")
	if len(diagnostics) != 0 {
		t.Fatal(diagnostics)
	}
	id := func(module, name string) DeclarationID { return DeclarationID{Module: module, Name: name} }
	publicIDs := func(imp *syntax.ImportDecl) map[string]DeclarationID {
		switch imp.Path {
		case "a.quill":
			return map[string]DeclarationID{"shared": id("a.quill", "shared"), "solo": id("a.quill", "solo"), "clash": id("a.quill", "clash")}
		case "b.quill":
			return map[string]DeclarationID{"shared": id("b.quill", "shared"), "local": id("b.quill", "local"), "clash": id("b.quill", "clash")}
		case "d.quill":
			return map[string]DeclarationID{"solo": id("a.quill", "solo")}
		}
		return nil
	}

	brings, ambiguous := wildcardImports(file, map[string]bool{"local": true}, publicIDs)

	var brought []string
	for _, name := range brings[file.Declarations[0].(*syntax.ImportDecl)] {
		brought = append(brought, name.Text)
	}
	if !slices.Equal(brought, []string{"solo"}) {
		t.Fatalf("first import brings %v, want [solo]", brought)
	}
	for _, index := range []int{1, 3} {
		if names := brings[file.Declarations[index].(*syntax.ImportDecl)]; len(names) != 0 {
			t.Fatalf("import %d brings %v, want nothing: solo is already bound by the first import", index, names)
		}
	}
	if !slices.Equal(ambiguous["clash"], []string{"a.quill", "b.quill"}) || len(ambiguous) != 1 {
		t.Fatalf("ambiguous = %v, want only clash from a.quill and b.quill", ambiguous)
	}
}
