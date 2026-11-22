package checker

import (
	"maps"
	"slices"
	"strconv"
	"strings"

	"quill/internal/syntax"
)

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
		if !ok || !imp.Wildcard() {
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
// imports without braces bring the name, the S15 ambiguous-import message wins
// over any suggestion. Otherwise the fallback may gain a close in-scope name.
func (c *Checker) unboundMessage(name, fallback string, candidates []string) string {
	if message := c.namespaceMessage(name); message != "" {
		return message
	}
	paths, ambiguous := c.scope.ambiguous[name]
	if ambiguous {
		quoted := make([]string, len(paths))
		for i, path := range paths {
			quoted[i] = strconv.Quote(path)
		}
		return "S15: " + name + " is brought by imports without braces from " + strings.Join(quoted, " and ") + ", so a use of it is ambiguous"
	}
	if suggestion := suggestName(name, candidates); suggestion != "" {
		return fallback + "; did you mean " + suggestion + "?"
	}
	return fallback
}

// namespaceMessage is the diagnostic for an unbound name that a namespace explains,
// or "" when none does. The namespace of a module with no label is not a value or a
// type, and a qualified name names a public member of the namespace's module, its
// default layer `Ns.layer`, or nothing (design.md#namespace-imports).
func (c *Checker) namespaceMessage(name string) string {
	if ns, ok := c.scope.namespaces[name]; ok {
		return "S11: " + name + " is the namespace of " + strconv.Quote(ns.imp.Path) + ", not a value or a type: name one of its members, as " + name + ".member"
	}
	dot := strings.IndexByte(name, '.')
	if dot < 0 {
		return ""
	}
	namespace, member := name[:dot], name[dot+1:]
	ns, ok := c.scope.namespaces[namespace]
	if !ok {
		return "S11: " + namespace + " is not a namespace this file imports, so " + name + " names nothing"
	}
	if _, resource := c.services[ns.module]; resource && member == moduleLayerField {
		// The module has a label but importModuleLabel bound no default layer: a member
		// with no body has none (design.md#bodiless-member).
		return "S11: " + name + " names no default layer, because a pub member of " + strconv.Quote(ns.imp.Path) + " has no body; supply " + namespace + " in a provide with a layer that gives it, as provide { " + namespace + ": fake } in body"
	}
	return "S15: " + strconv.Quote(ns.imp.Path) + " has no public " + member + ", so " + name + " names nothing"
}
