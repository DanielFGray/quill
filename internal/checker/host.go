package checker

import (
	"cmp"
	"slices"
	"strings"

	"quill/internal/modulepath"
	"quill/internal/syntax"
)

// Host is the JavaScript host a build's modules run in (design.md#server-host).
type Host string

const (
	// HostServer is node or bun, which has the node: built-in modules. It is the zero
	// value because the command line builds and tests for node.
	HostServer Host = ""
	// HostBrowser has no node: built-ins. The playground builds for it.
	HostBrowser Host = "browser"
)

// serverHostNote names the hosts a node: built-in module runs in.
const serverHostNote = "a server host (node or bun), and this build is for the browser"

// hostDiagnostics reports S29 for a browser build: a module that needs a server host
// cannot load there. A module needs one when a foreign block imports a node: built-in,
// or when it imports a module that needs one. The report stands at the import that
// brings the need into a module the author wrote, so an import of quill/process names
// quill/process and not the node: block inside it, which the author cannot see.
//
// order lists every module after the modules it imports, so one pass settles each
// module's need before any importer reads it. The reports follow order, which is a
// topological order and not a fixed one, so they are sorted by module and position.
func hostDiagnostics(host Host, byPath map[string]*syntax.File, order []string) []Diagnostic {
	if host != HostBrowser {
		return nil
	}
	needsServer := map[string]bool{}
	var diagnostics []Diagnostic
	for _, path := range order {
		file := byPath[path]
		if file == nil {
			continue
		}
		_, embedded := syntax.EmbeddedModule(path)
		for _, declaration := range file.Declarations {
			cause, span := serverHostCause(path, declaration, needsServer)
			if cause == "" {
				continue
			}
			needsServer[path] = true
			if !embedded {
				diagnostics = append(diagnostics, Diagnostic{File: path, Span: span, Name: "import", Message: "S29: " + cause})
			}
		}
	}
	slices.SortStableFunc(diagnostics, func(a, b Diagnostic) int {
		return cmp.Or(cmp.Compare(a.File, b.File), cmp.Compare(a.Span.Start.Offset, b.Span.Start.Offset))
	})
	return diagnostics
}

// serverHostCause says why one declaration of the module at path needs a server host,
// or answers "" when it does not.
func serverHostCause(path string, declaration syntax.Decl, needsServer map[string]bool) (string, syntax.Span) {
	switch d := declaration.(type) {
	case *syntax.ForeignDecl:
		if !d.Global && strings.HasPrefix(d.Path, "node:") {
			return d.Path + " is a node built-in, which needs " + serverHostNote, d.Span
		}
	case *syntax.ImportDecl:
		if needsServer[modulepath.Resolve(path, d.Path)] {
			return d.Path + " needs " + serverHostNote, d.Span
		}
	}
	return "", syntax.Span{}
}
