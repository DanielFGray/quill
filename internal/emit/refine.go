package emit

import (
	"quill/internal/checker"
)

// emitRefinedType writes one refined type's namespace: an object whose `check`
// function runs the predicate and returns an Option of the base value. A refined
// value is its base at run time, so the predicate runs only here (design.md#no-silent-casts, design.md#speed-and-size-first);
// nothing else in the emitted code sees the refinement.
func (e *emitter) emitRefinedType(r checker.RefinedType) {
	e.f("export const %s = { check: ", r.Name)
	e.withLocals([]string{r.Binder}, func() {
		predicate := e.js(r.Predicate)
		e.f("(%s) => (%s) ? { _tag: \"Some\", value: %s } : { _tag: \"None\" }", r.Binder, predicate, r.Binder)
	})
	e.str(" };\n")
}
