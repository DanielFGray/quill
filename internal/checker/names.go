package checker

import (
	"iter"
	"maps"
	"quill/internal/syntax"
	"quill/internal/types"
	"slices"
	"strings"
)

// moduleScope is what each name of one module means: the identity of the
// declaration it names (design.md#checker-scope). Every rule that asks what a
// name refers to asks here.
type moduleScope struct {
	// bare maps each name the module binds to its declaration: the module's own
	// declarations, the core, the prelude, and each name an import brings.
	bare map[string]DeclarationID
	// namespaces holds each namespace the module imports: `Ns.x` means the member
	// x of namespaces["Ns"] (design.md#namespace-imports).
	namespaces map[string]*namespace
	// ambiguous holds the names two brace-less imports bring at different
	// identities. Such a name is bound by neither import (S15).
	ambiguous map[string][]string
	// moduleNames names each module the file imports under a namespace by that
	// namespace, so a type prints as the file writes it. A file names a module by one
	// namespace (S7).
	moduleNames types.ModuleNames
}

func newModuleScope() moduleScope {
	return moduleScope{bare: map[string]DeclarationID{}, namespaces: map[string]*namespace{}, moduleNames: types.ModuleNames{}}
}

// lookup is the declaration name names, if the module binds it. A qualified
// name `Ns.x` names the member x of the namespace Ns.
func (s *moduleScope) lookup(name string) (DeclarationID, bool) {
	if id, ok := s.bare[name]; ok {
		return id, true
	}
	prefix, member, qualified := strings.Cut(name, ".")
	if !qualified {
		return DeclarationID{}, false
	}
	ns, ok := s.namespaces[prefix]
	if !ok {
		return DeclarationID{}, false
	}
	id, ok := ns.members[member]
	return id, ok
}

// id is the declaration name names, or the zero DeclarationID when the module
// binds no such name.
func (s *moduleScope) id(name string) DeclarationID {
	id, _ := s.lookup(name)
	return id
}

// bind makes name mean the declaration id. A later bind of the same name wins.
func (s *moduleScope) bind(name string, id DeclarationID) {
	s.bare[name] = id
}

// names yields each name the scope binds and the declaration it means, in no
// fixed order.
func (s *moduleScope) names() iter.Seq2[string, DeclarationID] {
	return func(yield func(string, DeclarationID) bool) {
		for name, id := range s.bare {
			if !yield(name, id) {
				return
			}
		}
		for prefix, ns := range s.namespaces {
			for member, id := range ns.members {
				if !yield(prefix+"."+member, id) {
					return
				}
			}
		}
	}
}

// spellings lists each name the module binds id under: the bare name if the
// module binds it to id, then `Ns.name` for each namespace that holds id, in
// namespace order. A message that tells the author what to write uses the first.
func (s *moduleScope) spellings(id DeclarationID) []string {
	var names []string
	if s.bare[id.Name] == id {
		names = append(names, id.Name)
	}
	for _, prefix := range slices.Sorted(maps.Keys(s.namespaces)) {
		if s.namespaces[prefix].members[id.Name] == id {
			names = append(names, prefix+"."+id.Name)
		}
	}
	return names
}

// namespace is one namespace import: the import, and each public declaration of
// its module by name. A service is not a member: its label stays bare, because a
// row has one label space.
type namespace struct {
	imp *syntax.ImportDecl
	// module is the identity of the module the namespace names, its resolved path. A
	// module label the namespace writes is keyed by it (design.md#module-label).
	module  string
	members map[string]DeclarationID
}

// bindNamespace makes `Ns.x` mean members[x], for the namespace Ns that imp
// declares. A second import under the same namespace adds its members, and a
// later member of one name wins.
func (s *moduleScope) bindNamespace(imp *syntax.ImportDecl, module string, members map[string]DeclarationID) {
	ns := s.namespaces[imp.Namespace]
	if ns == nil {
		ns = &namespace{module: module, members: map[string]DeclarationID{}}
		s.namespaces[imp.Namespace] = ns
	}
	ns.imp = imp
	maps.Copy(ns.members, members)
	s.moduleNames[module] = imp.Namespace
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
	// constructors lists the constructors of the declared type this declaration is,
	// in the order the module learns them.
	constructors []DeclarationID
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
	// foreign is the declaration as a member of an `import foreign` or `import
	// runtime` block of the core or of this module, or nil. An import does not carry
	// it: an imported member is a Quill value to its importer.
	foreign *ForeignBinding
	// own is what the file's own declaration states and no import carries; nil for
	// a declaration of another module.
	own *ownDeclaration
}

// ownDeclaration is what a declaration of the file being checked states beside its
// type: its signature, the aliases its written types name, and its body. A
// signature with no value has one too, at the identity the value would have, so
// a signature never needs a name the scope binds.
type ownDeclaration struct {
	// signature is the written signature's type, elaborated as the check proceeds;
	// nil when the declaration has none. The last signature of a name wins.
	signature types.Type
	// predicates are the signature's constraints.
	predicates []types.Predicate
	// public marks a `pub` signature, and assumed an `assume`d one.
	public, assumed bool
	// writtenAliases are the aliases the written types name, in the order written,
	// which a type mismatch quotes.
	writtenAliases []string
	// unfold is the body of a value or `let rec` declaration, which a proof may
	// unfold (unfold.go) and closed evaluation may run (closed_eval.go); nil for any
	// other declaration.
	unfold *unfoldDeclaration
}

// own is what the file's own declaration named name states, or nil when the file
// declares and signs nothing of that name. The key is the declaration's identity,
// not the scope: a signature with no value is bound to no name.
func (c *Checker) own(name string) *ownDeclaration {
	if o := c.objects[DeclarationID{Module: c.file, Name: name}]; o != nil {
		return o.own
	}
	return nil
}

// ownFor is what the file's own declaration named name states, made on first use.
func (c *Checker) ownFor(name string) *ownDeclaration {
	o := c.objectFor(DeclarationID{Module: c.file, Name: name})
	if o.own == nil {
		o.own = &ownDeclaration{}
	}
	return o.own
}

// signatureOf is the written signature of the file's declaration named name, or
// nil when it has none.
func (c *Checker) signatureOf(name string) types.Type {
	if own := c.own(name); own != nil {
		return own.signature
	}
	return nil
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

// setConstructor makes the declaration id a constructor of the type con.parent.
func (c *Checker) setConstructor(id DeclarationID, con constructor) {
	o := c.objectFor(id)
	if o.constructor == nil {
		parent := c.objectFor(con.parent)
		parent.constructors = append(parent.constructors, id)
	}
	o.constructor = &con
}

// constructorsOfType yields each constructor of the declared type parent that the
// module knows, by its identity. The identity's name is the declared name, which
// is the tag at run time, whichever name the file binds the constructor under.
func (c *Checker) constructorsOfType(parent DeclarationID) iter.Seq2[DeclarationID, constructor] {
	return func(yield func(DeclarationID, constructor) bool) {
		declaration := c.objects[parent]
		if declaration == nil {
			return
		}
		for _, id := range declaration.constructors {
			if !yield(id, *c.objects[id].constructor) {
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

// hostValue is the declaration id as a foreign value member, or nil when it is a
// foreign type or not a foreign member.
func (c *Checker) hostValue(id DeclarationID) *ForeignBinding {
	o := c.objects[id]
	if o == nil || o.foreign == nil || o.foreign.Kind == syntax.ForeignType {
		return nil
	}
	return o.foreign
}

func foreignOf(o *object) *ForeignBinding { return o.foreign }

// declaredName is the name the declaration that name means was declared with:
// `Red` for `Time.Red`. A name that means nothing is its own declared name.
func (c *Checker) declaredName(name string) string {
	if id, ok := c.scope.lookup(name); ok {
		return id.Name
	}
	return name
}

func constructorOf(o *object) *constructor { return o.constructor }
