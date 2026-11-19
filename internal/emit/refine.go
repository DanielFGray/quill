package emit

import (
	"maps"
	"slices"

	"quill/internal/checker"
	"quill/internal/syntax"
	"quill/internal/types"
)

// refinedNamespace returns the declaration of a named refined type this module declares or
// imports, and the JavaScript name of its namespace here, and reports false for any other
// type. The namespace holds the predicate. An imported type's predicate is emitted once, in
// its declaring module: this module imports the namespace and calls it, so no predicate text
// is copied. The type names its declaration, and the file may bind it under a namespace
// (design.md#namespace-imports), so the lookup is by declaration.
func (e *emitter) refinedNamespace(named types.Named) (checker.Refinement, string, bool) {
	// Sorted, so a declaration bound both bare and under a namespace is named alike in
	// every build.
	for _, local := range slices.Sorted(maps.Keys(e.refinements)) {
		ref := e.refinements[local]
		if ref.Module != named.Module || syntax.DeclaredName(local) != named.Name {
			continue
		}
		if ref.Module != e.modulePath {
			e.valueReferences[checker.DeclarationID{Module: ref.Module, Name: named.Name}] = true
		}
		if emitted, renamed := e.renamedTop[local]; renamed {
			local = emitted
		}
		return ref, local, true
	}
	return checker.Refinement{}, "", false
}

// emitRefinedType writes one refined type's namespace. `holds` is the predicate as a
// boolean, which a derived decoder calls without allocating. `check` runs holds and
// returns an Option of the base value. A refined value is its base at run time, so the
// predicate is written only here (design.md#no-silent-casts, design.md#speed-and-size-first);
// nothing else in the emitted code sees the refinement.
func (e *emitter) emitRefinedType(r checker.RefinedType) {
	e.f("export const %s = { holds: ", r.Name)
	e.withLocals([]string{r.Binder}, func() {
		predicate := e.js(r.Predicate)
		e.f("(%s) => (%s)", r.Binder, predicate)
	})
	e.f(", check: (%s) => (%s.holds(%s)) ? { _tag: \"Some\", value: %s } : { _tag: \"None\" } };\n", r.Binder, r.Name, r.Binder, r.Binder)
}
