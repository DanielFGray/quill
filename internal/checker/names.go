package checker

import (
	"quill/internal/syntax"
)

// moduleScope is what each name of one module means: the identity of the
// declaration it names (design.md#checker-scope). Every rule that asks what a
// name refers to asks here.
type moduleScope struct {
	// bare maps each name the module binds to its declaration: the module's own
	// declarations, the core, the prelude, and each name an import brings.
	bare map[string]DeclarationID
	// namespaces holds the import that binds each namespace
	// (design.md#namespace-imports).
	namespaces map[string]*syntax.ImportDecl
	// ambiguous holds the names two brace-less imports bring at different
	// identities. Such a name is bound by neither import (S15).
	ambiguous map[string][]string
}

func newModuleScope() moduleScope {
	return moduleScope{bare: map[string]DeclarationID{}, namespaces: map[string]*syntax.ImportDecl{}}
}

// lookup is the declaration name names, if the module binds it.
func (s *moduleScope) lookup(name string) (DeclarationID, bool) {
	id, ok := s.bare[name]
	return id, ok
}

// id is the declaration name names, or the zero DeclarationID when the module
// binds no such name.
func (s *moduleScope) id(name string) DeclarationID {
	return s.bare[name]
}

// bind makes name mean the declaration id. A later bind of the same name wins.
func (s *moduleScope) bind(name string, id DeclarationID) {
	s.bare[name] = id
}

func (c *Checker) declare(name string, span syntax.Span, module string) {
	if existing, ok := c.scope.lookup(name); ok && !c.shadowableCore[existing] {
		c.report(span, name, "S7: duplicate declaration", nil, nil)
	}
	c.scope.bind(name, DeclarationID{Module: module, Name: name})
}

// bindImportedDeclaration binds a name an import brings. Only a clash with the core
// is reported here; a clash with the file's own declaration is reported when the
// file declares it.
func (c *Checker) bindImportedDeclaration(name string, id DeclarationID, span syntax.Span) {
	if existing, ok := c.scope.lookup(name); ok && existing.Module == coreModule && !c.shadowableCore[existing] {
		c.report(span, name, "S7: duplicate declaration", nil, nil)
	}
	c.scope.bind(name, id)
}

func (c *Checker) declarationOrigin(declaration syntax.Decl) string {
	if c.isCoreDecl(declaration) {
		return coreModule
	}
	return c.file
}
