package checker

import (
	"quill/internal/syntax"
	"quill/internal/types"
)

// The Host mark rides on function types (design.md#foreign-host-type). A declared
// constructor field has a written type, which cannot say Host, so a function stored in
// a field of a declared type would lose the mark. Two checks keep that from happening.

// holdsDeclaredFunction reports whether t names a declared type with a constructor
// field that is a function.
func (c *Checker) holdsDeclaredFunction(t types.Type) bool {
	found := false
	walkApplies(t, func(app types.Apply) {
		if app.Con.Module == coreModule {
			return
		}
		id := constructorID(app.Con)
		for _, con := range c.declaredConstructors() {
			if con.parent != id {
				continue
			}
			for _, field := range con.fields {
				found = found || types.ContainsFunction(field)
			}
		}
	})
	return found
}

// rejectHostBehindDeclaredType reports a foreign member whose result holds a function
// in a field of a declared type: the function would be a Host value that no type
// shows.
func (c *Checker) rejectHostBehindDeclaredType(member syntax.ForeignMember, signature types.Func) {
	if c.holdsDeclaredFunction(signature.Result()) {
		c.report(member.Span, member.Name,
			"the result of "+member.Name+" holds a function in a field of a declared type, so it is a Host value (a function a foreign call returned) that no type shows, and let stacksafe code could call it; return the function itself, or an array or record of functions, and build the declared type in an unmarked named Quill function", nil, nil)
	}
}

// auditHostFields rejects a constructor that stores a Host value in a field whose
// declared type is a plain function: the built value no longer shows the mark, and a
// match would hand let stacksafe code the function as an ordinary one.
func (c *Checker) auditHostFields(program *Program) {
	walkChecked(program, func(node, _ Expr) {
		construct, ok := node.(*Construct)
		if !ok || types.ContainsHost(c.u.Resolve(construct.Info().Type)) {
			return
		}
		for _, field := range construct.Fields {
			if types.ContainsHost(c.u.Resolve(field.Value.Info().Type)) {
				c.report(field.Value.Info().Span, field.Label,
					"the field "+field.Label+" of "+construct.Constructor+" is a plain function type, so it cannot keep "+describe(field.Value)+" as a Host value (a function a foreign call returned); store an unmarked named Quill function that calls it instead", nil, nil)
			}
		}
	})
}
