package checker

import (
	"maps"
	"slices"
	"strconv"
	"strings"

	"quill/internal/syntax"
)

// checkedDeclarations lists the declarations a file is checked with: the prelude
// merged ahead of the file's own declarations. Its names are declared locally.
func checkedDeclarations(file *syntax.File) []syntax.Decl {
	return append(slices.Clone(syntax.Prelude()), file.Declarations...)
}

// wildcardImports decides which names each import without braces brings into
// file, and which names two such imports bring at different identities. An
// import without braces brings every public name of its target, except a name
// the file declares itself or names in a braced import: those win. A name that
// two imports bring at different identities is ambiguous, is bound by neither,
// and a use of it is an error (S15). publicIDs gives, for one import, each name
// its target exports with the identity the target declares it under.
func wildcardImports(file *syntax.File, local map[string]bool, publicIDs func(*syntax.ImportDecl) map[string]DeclarationID) (map[*syntax.ImportDecl][]syntax.ImportedName, map[string][]string) {
	skip := maps.Clone(local)
	for _, d := range file.Declarations {
		if imp, ok := d.(*syntax.ImportDecl); ok && imp.Braced {
			for _, n := range imp.Names {
				skip[n.Text] = true
			}
		}
	}
	type provider struct {
		imp *syntax.ImportDecl
		id  DeclarationID
	}
	providers := map[string][]provider{}
	for _, d := range file.Declarations {
		imp, ok := d.(*syntax.ImportDecl)
		if !ok || imp.Braced {
			continue
		}
		for name, id := range publicIDs(imp) {
			if !skip[name] {
				providers[name] = append(providers[name], provider{imp, id})
			}
		}
	}
	brings := map[*syntax.ImportDecl][]syntax.ImportedName{}
	ambiguous := map[string][]string{}
	for _, name := range slices.Sorted(maps.Keys(providers)) {
		list := providers[name]
		ids := map[DeclarationID]bool{}
		for _, p := range list {
			ids[p.id] = true
		}
		if len(ids) > 1 {
			var paths []string
			for _, p := range list {
				paths = append(paths, p.imp.Path)
			}
			slices.Sort(paths)
			ambiguous[name] = slices.Compact(paths)
			continue
		}
		// Several imports of one module bring the same identity; the first one
		// binds it, so the name is bound and emitted once.
		first := list[0].imp
		brings[first] = append(brings[first], syntax.ImportedName{Span: first.Span, Text: name})
	}
	return brings, ambiguous
}

// unboundMessage is the diagnostic for a name the file does not bind. When two
// imports without braces bring the name, the message names those imports.
func (c *Checker) unboundMessage(name, fallback string) string {
	paths, ambiguous := c.ambiguousImports[name]
	if !ambiguous {
		return fallback
	}
	quoted := make([]string, len(paths))
	for i, path := range paths {
		quoted[i] = strconv.Quote(path)
	}
	return "S15: " + name + " is brought by imports without braces from " + strings.Join(quoted, " and ") + ", so a use of it is ambiguous"
}
