package inspect

import "testing"

func TestEmbeddedModulesJoinVirtualSourceOutput(t *testing.T) {
	r := Compile(Input{Runtime: "runtime/js/index.js", Files: []SourceFile{{Name: "project/main.quill", Source: `import "quill/prelude"
main = ok("str" / "")`}}})
	if len(r.Diagnostics) != 0 || len(r.Files) != 2 {
		t.Fatalf("compile: %+v", r.Diagnostics)
	}
	if r.Files[0].Module != "main.js" || r.Files[1].Module != "quill/prelude.js" || r.Files[1].Emitted == "" {
		t.Fatalf("output modules: %+v", r.Files)
	}
	plain := Compile(Input{Runtime: "runtime/js/index.js", Files: []SourceFile{{Name: "project/main.quill", Source: "main = ok(2 * 3)"}}})
	if len(plain.Diagnostics) != 0 || len(plain.Files) != 1 {
		t.Fatalf("unimported module added: %+v", plain)
	}
}
