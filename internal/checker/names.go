package checker

import (
	"iter"
	"maps"
	"quill/internal/syntax"
	"quill/internal/types"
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

// names yields each name the scope binds and the declaration it means, in no
// fixed order.
func (s *moduleScope) names() iter.Seq2[string, DeclarationID] {
	return maps.All(s.bare)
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

// object is what the checker knows about one declaration
// (design.md#checker-scope). Every name that means the declaration reads the
// same object, so a fact is written once per declaration, not once per name.
type object struct {
	// typ is the declaration's type as a value, or nil when it is not a value.
	typ types.Type
	// scheme is typ with its predicates, once the declaration is checked or
	// imported; nil until then.
	scheme *types.Qualified
	// monomorphic marks a value whose type holds a mutable cell, so every use
	// shares one instance of its type.
	monomorphic bool
	// constructor is the declaration as a constructor of a declared type, or nil.
	constructor *constructor
	// alias is the declaration as a type alias, or nil.
	alias *aliasInfo
	// refinement is the declaration as a named refined type, or nil.
	refinement *refinementInfo
	// fact is the declaration as a fact, or nil.
	fact *factInfo
	// predicateAlias is the body a predicate alias, or a fact with a body, expands to;
	// nil for any other declaration.
	predicateAlias *predicateAliasInfo
	// importedMarked marks an imported declaration whose interface carries the
	// stacksafe mark (design.md#stacksafe-rules).
	importedMarked bool
}

// objectOf is the object of the declaration name means, or nil when the name
// binds nothing or nothing is known of its declaration yet.
func (c *Checker) objectOf(name string) *object {
	id, ok := c.scope.lookup(name)
	if !ok {
		return nil
	}
	return c.objects[id]
}

// define is the object of the declaration name means, made on first use. The
// name must be bound: a fact belongs to a declaration, never to a spelling.
func (c *Checker) define(name string) *object {
	id, ok := c.scope.lookup(name)
	if !ok {
		panic("checker: a fact about " + name + ", which names no declaration")
	}
	return c.objectFor(id)
}

// objectFor is the object of the declaration id, made on first use.
func (c *Checker) objectFor(id DeclarationID) *object {
	o := c.objects[id]
	if o == nil {
		o = &object{}
		c.objects[id] = o
	}
	return o
}

// valueType is the type of the value name means, if it is one.
func (c *Checker) valueType(name string) (types.Type, bool) {
	if o := c.objectOf(name); o != nil && o.typ != nil {
		return o.typ, true
	}
	return nil, false
}

// schemeOf is the scheme of the value name means, or nil before it has one.
func (c *Checker) schemeOf(name string) *types.Qualified {
	if o := c.objectOf(name); o != nil {
		return o.scheme
	}
	return nil
}

// isMonomorphic reports whether the value name means shares one instance of its
// type across uses.
func (c *Checker) isMonomorphic(name string) bool {
	o := c.objectOf(name)
	return o != nil && o.monomorphic
}

// constructorNamed is the constructor name means, if it means one.
func (c *Checker) constructorNamed(name string) (constructor, bool) {
	if o := c.objectOf(name); o != nil && o.constructor != nil {
		return *o.constructor, true
	}
	return constructor{}, false
}

// declaredConstructors yields each constructor the module knows, under its
// declared name, which is its tag at run time, in no fixed order. A constructor
// the file reaches only through a namespace comes under its declared name too.
func (c *Checker) declaredConstructors() iter.Seq2[string, constructor] {
	return func(yield func(string, constructor) bool) {
		for id, o := range c.objects {
			if o.constructor != nil && !yield(id.Name, *o.constructor) {
				return
			}
		}
	}
}

// aliasNamed is the type alias name means, if it means one.
func (c *Checker) aliasNamed(name string) (aliasInfo, bool) {
	if o := c.objectOf(name); o != nil && o.alias != nil {
		return *o.alias, true
	}
	return aliasInfo{}, false
}

// refinementNamed is the named refined type name means, if it means one.
func (c *Checker) refinementNamed(name string) (refinementInfo, bool) {
	if o := c.objectOf(name); o != nil && o.refinement != nil {
		return *o.refinement, true
	}
	return refinementInfo{}, false
}

// objectsWith yields each declaration whose object holds the fact field picks,
// with that fact, in no fixed order.
func objectsWith[T any](c *Checker, field func(*object) *T) iter.Seq2[DeclarationID, *T] {
	return func(yield func(DeclarationID, *T) bool) {
		for id, o := range c.objects {
			if fact := field(o); fact != nil && !yield(id, fact) {
				return
			}
		}
	}
}

func aliasOf(o *object) *aliasInfo           { return o.alias }
func refinementOf(o *object) *refinementInfo { return o.refinement }

// factNamed is the fact name means, if it means one.
func (c *Checker) factNamed(name string) (factInfo, bool) {
	if o := c.objectOf(name); o != nil && o.fact != nil {
		return *o.fact, true
	}
	return factInfo{}, false
}

// predicateAliasNamed is the predicate alias name means, if it means one.
func (c *Checker) predicateAliasNamed(name string) (predicateAliasInfo, bool) {
	if o := c.objectOf(name); o != nil && o.predicateAlias != nil {
		return *o.predicateAlias, true
	}
	return predicateAliasInfo{}, false
}

func factOf(o *object) *factInfo { return o.fact }

// hasFacts reports whether the module knows any fact, declared or imported.
func (c *Checker) hasFacts() bool {
	for range objectsWith(c, factOf) {
		return true
	}
	return false
}

// isImportedMarked reports whether name means an imported declaration whose
// interface carries the stacksafe mark.
func (c *Checker) isImportedMarked(name string) bool {
	o := c.objectOf(name)
	return o != nil && o.importedMarked
}
