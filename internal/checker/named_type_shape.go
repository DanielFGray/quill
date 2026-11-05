package checker

import (
	"sort"

	"quill/internal/types"
)

// namedTypeShape carries a nominal type's fields and the identities of named
// types in those fields. It does not grant access to constructor values.
type namedTypeShape struct {
	identity DeclarationID
	params   []types.Param
	fields   []types.Type
	// tests is the run-time tests that pick out a value of the type as a union
	// case (types.Unifier.DeclareCases). It travels with the shape so an importer
	// knows them whichever constructors it imports.
	tests []string
	// cases and representation are the constructors of the type, which the emitter's boundary
	// walk reads (Program.DataShape).
	cases          []shapeCase
	representation types.Representation
	dependencies   map[DeclarationID]*namedTypeShape
}

func (c *Checker) buildNamedTypeShape(identity DeclarationID, shapes map[DeclarationID]*namedTypeShape) *namedTypeShape {
	if shape, found := shapes[identity]; found {
		return shape
	}
	if shape := c.namedTypeShapes[identity]; shape != nil {
		return shape
	}
	shape := &namedTypeShape{
		identity:     identity,
		params:       append([]types.Param(nil), c.typeParams[identity]...),
		dependencies: map[DeclarationID]*namedTypeShape{},
		tests:        c.caseTests(identity),
	}
	shapes[identity] = shape
	names := []string{}
	for name, constructor := range c.constructors {
		if constructor.parent == identity {
			names = append(names, name)
			shape.representation = constructor.repr
		}
	}
	sort.Strings(names)
	shape.cases = c.shapeCases(names)
	for _, constructor := range c.constructors {
		if constructor.parent != identity {
			continue
		}
		for _, fieldName := range constructor.order {
			shape.fields = append(shape.fields, constructor.fields[fieldName])
		}
	}
	for _, field := range shape.fields {
		walkApplies(field, func(applied types.Apply) {
			dependencyID := constructorID(applied.Con)
			if !c.adtNames[dependencyID] && c.namedTypeShapes[dependencyID] == nil {
				return
			}
			shape.dependencies[dependencyID] = c.buildNamedTypeShape(dependencyID, shapes)
		})
	}
	return shape
}

func (c *Checker) importNamedTypeShape(shape *namedTypeShape) {
	if shape == nil {
		return
	}
	c.namedTypeShapes[shape.identity] = shape
	c.u.DeclareCases(types.Con{Module: shape.identity.Module, Name: shape.identity.Name}, shape.tests)
	for identity, dependency := range shape.dependencies {
		if c.namedTypeShapes[identity] == nil {
			c.importNamedTypeShape(dependency)
		}
	}
}
