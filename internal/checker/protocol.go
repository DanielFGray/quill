package checker

import (
	"fmt"
	"sort"
	"strings"

	"quill/internal/syntax"
	"quill/internal/types"
)

type protocolInfo struct {
	declaration *syntax.ProtocolDecl
	owner       string
	paramKinds  []string
	requires    []types.Predicate
	constraints map[string][]types.Predicate
}

type implementationInfo struct {
	declaration *syntax.ImplementDecl
	key         ImplementationKey
	args        []types.Type
	head        string
	owner       string
	context     []types.Predicate
}

func (c *Checker) validateProtocols(declarations []syntax.Decl) {
	for _, declaration := range declarations {
		switch declaration := declaration.(type) {
		case *syntax.ValueDecl:
			c.validateProtocolConstraints(declaration.Constraints)
		case *syntax.RecDecl:
			c.validateProtocolConstraints(declaration.Constraints)
		case *syntax.MainDecl:
			c.validateProtocolConstraints(declaration.Constraints)
		case *syntax.TypeSig:
			c.validateProtocolConstraints(declaration.Constraints)
		}
	}
	for _, declaration := range declarations {
		protocol, ok := declaration.(*syntax.ProtocolDecl)
		if !ok {
			continue
		}
		methodNames := map[string]bool{}
		c.validateFundeps(protocol)
		for _, method := range protocol.Methods {
			if methodNames[method.Name] {
				c.report(method.Span, method.Name, "protocol: duplicate method", nil, nil)
			}
			methodNames[method.Name] = true
			for _, parameter := range protocol.Params {
				if !typeMentionsVar(method.Type, parameter.Name) {
					c.report(method.Span, method.Name, "protocol: method does not mention parameter "+parameter.Name, nil, nil)
				}
			}
			if err := c.u.DefaultKinds(method.Type); err != nil {
				c.report(method.Span, method.Name, err.Error(), nil, nil)
			}
			c.validateProtocolConstraints(method.Constraints)
		}
		c.validateProtocolConstraints(protocol.Requires)
		for _, parameter := range protocol.Params {
			if err := c.u.DefaultKinds(parameter); err != nil {
				c.report(protocol.Span, protocol.Name, "protocol: cannot infer parameter kind: "+err.Error(), nil, nil)
			}
		}
		info := c.protocols[c.identities[protocol.Name]]
		info.paramKinds = make([]string, len(protocol.Params))
		for i, parameter := range protocol.Params {
			info.paramKinds[i] = c.u.KindOfVariable(parameter)
		}
		c.protocols[c.identities[protocol.Name]] = info
	}
	c.validateRequirementCycles(declarations)
	for _, declaration := range declarations {
		implementation, ok := declaration.(*syntax.ImplementDecl)
		if !ok {
			continue
		}
		if implementation.DerivedFrom != nil && !c.derivesProtocol(implementation) {
			c.report(implementation.Span, implementation.Protocol, "derive: cannot derive "+implementation.Protocol+"; only the prelude's Decode and Encode derive", nil, nil)
			continue
		}
		protocol, exists := c.protocols[c.identities[implementation.Protocol]]
		if !exists {
			c.report(implementation.Span, implementation.Protocol, c.unboundMessage(implementation.Protocol, "protocol: unknown protocol", nil), nil, nil)
			continue
		}
		registeredInfo, valid := c.implementationInfo(implementation)
		if !valid {
			_, record := implementation.Args[0].(types.RecordType)
			if len(implementation.Args) == 1 && (types.IsRow(implementation.Args[0]) || record) {
				c.report(implementation.Span, implementation.Protocol, "protocol: implementation over a capability or row is forbidden", nil, nil)
				continue
			}
			c.report(implementation.Span, implementation.Protocol, "protocol: implementation head must be a type constructor applied to distinct variables (got "+types.Print(implementation.Args[0])+")", nil, nil)
			continue
		}
		if len(implementation.Args) != len(protocol.declaration.Params) {
			c.report(implementation.Span, implementation.Protocol, "protocol: implementation argument count mismatch", nil, nil)
			continue
		}
		if !c.validateFundepCoverage(protocol.declaration, implementation) {
			continue
		}
		validHead := true
		for i, argument := range implementation.Args {
			if applied, ok := argument.(types.Apply); ok {
				if _, alias := c.aliases[applied.Con.Name]; alias {
					c.report(implementation.Span, applied.Con.Name, "protocol: an alias cannot be an implementation target", nil, nil)
					validHead = false
					continue
				}
			}
			kindArgument := c.completeTypeConstructors(argument)
			diagnosticsBefore := len(c.diagnostics)
			c.validateImplementationType(kindArgument, implementation.Span)
			if len(c.diagnostics) != diagnosticsBefore {
				validHead = false
			}
			if err := c.u.DefaultKinds(kindArgument); err != nil {
				c.report(implementation.Span, implementation.Protocol, "protocol: implementation head kind mismatch: "+err.Error(), argument, nil)
				validHead = false
				continue
			}
			actual, err := c.u.KindOf(kindArgument)
			want := c.protocolParameterKind(protocol, i)
			if err != nil || actual != want {
				c.report(implementation.Span, implementation.Protocol, "protocol: implementation head kind mismatch (got "+actual+", want "+want+")", argument, nil)
				validHead = false
			}
		}
		if !validHead {
			continue
		}
		diagnosticsBeforeContext := len(c.diagnostics)
		c.validateProtocolConstraints(implementation.Context)
		contextValid := len(c.diagnostics) == diagnosticsBeforeContext
		for _, constraint := range implementation.Context {
			if !implementationContextPredicateValid(implementation, constraint) {
				c.report(constraint.Span, constraint.Protocol, "protocol: context predicate must use only type variables of the head: "+c.constraintDisplay(syntaxPredicates([]syntax.ProtocolConstraint{constraint})[0]), nil, nil)
				contextValid = false
			}
		}
		if !contextValid {
			continue
		}
		key := registeredInfo.key
		if prior, duplicate := c.implementations[key]; duplicate {
			c.report(implementation.Span, implementation.Protocol, implementationConflict(protocol.declaration, prior, registeredInfo), nil, nil)
			continue
		}
		c.implementations[key] = registeredInfo
		if registeredInfo.owner != coreModule && !c.implementationIsLocal(protocol, registeredInfo.key) {
			c.report(implementation.Span, implementation.Protocol, "protocol: orphan implementation", nil, nil)
		}
		provided := map[string]bool{}
		for _, method := range implementation.Methods {
			if provided[method.Name] {
				c.report(method.Span, method.Name, "protocol: duplicate implementation method", nil, nil)
			}
			provided[method.Name] = true
			if !protocolHasMethod(protocol.declaration, method.Name) {
				c.report(method.Span, method.Name, "protocol: extra implementation method", nil, nil)
			}
		}
		for _, method := range protocol.declaration.Methods {
			// A derived body is the emitter's walk, so the programmer provides no method.
			if !provided[method.Name] && implementation.DerivedFrom == nil {
				c.report(implementation.Span, method.Name, "protocol: missing implementation method", nil, nil)
			}
		}
	}
	c.validateDerivations(declarations)
	c.validateSuperclassImplementations(declarations)
}

func (c *Checker) completeTypeConstructors(t types.Type) types.Type {
	switch t := t.(type) {
	case types.Apply:
		t.Con = c.resolveConstructor(t.Con)
		args := make([]types.Type, len(t.Args))
		for i, arg := range t.Args {
			args[i] = c.completeTypeConstructors(arg)
		}
		t.Args = args
		return t
	case types.ApplyVar:
		args := make([]types.Type, len(t.Args))
		for i, arg := range t.Args {
			args[i] = c.completeTypeConstructors(arg)
		}
		t.Args = args
		return t
	case types.Func:
		return t.Map(c.completeTypeConstructors)
	case types.RecordType:
		return types.Record(c.completeTypeConstructors(t.Row()))
	case types.RowExtend:
		return types.Member(t.Label, c.completeTypeConstructors(t.Value()), c.completeTypeConstructors(t.Tail()))
	case types.RowCase:
		return types.Case(t.Label, c.completeTypeConstructors(t.Value()), c.completeTypeConstructors(t.Tail()))
	default:
		return t
	}
}

func (c *Checker) validateProtocolConstraints(constraints []syntax.ProtocolConstraint) {
	for _, constraint := range constraints {
		protocol, ok := c.protocols[c.identities[constraint.Protocol]]
		if !ok {
			c.report(constraint.Span, constraint.Protocol, c.unboundMessage(constraint.Protocol, "protocol: unknown protocol", nil), nil, nil)
			continue
		}
		if len(constraint.Args) != len(protocol.declaration.Params) {
			c.report(constraint.Span, constraint.Protocol, "protocol: constraint argument count mismatch", nil, nil)
			continue
		}
	}
}

func (c *Checker) validateProtocolConstraintKinds(declarations []syntax.Decl) {
	validate := func(constraints []syntax.ProtocolConstraint) {
		for _, constraint := range constraints {
			protocol, ok := c.protocols[c.identities[constraint.Protocol]]
			if !ok || len(constraint.Args) != len(protocol.declaration.Params) {
				continue
			}
			for i, argument := range constraint.Args {
				argument = c.expandAliases(argument)
				if err := c.u.DefaultKinds(argument); err != nil {
					c.report(constraint.Span, constraint.Protocol, "protocol: constraint kind mismatch: "+err.Error(), argument, nil)
					continue
				}
				c.validateTypeStructure(argument, constraint.Span)
				actual, err := c.u.KindOf(argument)
				if err != nil || actual != c.protocolParameterKind(protocol, i) {
					c.report(constraint.Span, constraint.Protocol, "protocol: constraint kind mismatch", argument, nil)
				}
			}
		}
	}
	for _, declaration := range declarations {
		switch declaration := declaration.(type) {
		case *syntax.ValueDecl:
			validate(declaration.Constraints)
		case *syntax.RecDecl:
			validate(declaration.Constraints)
		case *syntax.MainDecl:
			validate(declaration.Constraints)
		case *syntax.TypeSig:
			validate(declaration.Constraints)
		case *syntax.ProtocolDecl:
			validate(declaration.Requires)
			for _, method := range declaration.Methods {
				validate(method.Constraints)
			}
		case *syntax.ImplementDecl:
			validate(declaration.Context)
		}
	}
}

func (c *Checker) protocolParameterKind(protocol protocolInfo, index int) string {
	if index < len(protocol.paramKinds) {
		return protocol.paramKinds[index]
	}
	return c.u.KindOfVariable(protocol.declaration.Params[index])
}

func (c *Checker) validateRequirementCycles(declarations []syntax.Decl) {
	state := map[DeclarationID]uint8{}
	var visit func(DeclarationID)
	visit = func(id DeclarationID) {
		if state[id] == 2 {
			return
		}
		p, exists := c.protocols[id]
		if !exists {
			return
		}
		if state[id] == 1 {
			c.report(p.declaration.Span, id.Name, "protocol: cyclic requires", nil, nil)
			return
		}
		state[id] = 1
		for _, required := range p.requires {
			visit(predicateID(required))
		}
		state[id] = 2
	}
	for _, declaration := range declarations {
		if protocol, ok := declaration.(*syntax.ProtocolDecl); ok {
			visit(c.identities[protocol.Name])
		}
	}
}

func (c *Checker) validateSuperclassImplementations(declarations []syntax.Decl) {
	for _, declaration := range declarations {
		decl, ok := declaration.(*syntax.ImplementDecl)
		if !ok || len(decl.Args) == 0 {
			continue
		}
		info, valid := c.implementationInfo(decl)
		if !valid {
			continue
		}
		implementation, exists := c.implementations[info.key]
		if !exists {
			continue
		}
		for _, wanted := range c.implementationSuperclassPredicates(implementation) {
			if c.dictionaryFor(implementation.context, wanted) == nil {
				c.report(implementation.declaration.Span, implementation.key.Protocol.Name, "protocol: missing superclass implementation "+wanted.Protocol, nil, nil)
			}
		}
	}
}

func (c *Checker) resolvePredicates(predicates []types.Predicate, span syntax.Span) []types.Predicate {
	for {
		c.improvePredicates(predicates, span)
		predicates = normalizePredicates(c.u, predicates)
		before := make([]string, len(predicates))
		for i, predicate := range predicates {
			before[i] = predicate.Module + constraintKey(predicate)
		}
		var unresolved []types.Predicate
		for _, predicate := range predicates {
			if predicateID(predicate) == CoreGatherDeclarationID {
				reduced, failed, fault := c.reduceGather(predicate)
				if failed != nil {
					message := "protocol: no implementation for " + c.constraintDisplay(*failed)
					if fault != "" {
						message = fault
					}
					c.report(span, failed.Protocol, message, nil, nil)
				} else {
					unresolved = append(unresolved, reduced...)
				}
				continue
			}
			reduced, failed := c.reducePredicate(predicate)
			if failed != nil {
				c.report(span, failed.Protocol, "protocol: no implementation for "+c.constraintDisplay(*failed), nil, nil)
			} else {
				unresolved = append(unresolved, reduced...)
			}
		}
		unresolved = normalizePredicates(c.u, unresolved)
		after := make([]string, len(unresolved))
		for i, predicate := range unresolved {
			after[i] = predicate.Module + constraintKey(predicate)
		}
		if strings.Join(before, "\n") == strings.Join(after, "\n") {
			return unresolved
		}
		predicates = unresolved
	}
}

func (c *Checker) dictionaryFor(assumptions []types.Predicate, wanted types.Predicate) DictionaryArgument {
	wanted = resolvePredicate(c.u, wanted)
	for index, assumption := range assumptions {
		assumption = resolvePredicate(c.u, assumption)
		if predicateEqual(c.u, assumption, wanted) {
			return ParameterDictionary{Index: index}
		}
		if path, ok := c.superclassPath(assumption, wanted, nil); ok {
			return ProjectionDictionary{Index: index, Path: path}
		}
	}
	if dictionary := c.gatherDictionary(wanted); dictionary != nil {
		return dictionary
	}
	implementation, context, found := c.implementationFor(wanted)
	if found {
		key := implementation.key
		if len(context) == 0 {
			return ImplementationDictionary{Key: key, Module: implementation.owner}
		}
		arguments := make([]DictionaryArgument, len(context))
		for i, predicate := range context {
			arguments[i] = c.dictionaryFor(assumptions, predicate)
			if arguments[i] == nil {
				return nil
			}
		}
		return AppliedImplementationDictionary{Key: key, Module: implementation.owner, Arguments: arguments}
	}
	return nil
}

func (c *Checker) superclassPath(source, wanted types.Predicate, seen []types.Predicate) ([]DeclarationID, bool) {
	if len(source.Args) == 0 {
		return nil, false
	}
	for _, previous := range seen {
		if predicateEqual(c.u, previous, source) {
			return nil, false
		}
	}
	seen = append(seen, source)
	protocol, ok := c.protocols[predicateID(source)]
	if !ok || len(source.Args) != len(protocol.declaration.Params) {
		return nil, false
	}
	replacements := map[string]types.Type{}
	for i, parameter := range protocol.declaration.Params {
		replacements[parameter.Name] = source.Args[i]
	}
	for _, required := range protocol.requires {
		args := make([]types.Type, len(required.Args))
		for i, argument := range required.Args {
			args[i] = c.u.Resolve(types.Substitute(argument, replacements))
		}
		parent := types.Predicate{Module: required.Module, Protocol: required.Protocol, Args: args}
		if predicateEqual(c.u, parent, wanted) {
			return []DeclarationID{predicateID(required)}, true
		}
		if tail, ok := c.superclassPath(parent, wanted, seen); ok {
			return append([]DeclarationID{predicateID(required)}, tail...), true
		}
	}
	return nil, false
}

func (c *Checker) elaborateDictionaries(expression Expr, assumptions []types.Predicate) {
	if expression == nil {
		return
	}
	info := expression.Info()
	if info != nil {
		info.Dictionaries = make([]DictionaryArgument, len(info.Predicates))
		for i, predicate := range info.Predicates {
			info.Dictionaries[i] = c.dictionaryFor(assumptions, predicate)
			if info.Dictionaries[i] == nil {
				c.reportMissingDictionary(info.Span, predicate)
			}
		}
	}
	switch expression := expression.(type) {
	case *Lambda:
		c.elaborateDictionaries(expression.Body, assumptions)
	case *Call:
		c.elaborateDictionaries(expression.Function, assumptions)
		for _, argument := range expression.Arguments {
			c.elaborateDictionaries(argument, assumptions)
		}
	case *Construct:
		for _, field := range expression.Fields {
			c.elaborateDictionaries(field.Value, assumptions)
		}
	case *Record:
		for _, field := range expression.Fields {
			c.elaborateDictionaries(field.Value, assumptions)
		}
	case *Array:
		for _, element := range expression.Elements {
			c.elaborateDictionaries(element.Value, assumptions)
		}
	case *Tuple:
		for _, element := range expression.Elements {
			c.elaborateDictionaries(element, assumptions)
		}
	case *Update:
		c.elaborateDictionaries(expression.Base, assumptions)
		for _, field := range expression.Fields {
			c.elaborateDictionaries(field.Value, assumptions)
		}
	case *Select:
		c.elaborateDictionaries(expression.Value, assumptions)
	case *Unary:
		c.elaborateDictionaries(expression.Operand, assumptions)
	case *Binary:
		c.elaborateDictionaries(expression.Left, assumptions)
		c.elaborateDictionaries(expression.Right, assumptions)
	case *If:
		c.elaborateDictionaries(expression.Condition, assumptions)
		c.elaborateDictionaries(expression.Then, assumptions)
		c.elaborateDictionaries(expression.Else, assumptions)
	case *Match:
		c.elaborateDictionaries(expression.Value, assumptions)
		for _, arm := range expression.Arms {
			c.elaborateDictionaries(arm.Body, assumptions)
		}
	case *Let:
		for _, binding := range expression.Bindings {
			c.elaborateDictionaries(binding.Value, assumptions)
		}
		c.elaborateDictionaries(expression.Body, assumptions)
	case *Do:
		for _, step := range expression.Steps {
			c.elaborateDictionaries(step.Value, assumptions)
		}
	case *Provide:
		c.elaborateDictionaries(expression.LayersExpr, assumptions)
		c.elaborateDictionaries(expression.Body, assumptions)
	}
}

// reportMissingDictionary keeps an unresolved elaboration from reaching the
// emitter as a nil dictionary. Predicate resolution reports ordinary missing
// implementations first; this catches a lost assumption or ordering error.
func (c *Checker) reportMissingDictionary(span syntax.Span, predicate types.Predicate) {
	if len(c.diagnostics) > 0 {
		return
	}
	key := c.constraintDisplay(resolvePredicate(c.u, predicate))
	message := "protocol: no dictionary source for " + key
	c.report(span, predicate.Protocol, message, nil, nil)
}

func predicateEqual(unifier *types.Unifier, a, b types.Predicate) bool {
	if predicateID(a) != predicateID(b) || len(a.Args) != len(b.Args) {
		return false
	}
	for i := range a.Args {
		if !types.Equal(unifier.Resolve(a.Args[i]), unifier.Resolve(b.Args[i])) {
			return false
		}
	}
	return true
}

func (c *Checker) predicateEntailed(assumptions []types.Predicate, wanted types.Predicate) bool {
	return c.dictionaryFor(assumptions, wanted) != nil
}

func resolvePredicate(unifier *types.Unifier, predicate types.Predicate) types.Predicate {
	args := make([]types.Type, len(predicate.Args))
	for i, argument := range predicate.Args {
		args[i] = unifier.Resolve(argument)
	}
	return types.Predicate{Module: predicate.Module, Protocol: predicate.Protocol, Args: args}
}

func (c *Checker) predicateHasAmbiguousVariable(predicate types.Predicate, typ types.Type, context []types.Predicate) bool {
	known := map[string]bool{}
	for _, name := range typeVariableNames(c.u.Resolve(typ)) {
		known[name] = true
	}
	for changed := true; changed; {
		changed = false
		for _, relation := range context {
			protocol := c.protocols[predicateID(relation)].declaration
			if protocol == nil || len(protocol.Params) != len(relation.Args) {
				continue
			}
			for _, dependency := range protocol.Fundeps {
				ready := true
				for i, parameter := range protocol.Params {
					for _, name := range dependency.Determining {
						if parameter.Name == name {
							for _, variable := range typeVariableNames(c.u.Resolve(relation.Args[i])) {
								ready = ready && known[variable]
							}
						}
					}
				}
				if !ready {
					continue
				}
				for i, parameter := range protocol.Params {
					for _, name := range dependency.Determined {
						if parameter.Name == name {
							for _, variable := range typeVariableNames(c.u.Resolve(relation.Args[i])) {
								if !known[variable] {
									known[variable] = true
									changed = true
								}
							}
						}
					}
				}
			}
		}
	}
	for _, argument := range predicate.Args {
		for _, name := range typeVariableNames(c.u.Resolve(argument)) {
			if !known[name] {
				return true
			}
		}
	}
	return false
}

func typeVariableNames(t types.Type) []string {
	seen := map[string]bool{}
	var names []string
	var walk func(types.Type)
	walk = func(t types.Type) {
		switch t := t.(type) {
		case types.Var:
			if !seen[t.Name] {
				seen[t.Name] = true
				names = append(names, t.Name)
			}
		case types.ApplyVar:
			if !seen[t.Head.Name] {
				seen[t.Head.Name] = true
				names = append(names, t.Head.Name)
			}
			for _, a := range t.Args {
				walk(a)
			}
		case types.Apply:
			for _, a := range t.Args {
				walk(a)
			}
		case types.Func:
			for _, p := range t.Parameters() {
				walk(p)
			}
			walk(t.Result())
		case types.RecordType:
			walk(t.Row())
		case types.RowExtend:
			walk(t.Value())
			walk(t.Tail())
		case types.RowCase:
			walk(t.Value())
			walk(t.Tail())
		}
	}
	walk(t)
	return names
}

func (c *Checker) implementationIsLocal(protocol protocolInfo, key ImplementationKey) bool {
	// The prelude owns opt-in instances for language types. Other modules own
	// an instance only through its protocol or a determining operand type.
	if protocol.owner == c.file || c.file == coreModule || c.file == syntax.PreludePath {
		return true
	}
	for _, constructor := range key.Constructors() {
		if c.typeOwners[constructor] == c.file {
			return true
		}
	}
	return false
}

func (c *Checker) checkImplementationMethods(declarations []syntax.Decl) []CheckedImplementation {
	var checked []CheckedImplementation
	for _, declaration := range declarations {
		implementation, ok := declaration.(*syntax.ImplementDecl)
		if !ok {
			continue
		}
		protocol, exists := c.protocols[c.identities[implementation.Protocol]]
		if !exists || len(implementation.Args) != len(protocol.declaration.Params) {
			continue
		}
		info, valid := c.implementationInfo(implementation)
		registered, registeredHere := c.implementations[info.key]
		if !valid || !registeredHere || registered.declaration != implementation {
			continue
		}
		methods := c.checkImplementationMethodBodies(implementation, registered, protocol)
		// Primitive Ord dictionaries are emitted as an inline object when a
		// generic use needs one; they are not module bindings (design.md#ord).
		if isCoreOrdPrimitive(registered.key) {
			continue
		}
		// The same holds for the arithmetic and Append primitives
		// (design.md#operator-protocols).
		if isCoreOperatorPrimitive(registered.key) {
			continue
		}
		checkedImplementation := CheckedImplementation{Key: registered.key, Module: registered.owner, Head: c.completeTypeConstructors(implementation.Args[0]), Context: registered.context, Methods: methods}
		if implementation.DerivedFrom != nil {
			checkedImplementation.Derived = c.derivedShape(implementation.DerivedFrom)
		}
		for _, superclass := range c.implementationSuperclassPredicates(registered) {
			checkedImplementation.Superclasses = append(checkedImplementation.Superclasses, c.dictionaryFor(registered.context, superclass))
		}
		checked = append(checked, checkedImplementation)
	}
	return checked
}

// checkImplementationMethodBodies types each method of one implementation and
// reports a missing context when the body needs a dictionary the head does not
// assume. Primitive Ord implementations are checked here and then dropped from
// the program's emitted dictionaries.
func (c *Checker) checkImplementationMethodBodies(implementation *syntax.ImplementDecl, registered implementationInfo, protocol protocolInfo) []CheckedMethod {
	replacements := make(map[string]types.Type, len(protocol.declaration.Params))
	for i, parameter := range protocol.declaration.Params {
		replacements[parameter.Name] = implementation.Args[i]
	}
	methodTypes := map[string]types.Qualified{}
	for _, method := range protocol.declaration.Methods {
		methodTypes[method.Name] = c.u.InstantiateQualified(types.Qualified{Type: c.expandAliases(types.Substitute(method.Type, replacements)), Predicates: registered.context})
	}
	var methods []CheckedMethod
	for _, method := range implementation.Methods {
		scheme, found := methodTypes[method.Name]
		if !found {
			continue
		}
		c.activePredicates = nil
		expected := scheme.Type
		body := c.infer(method.Body, nil, expected)
		c.flow(method.Span, method.Name, expected, body.Info().Type, method.Body)
		unresolved := c.resolvePredicates(c.activePredicates, method.Span)
		for _, predicate := range unresolved {
			if !c.predicateEntailed(scheme.Predicates, predicate) {
				c.report(method.Span, method.Name, "protocol: missing context "+c.constraintDisplay(predicate), nil, nil)
			}
		}
		methods = append(methods, CheckedMethod{Name: method.Name, Type: expected, Value: body, Dictionaries: scheme.Predicates})
	}
	return methods
}

// isCoreOrdPrimitive reports the Ord implementations whose comparisons emit as
// the plain JavaScript operator, so they have no module dictionary.
func isCoreOrdPrimitive(key ImplementationKey) bool {
	if key.Protocol != CoreOrdDeclarationID || len(key.Constructors()) != 1 {
		return false
	}
	switch key.Constructors()[0].Name {
	case "int", "float", "string":
		return key.Constructors()[0].Module == coreModule
	}
	return false
}

// isCoreOperatorPrimitive reports the core implementations of the arithmetic
// and Append protocols whose uses emit as the plain JavaScript operator, so they
// have no module dictionary (design.md#operator-protocols). The comparison half
// is isCoreOrdPrimitive.
func isCoreOperatorPrimitive(key ImplementationKey) bool {
	constructors := key.Constructors()
	if len(constructors) == 0 || constructors[0].Module != coreModule {
		return false
	}
	if key.Protocol == CoreAddDeclarationID || key.Protocol == CoreSubDeclarationID || key.Protocol == CoreMulDeclarationID || key.Protocol == CoreDivDeclarationID {
		if len(constructors) != 2 || constructors[0] != constructors[1] {
			return false
		}
	} else if len(constructors) != 1 {
		return false
	}
	switch key.Protocol {
	case CoreAddDeclarationID, CoreSubDeclarationID, CoreMulDeclarationID, CoreNegDeclarationID:
		return key.Constructors()[0].Name == "int" || key.Constructors()[0].Name == "float"
	case CoreDivDeclarationID:
		return key.Constructors()[0].Name == "float"
	case CoreAppendDeclarationID:
		return key.Constructors()[0].Name == "string" || key.Constructors()[0].Name == "Array"
	}
	return false
}

func protocolHasMethod(protocol *syntax.ProtocolDecl, name string) bool {
	for _, method := range protocol.Methods {
		if method.Name == name {
			return true
		}
	}
	return false
}

func implementationHead(args []types.Type) (string, DeclarationID, bool) {
	if len(args) != 1 {
		return "", DeclarationID{}, false
	}
	var constructor DeclarationID
	var variables []types.Type
	switch head := args[0].(type) {
	case types.Apply:
		constructor = constructorID(head.Con)
		variables = head.Args
	case types.Primitive:
		constructor = DeclarationID{Module: coreModule, Name: types.Print(head)}
	case types.Refined:
		// A named refined type is a valid implementation head (like a nominal type).
		if head.Module != "" {
			constructor = DeclarationID{Module: head.Module, Name: head.Name}
			// A refined type has no type variables in its head; the base type is fixed.
			variables = nil
		} else {
			return "", DeclarationID{}, false
		}
	case types.ApplyVar:
		return "", DeclarationID{}, false
	default:
		return "", DeclarationID{}, false
	}
	seen := map[string]bool{}
	for _, argument := range variables {
		name, ok := headVariable(argument)
		if !ok || seen[name] {
			return "", DeclarationID{}, false
		}
		seen[name] = true
	}
	result := constructor != (DeclarationID{})
	return types.Print(args[0]), constructor, result
}

// headVariable names the variable an implementation head argument stands for. In
// a record slot such as Effect's R the variable form is `{ | r }`
// (design.md#r-is-a-record), so that counts as the variable r.
func headVariable(t types.Type) (string, bool) {
	switch t := t.(type) {
	case types.Var:
		return t.Name, true
	case types.RowVar:
		return t.Name, true
	case types.RecordType:
		if v, ok := types.OpenRecordVariable(t); ok {
			return v.Name, true
		}
	}
	return "", false
}

func typeMentionsVar(t types.Type, name string) bool {
	switch t := t.(type) {
	case types.Var:
		return t.Name == name
	case types.Apply:
		for _, arg := range t.Args {
			if typeMentionsVar(arg, name) {
				return true
			}
		}
	case types.ApplyVar:
		if t.Head.Name == name {
			return true
		}
		for _, arg := range t.Args {
			if typeMentionsVar(arg, name) {
				return true
			}
		}
	case types.Func:
		for _, p := range t.Parameters() {
			if typeMentionsVar(p, name) {
				return true
			}
		}
		return typeMentionsVar(t.Result(), name)
	case types.RecordType:
		return typeMentionsVar(t.Row(), name)
	case types.RowExtend:
		return typeMentionsVar(t.Value(), name) || typeMentionsVar(t.Tail(), name)
	case types.RowCase:
		return typeMentionsVar(t.Value(), name) || typeMentionsVar(t.Tail(), name)
	}
	return false
}

func constraintKey(constraint types.Predicate) string {
	key := constraint.Protocol + "<"
	for index, argument := range constraint.Args {
		if index > 0 {
			key += ","
		}
		key += fmt.Sprint(types.Print(argument))
	}
	return key + ">"
}

// constraintDisplay is constraintKey for a diagnostic. A declared variable keeps
// its name; any other free variable prints as a hole (?, ?a, …), not as a
// unifier name (a1, r8).
func (c *Checker) constraintDisplay(constraint types.Predicate) string {
	key := constraint.Protocol + "<"
	for index, argument := range constraint.Args {
		if index > 0 {
			key += ","
		}
		key += c.u.PrintDeclared(argument)
	}
	return key + ">"
}

func syntaxPredicates(constraints []syntax.ProtocolConstraint) []types.Predicate {
	predicates := make([]types.Predicate, len(constraints))
	for i, constraint := range constraints {
		predicates[i] = types.Predicate{Protocol: constraint.Protocol, Args: append([]types.Type(nil), constraint.Args...)}
	}
	return predicates
}

func normalizePredicates(unifier *types.Unifier, predicates []types.Predicate) []types.Predicate {
	resolved := make([]types.Predicate, len(predicates))
	for i, predicate := range predicates {
		args := make([]types.Type, len(predicate.Args))
		for j, argument := range predicate.Args {
			args[j] = unifier.Resolve(argument)
		}
		resolved[i] = types.Predicate{Module: predicate.Module, Protocol: predicate.Protocol, Args: args}
	}
	sort.SliceStable(resolved, func(i, j int) bool {
		if resolved[i].Module != resolved[j].Module {
			return resolved[i].Module < resolved[j].Module
		}
		return constraintKey(resolved[i]) < constraintKey(resolved[j])
	})
	out := resolved[:0]
	for _, predicate := range resolved {
		duplicate := false
		for _, previous := range out {
			if predicateEqual(unifier, previous, predicate) {
				duplicate = true
				break
			}
		}
		if !duplicate {
			out = append(out, predicate)
		}
	}
	return out
}
