package emit

import (
	"quill/internal/checker"
)

// refinedNamespace returns the declaration of a named refined type this module declares or
// imports, and reports false for any other name. Its namespace, named as the type, holds
// the predicate. An imported type's predicate is emitted once, in its declaring module: this
// module imports the namespace and calls it, so no predicate text is copied.
func (e *emitter) refinedNamespace(name string) (checker.Refinement, bool) {
	ref, known := e.refinements[name]
	if known && ref.Module != e.modulePath {
		e.valueReferences[checker.DeclarationID{Module: ref.Module, Name: name}] = true
	}
	return ref, known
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
