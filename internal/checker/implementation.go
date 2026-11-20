package checker

import (
	"encoding/json"
	"strconv"
	"strings"

	"quill/internal/modulepath"
	"quill/internal/syntax"
	"quill/internal/types"
)

// ImplementationKey identifies the protocol and type declarations, independent
// of the module that supplies their implementation.
type ImplementationKey struct {
	Protocol DeclarationID
	// Tuple is a canonical encoding so keys remain comparable Go map keys.
	Tuple string
}

func (key ImplementationKey) String() string {
	parts := []string{key.Protocol.String()}
	constructors := key.Constructors()
	// The protocol fixes tuple arity, so a uniform tuple has one identity in
	// its export spelling. Same-type operators pay no extra emitted bytes.
	uniform := len(constructors) > 0
	for _, id := range constructors {
		uniform = uniform && id == constructors[0]
	}
	if uniform {
		constructors = constructors[:1]
	}
	for _, id := range constructors {
		parts = append(parts, id.String())
	}
	return strings.Join(parts, "/")
}

func NewImplementationKey(protocol DeclarationID, constructors ...DeclarationID) ImplementationKey {
	encoded, _ := json.Marshal(constructors)
	return ImplementationKey{Protocol: protocol, Tuple: string(encoded)}
}

func (key ImplementationKey) Constructors() []DeclarationID {
	var constructors []DeclarationID
	if err := json.Unmarshal([]byte(key.Tuple), &constructors); err != nil {
		panic("invalid implementation tuple: " + key.Tuple)
	}
	return constructors
}

func (id DeclarationID) String() string {
	return strconv.Quote(id.Module) + ":" + strconv.Quote(id.Name)
}

// rigidParamName is the unifier name of a declared type or alias parameter. The
// owner is the declaration's DeclarationID (module and name), so two modules
// that each declare Box<a> (type or alias) keep distinct rigid variables.
func rigidParamName(id DeclarationID, param string) string {
	return "rigid/" + id.String() + "/" + param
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
	case types.Func:
		return DeclarationID{Module: coreModule, Name: "Function"}, true
	case types.Slotted:
		if refined, _, nominal := types.NamedOuter(t); nominal && refined.Module != "" {
			return DeclarationID{Module: refined.Module, Name: refined.Name}, true
		}
		return DeclarationID{}, false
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
		args[i] = c.completeTypeConstructors(c.expandAliases(argument))
	}
	protocol := c.protocols[c.scope.id(declaration.Protocol)].declaration
	indices := determiningParameters(protocol)
	var constructors []DeclarationID
	valid := protocol != nil && len(args) == len(protocol.Params)
	for _, index := range indices {
		if index >= len(args) {
			valid = false
			continue
		}
		id, concrete := typeConstructorID(args[index])
		constructors = append(constructors, id)
		valid = valid && concrete && implementationArgumentValid(args[index])
	}
	for _, argument := range args {
		valid = valid && implementationArgumentValid(argument)
	}
	if len(args) == 1 && protocol != nil && len(protocol.Fundeps) == 0 {
		_, _, unaryValid := implementationHead(args)
		valid = valid && unaryValid
	}
	parts := make([]string, len(args))
	for i, argument := range args {
		parts[i] = types.Print(argument)
	}
	head := strings.Join(parts, ", ")
	owner := c.file
	if c.isCoreDecl(declaration) {
		owner = coreModule
	}
	key := NewImplementationKey(c.scope.id(declaration.Protocol), constructors...)
	return implementationInfo{declaration: declaration, key: key, args: args, head: head,
		owner: owner, context: c.elaboratePredicates(syntaxPredicates(declaration.Context))}, valid
}

// An instance is available through the same transitive import closure as its
// module. Checking unrelated roots together must not make an opt-in instance
// visible in a root that did not import its owner.
func visibleImplementations(path string, files map[string]*syntax.File, implementations map[ImplementationKey]implementationInfo) map[ImplementationKey]implementationInfo {
	visible := map[string]bool{coreModule: true}
	var visit func(string)
	visit = func(path string) {
		if visible[path] {
			return
		}
		visible[path] = true
		if file := files[path]; file != nil {
			for _, target := range modulepath.Imports(file) {
				visit(target)
			}
		}
	}
	visit(path)
	result := map[ImplementationKey]implementationInfo{}
	for key, implementation := range implementations {
		if visible[implementation.owner] {
			result[key] = implementation
		}
	}
	return result
}

// Resolve declaration references before any body needs a dictionary. These
// checkers collect metadata only; module checking still owns semantic diagnostics.
func collectImplementations(settings checkSettings, files map[string]*syntax.File, order []string) (map[ImplementationKey]implementationInfo, map[DeclarationID]protocolInfo, []Diagnostic) {
	resolvers := map[string]*Checker{}
	protocols := map[DeclarationID]protocolInfo{}
	// Core protocols and implementations are ambient: every module sees them, and
	// a user `implement Ord<T>` needs Ord in this registry (design.md#ord).
	coreChecker := newConfiguredChecker(coreModule, settings.config, settings.core, settings.coreUnions)
	for _, declaration := range settings.core {
		if protocol, ok := declaration.(*syntax.ProtocolDecl); ok {
			protocols[coreChecker.scope.id(protocol.Name)] = coreChecker.prepareProtocol(protocol)
		}
	}
	implementations := map[ImplementationKey]implementationInfo{}
	coreChecker.protocols = protocols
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
			diagnostics = append(diagnostics, Diagnostic{File: coreModule, Span: implementation.Span, Name: implementation.Protocol, Message: implementationConflict(protocols[info.key.Protocol].declaration, prior, info)})
			continue
		}
		for _, prior := range implementations {
			if prior.key.Protocol == info.key.Protocol && fundepConflict(protocols[info.key.Protocol].declaration, prior, info) {
				diagnostics = append(diagnostics, Diagnostic{File: info.owner, Span: implementation.Span, Name: implementation.Protocol, Message: implementationConflict(protocols[info.key.Protocol].declaration, prior, info)})
			}
		}
		implementations[info.key] = info
	}
	for _, path := range order {
		file := files[path]
		if file == nil {
			continue
		}
		c := newConfiguredChecker(path, settings.config, settings.core, settings.coreUnions)
		for _, declaration := range file.Declarations {
			imported, ok := declaration.(*syntax.ImportDecl)
			if !ok || imported.Wildcard() {
				continue
			}
			target := modulepath.Resolve(path, imported.Path)
			dependency := resolvers[target]
			if dependency == nil {
				continue
			}
			if imported.Braced {
				bindImportedNames(c, dependency, imported.Names)
			} else if targetFile := files[target]; targetFile != nil {
				members := map[string]DeclarationID{}
				for name := range publicNames(targetFile) {
					if id, found := importIdentity(c, dependency, name); found {
						members[name] = id
					}
				}
				c.scope.bindNamespace(imported, target, members)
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
				if id, found := dependency.scope.lookup(name); found {
					ids[name] = id
				}
			}
			return ids
		})
		for _, declaration := range file.Declarations {
			if imported, ok := declaration.(*syntax.ImportDecl); ok && imported.Wildcard() {
				if dependency := resolvers[modulepath.Resolve(path, imported.Path)]; dependency != nil {
					bindImportedNames(c, dependency, brings[imported])
				}
			}
		}
		for _, declaration := range declarations {
			if alias, ok := declaration.(*syntax.AliasDecl); ok {
				c.collectAlias(alias)
			}
			if refinement, ok := declaration.(*syntax.RefinedDecl); ok {
				c.registerRefinement(refinement.Name, refinementInfo{base: refinement.Base, binder: refinement.Binder, predicate: refinement.Predicate, span: refinement.Span})
			}
		}
		for _, declaration := range declarations {
			if protocol, ok := declaration.(*syntax.ProtocolDecl); ok {
				protocols[c.scope.id(protocol.Name)] = c.prepareProtocol(protocol)
			}
		}
		resolvers[path] = c
	}
	for _, path := range order {
		c := resolvers[path]
		if c == nil {
			continue
		}
		c.protocols = protocols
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
				diagnostics = append(diagnostics, Diagnostic{File: path, Span: implementation.Span, Name: implementation.Protocol, Message: implementationConflict(protocols[info.key.Protocol].declaration, prior, info)})
				continue
			}
			for _, prior := range implementations {
				if prior.key.Protocol == info.key.Protocol && fundepConflict(protocols[info.key.Protocol].declaration, prior, info) {
					diagnostics = append(diagnostics, Diagnostic{File: info.owner, Span: implementation.Span, Name: implementation.Protocol, Message: implementationConflict(protocols[info.key.Protocol].declaration, prior, info)})
				}
			}
			implementations[info.key] = info
		}
	}
	return implementations, protocols, diagnostics
}

// bindImportedNames binds each name in c to the declaration it means in dependency.
func bindImportedNames(c, dependency *Checker, names []syntax.ImportedName) {
	for _, name := range names {
		if id, found := importIdentity(c, dependency, name.Text); found {
			c.scope.bind(name.Text, id)
		}
	}
}

// importIdentity is the declaration name means in dependency. It gives c that
// declaration's type parameters and its alias and refinement metadata, which
// implementation heads read before the module is checked. The caller binds the
// name.
func importIdentity(c, dependency *Checker, name string) (DeclarationID, bool) {
	id, found := dependency.scope.lookup(name)
	if !found {
		return id, false
	}
	if params, found := dependency.typeParams[id]; found {
		c.typeParams[id] = params
	}
	if alias, found := dependency.aliasNamed(name); found {
		alias.target = dependency.expandAliases(alias.target)
		c.objectFor(id).alias = new(alias)
	}
	if refinement, found := dependency.refinementNamed(name); found {
		refinement.base = dependency.expandAliases(refinement.base)
		c.objectFor(id).refinement = new(refinement)
	}
	return id, true
}
