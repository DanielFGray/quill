package checker

import (
	"quill/internal/syntax"
	"quill/internal/types"
)

// namedTypeShape carries a nominal type's fields and the identities of named
// types in those fields. It does not grant access to constructor values.
type namedTypeShape struct {
	identity     DeclarationID
	name         string
	params       []types.Param
	fields       []types.Type
	references   map[string]DeclarationID
	dependencies map[DeclarationID]*namedTypeShape
}

func (c *Checker) namedTypeShape(name string) *namedTypeShape {
	identity := c.identities[name]
	if identity == (DeclarationID{}) {
		return nil
	}
	return c.buildNamedTypeShape(identity, name, map[DeclarationID]*namedTypeShape{})
}

func (c *Checker) buildNamedTypeShape(identity DeclarationID, name string, shapes map[DeclarationID]*namedTypeShape) *namedTypeShape {
	if shape, found := shapes[identity]; found {
		return shape
	}
	if shape := c.namedTypeShapes[identity]; shape != nil {
		return shape
	}
	shape := &namedTypeShape{
		identity: identity, name: name,
		params:       append([]types.Param(nil), c.typeParams[name]...),
		references:   map[string]DeclarationID{},
		dependencies: map[DeclarationID]*namedTypeShape{},
	}
	shapes[identity] = shape
	for _, declaration := range c.currentDeclarations {
		typeDecl, ok := declaration.(*syntax.TypeDecl)
		if !ok || typeDecl.Name != name || c.identities[name] != identity {
			continue
		}
		for _, constructor := range typeDecl.Constructors {
			for _, field := range constructor.Fields {
				shape.fields = append(shape.fields, c.rigid(c.expandAliases(field.Type), name, typeDecl.Params))
			}
		}
		break
	}
	if len(shape.fields) == 0 {
		for _, constructor := range c.constructors {
			if constructor.parent != name || c.identities[constructor.parent] != identity {
				continue
			}
			for _, fieldName := range constructor.order {
				shape.fields = append(shape.fields, constructor.fields[fieldName])
			}
		}
	}
	for _, field := range shape.fields {
		walkApplies(field, func(applied types.Apply) {
			dependencyName := applied.Con.Name
			dependencyID := c.identities[dependencyName]
			if dependencyID == (DeclarationID{}) || (!c.adtNames[dependencyName] && c.namedTypeShapes[dependencyID] == nil) {
				return
			}
			shape.references[dependencyName] = dependencyID
			shape.dependencies[dependencyID] = c.buildNamedTypeShape(dependencyID, dependencyName, shapes)
		})
	}
	return shape
}

func (c *Checker) importNamedTypeShape(shape *namedTypeShape) {
	if shape == nil {
		return
	}
	c.namedTypeShapes[shape.identity] = shape
	for identity, dependency := range shape.dependencies {
		if c.namedTypeShapes[identity] == nil {
			c.importNamedTypeShape(dependency)
		}
	}
}
