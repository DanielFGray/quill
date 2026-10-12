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
		bind := func(name string, span syntax.Span) { c.declare(name, span, origin) }
		bindType := func(name string, span syntax.Span, params []types.Param) {
			bind(name, span)
			id := c.identities[name]
			c.typeParams[id] = params
			c.typeOwners[id] = c.file
		}
		switch d := declaration.(type) {
		case *syntax.TypeDecl:
			bindType(d.Name, d.Span, d.Params)
			c.adtNames[c.identities[d.Name]] = true
			for _, constructor := range d.Constructors {
				if !d.Record || constructor.Name != d.Name {
					bind(constructor.Name, constructor.Span)
				}
			}
		case *syntax.ErrorDecl:
			bindType(d.Name, d.Span, nil)
			c.adtNames[c.identities[d.Name]] = true
		case *syntax.AliasDecl:
			bindType(d.Name, d.Span, d.Params)
		case *syntax.RefinedDecl:
			bindType(d.Name, d.Span, d.Params)
		case *syntax.PredicateAliasDecl:
			bind(d.Name, d.Span)
		case *syntax.ValueDecl:
			bind(d.Name, d.Span)
		case *syntax.RecDecl:
			bind(d.Name, d.Span)
		case *syntax.MainDecl:
			bind("main", d.Span)
		case *syntax.ServiceDecl:
			bind(d.Name, d.Span)
		case *syntax.ProtocolDecl:
			bind(d.Name, d.Span)
		case *syntax.ForeignDecl:
			for _, member := range d.Members {
				if member.Kind == syntax.ForeignType {
					bindType(member.Name, member.Span, member.Params)
				} else {
					bind(member.Name, member.Span)
				}
			}
		}
	}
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
	id := c.identities[name]
	return types.Con{Module: id.Module, Name: name, Params: c.typeParams[id]}
}

// resolveConstructor elaborates a parser name once. Checked constructors already
// carry their declaration, including when the declaring name is hidden locally.
func (c *Checker) resolveConstructor(con types.Con) types.Con {
	if con.Module == "" {
		id, found := c.identities[con.Name]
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
			predicate.Module = c.identities[predicate.Protocol].Module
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
	resolved.Methods = append([]syntax.ProtocolMethod(nil), declaration.Methods...)
	for i := range resolved.Methods {
		resolved.Methods[i].Type = c.expandAliases(resolved.Methods[i].Type)
		resolved.Methods[i].Constraints = c.elaborateConstraints(resolved.Methods[i].Constraints)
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
