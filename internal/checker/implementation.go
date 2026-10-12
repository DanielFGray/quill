package checker

import (
	"strconv"

	"quill/internal/modulepath"
	"quill/internal/syntax"
	"quill/internal/types"
)

// ImplementationKey identifies the protocol and type declarations, independent
// of the module that supplies their implementation.
type ImplementationKey struct {
	Protocol    DeclarationID
	Constructor DeclarationID
}

func (key ImplementationKey) String() string {
	return key.Protocol.String() + "/" + key.Constructor.String()
}

func (id DeclarationID) String() string {
	return strconv.Quote(id.Module) + ":" + strconv.Quote(id.Name)
}

func predicateID(predicate types.Predicate) DeclarationID {
	return DeclarationID{Module: predicate.Module, Name: predicate.Protocol}
}

func typeConstructorID(t types.Type) (DeclarationID, bool) {
	switch t := t.(type) {
	case types.Apply:
		return constructorID(t.Con), true
	case types.Primitive:
		return DeclarationID{Module: coreModule, Name: types.Print(t)}, true
	default:
		return DeclarationID{}, false
	}
}

func (c *Checker) prepareProtocol(declaration *syntax.ProtocolDecl) protocolInfo {
	owner := c.file
	if c.isCoreDecl(declaration) {
		owner = coreModule
	}
	info := protocolInfo{declaration: c.elaborateProtocol(declaration), owner: owner,
		requires: c.elaboratePredicates(syntaxPredicates(declaration.Requires)), constraints: map[string][]types.Predicate{}}
	for _, method := range declaration.Methods {
		info.constraints[method.Name] = c.elaboratePredicates(syntaxPredicates(method.Constraints))
	}
	return info
}

func (c *Checker) implementationInfo(declaration *syntax.ImplementDecl) (implementationInfo, bool) {
	args := make([]types.Type, len(declaration.Args))
	for i, argument := range declaration.Args {
		args[i] = c.completeTypeConstructors(argument)
	}
	head, constructor, valid := implementationHead(args)
	owner := c.file
	if c.isCoreDecl(declaration) {
		owner = coreModule
	}
	key := ImplementationKey{Protocol: c.identities[declaration.Protocol], Constructor: constructor}
	return implementationInfo{declaration: declaration, key: key, args: args, head: head,
		owner: owner, context: c.elaboratePredicates(syntaxPredicates(declaration.Context))}, valid
}

// Resolve declaration references before any body needs a dictionary. These
// checkers collect metadata only; module checking still owns semantic diagnostics.
func collectImplementations(settings checkSettings, files map[string]*syntax.File, order []string) (map[ImplementationKey]implementationInfo, map[DeclarationID]protocolInfo, []Diagnostic) {
	resolvers := map[string]*Checker{}
	protocols := map[DeclarationID]protocolInfo{}
	// Core protocols and implementations are ambient: every module sees them, and
	// a user `implement Ord<T>` needs Ord in this registry (design.md#ord).
	coreChecker := newConfiguredChecker(coreModule, settings.config, settings.core)
	for _, declaration := range settings.core {
		if protocol, ok := declaration.(*syntax.ProtocolDecl); ok {
			protocols[coreChecker.identities[protocol.Name]] = coreChecker.prepareProtocol(protocol)
		}
	}
	implementations := map[ImplementationKey]implementationInfo{}
	var diagnostics []Diagnostic
	for _, declaration := range settings.core {
		implementation, ok := declaration.(*syntax.ImplementDecl)
		if !ok {
			continue
		}
		info, valid := coreChecker.implementationInfo(implementation)
		if !valid || !implementationContextVariablesValid(implementation) {
			continue
		}
		if _, declared := protocols[info.key.Protocol]; !declared {
			continue
		}
		if prior, duplicate := implementations[info.key]; duplicate {
			diagnostics = append(diagnostics, Diagnostic{File: coreModule, Span: implementation.Span, Name: implementation.Protocol, Message: "protocol: duplicate implementation for " + prior.head})
			continue
		}
		implementations[info.key] = info
	}
	for _, path := range order {
		file := files[path]
		if file == nil {
			continue
		}
		c := newConfiguredChecker(path, settings.config, settings.core)
		for _, declaration := range file.Declarations {
			if imported, ok := declaration.(*syntax.ImportDecl); ok && imported.Braced {
				if dependency := resolvers[modulepath.Resolve(path, imported.Path)]; dependency != nil {
					for _, name := range imported.Names {
						importIdentity(c, dependency, name.Text)
					}
				}
			}
		}
		declarations := file.Declarations
		c.collectDeclarations(declarations)
		// An import without braces binds after the file's own declarations, so
		// a name the file declares is never overwritten by an import. An ambiguous
		// name stays unbound here; checkAll reports its uses.
		brings, _ := wildcardImports(file, declaredNameSet(declarations), func(imp *syntax.ImportDecl) map[string]DeclarationID {
			target := modulepath.Resolve(path, imp.Path)
			dependency, targetFile := resolvers[target], files[target]
			if dependency == nil || targetFile == nil {
				return nil
			}
			ids := map[string]DeclarationID{}
			for name := range publicNames(targetFile) {
				if id, found := dependency.identities[name]; found {
					ids[name] = id
				}
			}
			return ids
		})
		for _, declaration := range file.Declarations {
			if imported, ok := declaration.(*syntax.ImportDecl); ok && !imported.Braced {
				if dependency := resolvers[modulepath.Resolve(path, imported.Path)]; dependency != nil {
					for _, name := range brings[imported] {
						importIdentity(c, dependency, name.Text)
					}
				}
			}
		}
		for _, declaration := range declarations {
			if alias, ok := declaration.(*syntax.AliasDecl); ok {
				c.collectAlias(alias)
			}
			if refinement, ok := declaration.(*syntax.RefinedDecl); ok {
				c.refinements[refinement.Name] = refinementInfo{base: refinement.Base, binder: refinement.Binder, predicate: refinement.Predicate, span: refinement.Span}
			}
		}
		for _, declaration := range declarations {
			if protocol, ok := declaration.(*syntax.ProtocolDecl); ok {
				protocols[c.identities[protocol.Name]] = c.prepareProtocol(protocol)
			}
		}
		resolvers[path] = c
	}
	for _, path := range order {
		c := resolvers[path]
		if c == nil {
			continue
		}
		for _, declaration := range files[path].Declarations {
			implementation, ok := declaration.(*syntax.ImplementDecl)
			if !ok || (implementation.DerivedFrom != nil && !c.derivesProtocol(implementation)) {
				continue
			}
			info, valid := c.implementationInfo(implementation)
			if !valid || !implementationContextVariablesValid(implementation) {
				continue
			}
			if _, declared := protocols[info.key.Protocol]; !declared {
				continue
			}
			if prior, duplicate := implementations[info.key]; duplicate {
				diagnostics = append(diagnostics, Diagnostic{File: path, Span: implementation.Span, Name: implementation.Protocol, Message: "protocol: duplicate implementation for " + prior.head})
				continue
			}
			implementations[info.key] = info
		}
	}
	return implementations, protocols, diagnostics
}

// importIdentity binds a name a braced or brace-less import brings into c, with
// the declaration identity and the alias and refinement metadata it has in
// dependency. Implementation heads read these before the module is checked.
func importIdentity(c, dependency *Checker, name string) {
	id, found := dependency.identities[name]
	if !found {
		return
	}
	c.identities[name] = id
	if params, found := dependency.typeParams[id]; found {
		c.typeParams[id] = params
	}
	if alias, found := dependency.aliases[name]; found {
		alias.target = dependency.expandAliases(alias.target)
		c.aliases[name] = alias
	}
	if refinement, found := dependency.refinements[name]; found {
		refinement.base = dependency.expandAliases(refinement.base)
		c.refinements[name] = refinement
	}
}
