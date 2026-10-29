package syntax

import "testing"

func TestEmbeddedStdlibModules(t *testing.T) {
	for _, name := range []string{"quill/concurrency", "quill/resource", "quill/ordered_map"} {
		file, ok := EmbeddedModule(name)
		if !ok || file.Name != name {
			t.Errorf("EmbeddedModule(%q) = %v, %v; want a module of that name", name, file, ok)
		}
		if !EmbeddedName(name) || !BuiltinFile(name) {
			t.Errorf("%q is not reported as embedded and builtin", name)
		}
	}
	for _, name := range []string{"quill/semaphore_test", "quill/missing", "quill/", "quill/a/b", "quill/resource.quill", "stdlib/resource"} {
		if _, ok := EmbeddedModule(name); ok || EmbeddedName(name) {
			t.Errorf("%q is a module; a test file, a missing name and a path are not", name)
		}
	}
}
