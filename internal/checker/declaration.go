package checker

import (
	"quill/internal/syntax"
	"quill/internal/types"
)

// collectDeclarations installs identities before any type is elaborated, so
// signatures and alias targets can refer to declarations later in the file.
func (c *Checker) collectDeclarations(declarations []syntax.Decl) {
	for _, declaration := range declarations {
		origin := c.declarationOrigin(declaration)
		for _, name := range declaredNames(declaration) {
			c.declare(name.name, name.span, origin)
			if !name.isType {
				continue
			}
			id := c.scope.id(name.name)
			c.typeParams[id] = name.params
			c.typeOwners[id] = c.file
			if name.isADT {
				c.adtNames[id] = true
			}
		}
	}
}

// declaredName is one name a declaration binds in its file. A type name also
// carries its parameters, and isADT marks the types whose constructors are values.
type declaredName struct {
	name   string
	span   syntax.Span
	isType bool
	params []types.Param
	isADT  bool
}

// declaredNames lists the names one declaration binds, in declaration order.
// collectDeclarations and the import rules both read it, so they agree on what
// a file declares.
func declaredNames(declaration syntax.Decl) []declaredName {
	switch d := declaration.(type) {
	case *syntax.TypeDecl:
		names := []declaredName{{name: d.Name, span: d.Span, isType: true, params: d.Params, isADT: true}}
		for _, constructor := range d.Constructors {
			if constructor.Name != d.Name {
				names = append(names, declaredName{name: constructor.Name, span: constructor.Span})
			}
		}
		return names
	case *syntax.ErrorDecl:
		return []declaredName{{name: d.Name, span: d.Span, isType: true, isADT: true}}
	case *syntax.AliasDecl:
		return []declaredName{{name: d.Name, span: d.Span, isType: true, params: d.Params}}
	case *syntax.RefinedDecl:
		return []declaredName{{name: d.Name, span: d.Span, isType: true, params: d.Params}}
	case *syntax.PredicateAliasDecl:
		return []declaredName{{name: d.Name, span: d.Span}}
	case *syntax.FactDecl:
		return []declaredName{{name: d.Name, span: d.Span}}
	case *syntax.ValueDecl:
		return []declaredName{{name: d.Name, span: d.Span}}
	case *syntax.RecDecl:
		return []declaredName{{name: d.Name, span: d.Span}}
	case *syntax.BuildStepDecl:
		return []declaredName{{name: d.Name, span: d.NameSpan}}
	case *syntax.MainDecl:
		return []declaredName{{name: "main", span: d.Span}}
	case *syntax.ServiceDecl:
		return []declaredName{{name: d.Name, span: d.Span}}
	case *syntax.ProtocolDecl:
		return []declaredName{{name: d.Name, span: d.Span}}
	case *syntax.ForeignDecl:
		var names []declaredName
		for _, member := range d.Members {
			names = append(names, declaredName{name: member.Name, span: member.Span, isType: member.Kind == syntax.ForeignType, params: member.Params})
		}
		return names
	}
	return nil
}

// declaredNameSet is the set of names the declarations bind in one file.
func declaredNameSet(declarations []syntax.Decl) map[string]bool {
	names := map[string]bool{}
	for _, declaration := range declarations {
		for _, name := range declaredNames(declaration) {
			names[name.name] = true
		}
	}
	return names
}

func constructorID(con types.Con) DeclarationID {
	return DeclarationID{Module: con.Module, Name: con.Name}
}

func containsMutableType(t types.Type) bool {
	return types.ContainsConstructor(t,
		types.Con{Module: CoreRefDeclarationID.Module, Name: CoreRefDeclarationID.Name},
		types.Con{Module: CoreMapDeclarationID.Module, Name: CoreMapDeclarationID.Name})
}

func (c *Checker) namedConstructor(name string) types.Con {
	id, found := c.scope.lookup(name)
	if found {
		// A type names its declaration, not the namespace it was reached through
		// (design.md#namespace-imports).
		name = id.Name
	}
	return types.Con{Module: id.Module, Name: name, Params: c.typeParams[id]}
}

// resolveConstructor elaborates a parser name once. Checked constructors already
// carry their declaration, including when the declaring name is hidden locally.
func (c *Checker) resolveConstructor(con types.Con) types.Con {
	if con.Module == "" {
		id, found := c.scope.lookup(con.Name)
		if !found {
			return con
		}
		con.Module, con.Name = id.Module, id.Name
	}
	if params, found := c.typeParams[constructorID(con)]; found {
		con.Params = params
	}
	return con
}

func (c *Checker) elaboratePredicates(predicates []types.Predicate) []types.Predicate {
	result := make([]types.Predicate, len(predicates))
	for i, predicate := range predicates {
		if predicate.Module == "" {
			// A qualified protocol name resolves to its declaration
			// (design.md#namespace-imports).
			id := c.scope.id(predicate.Protocol)
			predicate.Module = id.Module
			if id.Name != "" {
				predicate.Protocol = id.Name
			}
		}
		args := make([]types.Type, len(predicate.Args))
		for j, argument := range predicate.Args {
			args[j] = c.expandAliases(argument)
		}
		result[i] = types.Predicate{Module: predicate.Module, Protocol: predicate.Protocol, Args: args}
	}
	return result
}

func (c *Checker) elaborateProtocol(declaration *syntax.ProtocolDecl) *syntax.ProtocolDecl {
	resolved := *declaration
	resolved.Facts = append([]syntax.ProtocolFact(nil), declaration.Facts...)
	self := c.scope.id(declaration.Name)
	resolved.Methods = append([]syntax.ProtocolMethod(nil), declaration.Methods...)
	for i := range resolved.Methods {
		resolved.Methods[i].Type = c.expandAliases(qualifyProtocolFactHeads(resolved.Methods[i].Type, declaration.Name, self, declaration.Facts))
		resolved.Methods[i].Constraints = c.elaborateConstraints(resolved.Methods[i].Constraints)
	}
	for i := range resolved.Facts {
		resolved.Facts[i].Types = append([]types.Type(nil), declaration.Facts[i].Types...)
		for j, typ := range resolved.Facts[i].Types {
			resolved.Facts[i].Types[j] = c.expandAliases(typ)
		}
	}
	resolved.Requires = c.elaborateConstraints(resolved.Requires)
	return &resolved
}

func (c *Checker) elaborateConstraints(constraints []syntax.ProtocolConstraint) []syntax.ProtocolConstraint {
	resolved := append([]syntax.ProtocolConstraint(nil), constraints...)
	for i := range resolved {
		resolved[i].Args = append([]types.Type(nil), resolved[i].Args...)
		for j, argument := range resolved[i].Args {
			resolved[i].Args[j] = c.expandAliases(argument)
		}
	}
	return resolved
}

// bodilessSignatures lists the first signature of each name the declarations sign
// and bind no value to, in source order. A `pub` one is a member with no default; a
// private one states the type of nothing and is refused (design.md#bodiless-member).
func bodilessSignatures(declarations []syntax.Decl) []*syntax.TypeSig {
	values := map[string]bool{}
	for _, declaration := range declarations {
		if name, _, ok := valueDeclName(declaration); ok {
			values[name] = true
		}
	}
	var signatures []*syntax.TypeSig
	for _, declaration := range declarations {
		signature, ok := declaration.(*syntax.TypeSig)
		if !ok || values[signature.Name] {
			continue
		}
		values[signature.Name] = true
		signatures = append(signatures, signature)
	}
	return signatures
}
