package emit

import (
	"fmt"
	"strings"

	"quill/internal/checker"
	"quill/internal/types"
)

// Cases is the visitor a derived protocol writes its body with. Walk calls one method
// per shape a derivable type can take, after it has walked that shape's children, so
// a method receives the children's results and never recurses itself. Fields and
// constructors arrive in declaration order.
type Cases[R any] interface {
	// Primitive is int, string, bool, float or unit.
	Primitive(t types.Type) R
	// Record is the fields of a record type.
	Record(fields []Field[R]) R
	// Union is the constructors of a tagged union. A constructor with no payload has no Fields.
	Union(constructors []Constructor[R]) R
	// Array is an array of its element.
	Array(element R) R
	// Option is an Option whose element is not itself an Option.
	Option(element R) R
	// Refinement is a refined type over its base. t is the refinement: an inline
	// refinement carries its predicate, and a named one is found in the program's
	// refinements by name.
	Refinement(t types.Type, base R) R
	// Named is a declared type, referenced rather than unfolded. Its own derived
	// implementation writes it, which keeps a recursive type finite. A type
	// parameter is also named: its dictionary comes from the implementation's context.
	Named(t types.Type) R
}

// Field is one labelled value of a record or of a constructor's payload.
type Field[R any] struct {
	Name  string
	Value R
}

// Constructor is one case of a tagged union: its name and its payload fields.
type Constructor[R any] struct {
	Name   string
	Fields []Field[R]
}

// Walk visits a checked type through cases, bottom up. The shape of each type comes
// from types.Describe, the same classification the checker's derivability rule uses,
// so a visitor sees exactly the shapes the checker accepted.
//
// Any other shape is a defect in the checker, so the walk panics rather than guess a
// body for it.
func Walk[R any](typ types.Type, cases Cases[R]) R {
	s := types.Describe(typ)
	switch s.Shape {
	case types.ShapePrimitive:
		return cases.Primitive(typ)
	case types.ShapeRecord:
		return cases.Record(derivedFields(s.Fields, cases))
	case types.ShapeUnion:
		return cases.Union(derivedConstructors(s.Cases, cases))
	case types.ShapeArray:
		return cases.Array(Walk(s.Inner, cases))
	case types.ShapeOption:
		return cases.Option(Walk(s.Inner, cases))
	case types.ShapeRefinement:
		return cases.Refinement(typ, Walk(s.Inner, cases))
	case types.ShapeNamed:
		return cases.Named(typ)
	}
	panic(fmt.Sprintf("emit: walk met %T, which no derived protocol writes", typ))
}

func derivedFields[R any](entries []types.Entry, cases Cases[R]) []Field[R] {
	fields := make([]Field[R], len(entries))
	for i, entry := range entries {
		fields[i] = Field[R]{Name: entry.Label, Value: Walk(entry.Type, cases)}
	}
	return fields
}

func derivedConstructors[R any](all []types.Constructor, cases Cases[R]) []Constructor[R] {
	constructors := make([]Constructor[R], len(all))
	for i, constructor := range all {
		constructors[i] = Constructor[R]{Name: constructor.Label, Fields: derivedFields(constructor.Fields, cases)}
	}
	return constructors
}

// refuseGenericDerivation stops a derived type with type parameters. Its body needs the
// dictionaries of its arguments, which a derived body does not receive yet.
func refuseGenericDerivation(implementation checker.CheckedImplementation) {
	if len(implementation.Context) > 0 {
		refuse("derive: %s for %s takes a type parameter; its dictionary is not emitted yet",
			implementation.Key.Protocol.Name, implementation.Key.Constructor.Name)
	}
}

// derivedDictionary returns the JavaScript name of the dictionary of a declared type for
// a derived protocol. A derived body calls that dictionary by reference, so a recursive
// type does not unfold. A type with arguments refuses, for the reason refuseGenericDerivation gives.
func (e *emitter) derivedDictionary(protocol checker.DeclarationID, t types.Type) string {
	module, key, ok := derivedDictionaryKey(protocol, t)
	if !ok {
		refuse("derive: a field of type %s needs a %s dictionary that takes arguments; its dictionary is not emitted yet",
			types.Print(t), protocol.Name)
	}
	return e.dictionaryReference(module, key)
}

// derivedDictionaryKey is the module and implementation key of the dictionary a declared
// type without arguments has for a protocol. It reports false for any other type.
func derivedDictionaryKey(protocol checker.DeclarationID, t types.Type) (string, checker.ImplementationKey, bool) {
	app, ok := t.(types.Apply)
	if !ok || len(app.Args) != 0 {
		return "", checker.ImplementationKey{}, false
	}
	key := checker.ImplementationKey{
		Protocol:    protocol,
		Constructor: checker.DeclarationID{Module: app.Con.Module, Name: app.Con.Name},
	}
	return app.Con.Module, key, true
}

// objectLiteral writes a JavaScript object literal from its entries, each already in the
// form "key: value".
func objectLiteral(entries []string) string {
	if len(entries) == 0 {
		return "{}"
	}
	return "{ " + strings.Join(entries, ", ") + " }"
}
