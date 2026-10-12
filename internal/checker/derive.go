package checker

import (
	"quill/internal/syntax"
	"quill/internal/types"
)

// derivableProtocols are the protocols a derive clause may name. The emitter's walk
// writes the body of each, so a further name waits for its own walk.
var derivableProtocols = map[string]bool{"Decode": true, "Encode": true}

// derivesProtocol reports whether a derive clause names one of the prelude's derivable
// protocols. A name the file does not bind passes here, and the implementation
// check reports it as unbound, which is the diagnostic a written implement gets.
func (c *Checker) derivesProtocol(implementation *syntax.ImplementDecl) bool {
	name := implementation.Protocol
	if !derivableProtocols[name] {
		return false
	}
	id, bound := c.identities[name]
	return !bound || id == DeclarationID{Module: syntax.PreludePath, Name: name}
}

// derivedShape describes the declared type a derive clause names. Its fields are the
// rigid types the constructors carry, so a parameter of the type is the same variable
// the implementation's context names.
func (c *Checker) derivedShape(d *syntax.TypeDecl) *Derivation {
	representation := typeRepresentation(d)
	if representation == PlainObject {
		return &Derivation{Representation: representation, Shape: types.Record(types.Row(c.constructorEntries(d.Constructors[0].Name)...))}
	}
	var row types.Type = types.RowEmpty{}
	for i := len(d.Constructors) - 1; i >= 0; i-- {
		ctor := d.Constructors[i]
		var payload types.Type = types.RowEmpty{}
		if len(ctor.Fields) > 0 {
			payload = types.Record(types.Row(c.constructorEntries(ctor.Name)...))
		}
		row = types.Case(ctor.Name, payload, row)
	}
	return &Derivation{Representation: representation, Shape: row}
}

// constructorEntries lists a constructor's fields in declaration order.
func (c *Checker) constructorEntries(name string) []types.Entry {
	ctor := c.constructors[name]
	entries := make([]types.Entry, len(ctor.order))
	for i, label := range ctor.order {
		entries[i] = types.Entry{Label: label, Type: ctor.fields[label]}
	}
	return entries
}

// derivation is what one derived implementation has to write for each field: the
// protocol, with its argument left open, and the assumptions the implementation's
// context gives its type parameters.
type derivation struct {
	protocol types.Predicate
	context  []types.Predicate
}

// validateDerivations checks that every field of a derived type can be written for the
// protocol. It runs after every implementation is registered, so a field whose type
// has its own implementation, written or derived, resolves wherever the file declares
// it. The shapes accepted here are the shapes the walk visits in emit: a primitive, a
// record, an array, an option, a refinement over an accepted base, and a type with
// an implementation of the protocol. Decode accepts only a named refinement among
// refinements, because its runtime check is the named type's predicate.
func (c *Checker) validateDerivations(declarations []syntax.Decl) {
	for _, declaration := range declarations {
		implementation, ok := declaration.(*syntax.ImplementDecl)
		if !ok || implementation.DerivedFrom == nil || !c.derivesProtocol(implementation) {
			continue
		}
		info, valid := c.implementationInfo(implementation)
		if !valid {
			continue
		}
		if registered, found := c.implementations[info.key]; !found || registered.declaration != implementation {
			continue
		}
		d := derivation{protocol: types.Predicate{Module: syntax.PreludePath, Protocol: implementation.Protocol}, context: info.context}
		for _, constructor := range implementation.DerivedFrom.Constructors {
			for _, field := range constructor.Fields {
				// The syntax type keeps the declaration's own parameter names, which
				// the context refers to. Expanding it turns a named refinement into
				// its Refined form, so the check reaches the base.
				if fault := c.derivationFault(d, field.Name, c.expandAliases(field.Type)); fault != "" {
					c.report(implementation.Span, field.Name, "derive: field "+fault, nil, nil)
				}
			}
		}
	}
}

// derivationFault says why a value of type t, at path, cannot be written for the
// protocol, and returns "" when it can. A path names the field, and a nested record
// adds its own labels to it. A shape with no walk of its own, such as a declared
// type or a type parameter, is accepted when its implementation exists.
func (c *Checker) derivationFault(d derivation, path string, t types.Type) string {
	s := types.Describe(t)
	switch s.Shape {
	case types.ShapePrimitive:
		return ""
	case types.ShapeFunction:
		return path + " holds a function, which has no wire form"
	case types.ShapeRecord:
		for _, field := range s.Fields {
			if fault := c.derivationFault(d, path+"."+field.Label, field.Type); fault != "" {
				return fault
			}
		}
		return ""
	case types.ShapeArray:
		return c.derivationFault(d, path, s.Inner)
	case types.ShapeRefinement:
		// Decode runs a named refinement's check, which is its predicate. An inline
		// refinement has no predicate the decoder can run, so a decoder over it would
		// skip the fact it states. Encode writes the base, which is what the value is.
		if _, named := t.(types.Refined); !named && d.protocol.Protocol == "Decode" {
			return path + " is an inline refinement; decoding one is rejected until its predicate has a runtime form"
		}
		return c.derivationFault(d, path, s.Inner)
	case types.ShapeOption:
		// Option<Option<a>> has no wire form: an absent key and a null would both
		// decode to the outer None, so the encoding could not round-trip.
		if isOptionType(s.Inner) {
			return path + " nests an Option, which has no wire form"
		}
		return c.derivationFault(d, path, s.Inner)
	case types.ShapeNamed:
		if applied, ok := t.(types.Apply); ok && c.isForeignType(constructorID(applied.Con)) {
			return path + " holds a foreign value, which has no wire form"
		}
	}
	wanted := d.protocol
	wanted.Args = []types.Type{t}
	if c.dictionaryFor(d.context, wanted) == nil {
		return path + " has no " + d.protocol.Protocol + " implementation"
	}
	return ""
}

// isForeignType reports whether id names a foreign type declared by a foreign import,
// the core's Unknown among them. No derived protocol can write a foreign value, because
// it has no Quill shape to read.
func (c *Checker) isForeignType(id DeclarationID) bool {
	for _, binding := range c.foreign {
		if binding.Kind == syntax.ForeignType && c.identities[binding.Name] == id {
			return true
		}
	}
	return false
}
