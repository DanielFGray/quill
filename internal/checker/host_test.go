package checker

import (
	"strings"
	"testing"

	"quill/internal/syntax"
)

// S29: a browser build refuses a module that needs a server host, at the import that
// brings the need into a module the author wrote, and a server build accepts it.
func TestBrowserBuildRefusesServerHostModules(t *testing.T) {
	sources := map[string]string{
		"/app/main.quill":   "import \"./lib.quill\" { f }\nmain = f(())\n",
		"/app/lib.quill":    "import \"quill/process\" { Command }\npub f : unit -> Effect<never, never, unit>\nf = u -> ok(())\n",
		"/app/direct.quill": "import foreign js \"node:os\" { hostname : unit -> string }\npub g : unit -> string\ng = u -> hostname(())\n",
		"/app/web.quill":    "import foreign js global { now : unit -> float as \"Date.now\" }\nimport \"quill/stream\" { fromArray }\npub h : unit -> float\nh = u -> now(())\n",
	}
	var files []*syntax.File
	for name, source := range sources {
		file, parseErrors := syntax.Parse(name, source)
		if len(parseErrors) > 0 {
			t.Fatalf("%s: %v", name, parseErrors)
		}
		files = append(files, file)
	}

	_, server := Config{}.CheckAll(files)
	for _, d := range server {
		if strings.Contains(d.Message, "S29") {
			t.Errorf("a server build reported %s: %s", d.File, d.Message)
		}
	}

	_, browser := Config{Host: HostBrowser}.CheckAll(files)
	var got []string
	for _, d := range browser {
		if strings.Contains(d.Message, "S29") {
			got = append(got, d.File+": "+d.Message)
		}
	}
	want := []string{
		"/app/direct.quill: S29: node:os is a node built-in, which needs a server host (node or bun), and this build is for the browser",
		"/app/lib.quill: S29: quill/process needs a server host (node or bun), and this build is for the browser",
		"/app/main.quill: S29: ./lib.quill needs a server host (node or bun), and this build is for the browser",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("browser build reported\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}
