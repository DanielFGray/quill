package checker

import (
	"fmt"
	"sort"

	"quill/internal/syntax"
	"quill/internal/types"
)

type protocolInfo struct {
	declaration *syntax.ProtocolDecl
	owner       string
	paramKinds  []string
}

type implementationInfo struct {
	declaration *syntax.ImplementDecl
	protocol    string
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
		case *syntax.ForeignDecl:
			c.validateProtocolConstraints(declaration.Constraints)
		}
	}
	for _, declaration := range declarations {
		protocol, ok := declaration.(*syntax.ProtocolDecl)
		if !ok {
			continue
		}
		methodNames := map[string]bool{}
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
		info := c.protocols[protocol.Name]
		info.paramKinds = make([]string, len(protocol.Params))
		for i, parameter := range protocol.Params {
			info.paramKinds[i] = c.u.KindOfVariable(parameter)
		}
		c.protocols[protocol.Name] = info
	}
	c.validateRequirementCycles(declarations)
	for _, declaration := range declarations {
		implementation, ok := declaration.(*syntax.ImplementDecl)
		if !ok {
			continue
		}
		protocol, exists := c.protocols[implementation.Protocol]
		if !exists {
			c.report(implementation.Span, implementation.Protocol, "protocol: unknown protocol", nil, nil)
			continue
		}
		head, constructor, valid := implementationHead(implementation.Args)
		if !valid {
			if len(implementation.Args) == 1 && types.IsRow(implementation.Args[0]) {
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
		validHead := true
		for i, argument := range implementation.Args {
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
		key := implementation.Protocol + "/" + constructor
		if prior, duplicate := c.implementations[key]; duplicate {
			c.report(implementation.Span, implementation.Protocol, "protocol: duplicate implementation for "+prior.head, nil, nil)
			continue
		}
		c.implementations[key] = implementationInfo{declaration: implementation, protocol: implementation.Protocol, head: head, owner: c.file}
		if !c.implementationIsLocal(protocol, constructor) {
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
			if !provided[method.Name] {
				c.report(implementation.Span, method.Name, "protocol: missing implementation method", nil, nil)
			}
		}
	}
	c.validateSuperclassImplementations(declarations)
}

func (c *Checker) completeTypeConstructors(t types.Type) types.Type {
	switch t := t.(type) {
	case types.Apply:
		if params, ok := c.typeParams[t.Con.Name]; ok {
			t.Con = types.NewCon(t.Con.Name, params...)
		} else if t.Con.Name == "Effect" {
			t.Con = types.NewCon("Effect", types.Effect.Params...)
		}
		args := make([]types.Type, len(t.Args))
		for i, arg := range t.Args {
			args[i] = c.completeTypeConstructors(arg)
		}
		t.Args = args
		return t
	case types.ApplyVar:
		for i, arg := range t.Args {
			t.Args[i] = c.completeTypeConstructors(arg)
		}
		return t
	case types.Func:
		return types.Arrow(c.completeTypeConstructors(t.Domain()), c.completeTypeConstructors(t.Codomain()))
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
		protocol, ok := c.protocols[constraint.Protocol]
		if !ok {
			c.report(constraint.Span, constraint.Protocol, "protocol: unknown protocol", nil, nil)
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
			protocol, ok := c.protocols[constraint.Protocol]
			if !ok || len(constraint.Args) != len(protocol.declaration.Params) {
				continue
			}
			for i, argument := range constraint.Args {
				if err := c.u.DefaultKinds(argument); err != nil {
					c.report(constraint.Span, constraint.Protocol, "protocol: constraint kind mismatch: "+err.Error(), argument, nil)
					continue
				}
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
		case *syntax.ForeignDecl:
			validate(declaration.Constraints)
		case *syntax.ProtocolDecl:
			validate(declaration.Requires)
			for _, method := range declaration.Methods {
				validate(method.Constraints)
			}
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
	state := map[string]uint8{}
	var visit func(string)
	visit = func(name string) {
		if state[name] == 2 {
			return
		}
		if state[name] == 1 {
			p := c.protocols[name]
			c.report(p.declaration.Span, name, "protocol: cyclic requires", nil, nil)
			return
		}
		state[name] = 1
		p := c.protocols[name]
		for _, required := range p.declaration.Requires {
			if _, ok := c.protocols[required.Protocol]; ok {
				visit(required.Protocol)
			}
		}
		state[name] = 2
	}
	visited := map[string]bool{}
	for _, declaration := range declarations {
		if protocol, ok := declaration.(*syntax.ProtocolDecl); ok {
			visit(protocol.Name)
			visited[protocol.Name] = true
		}
	}
	var imported []string
	for name := range c.protocols {
		if !visited[name] {
			imported = append(imported, name)
		}
	}
	sort.Strings(imported)
	for _, name := range imported {
		visit(name)
	}
}

func (c *Checker) validateSuperclassImplementations(declarations []syntax.Decl) {
	for _, declaration := range declarations {
		decl, ok := declaration.(*syntax.ImplementDecl)
		if !ok || len(decl.Args) == 0 {
			continue
		}
		_, head, valid := implementationHead(decl.Args)
		if !valid {
			continue
		}
		implementation, exists := c.implementations[decl.Protocol+"/"+head]
		if !exists {
			continue
		}
		protocol := c.protocols[implementation.protocol].declaration
		replacements := map[string]types.Type{}
		for i, parameter := range protocol.Params {
			if i < len(implementation.declaration.Args) {
				replacements[parameter.Name] = implementation.declaration.Args[i]
			}
		}
		for _, required := range protocol.Requires {
			args := make([]types.Type, len(required.Args))
			for i, argument := range required.Args {
				args[i] = types.Substitute(argument, replacements)
			}
			if len(args) == 0 {
				continue
			}
			head, ok := typeConstructorName(args[0])
			if !ok || !c.hasImplementation(required.Protocol, head) {
				c.report(implementation.declaration.Span, implementation.protocol, "protocol: missing superclass implementation "+required.Protocol, nil, nil)
			}
		}
	}
}

func (c *Checker) resolvePredicates(predicates []types.Predicate, span syntax.Span) []types.Predicate {
	var unresolved []types.Predicate
	for _, predicate := range normalizePredicates(c.u, predicates) {
		if len(predicate.Args) == 0 {
			c.report(span, predicate.Protocol, "protocol: predicate has no arguments", nil, nil)
			continue
		}
		head, concrete := typeConstructorName(c.u.Resolve(predicate.Args[0]))
		if !concrete {
			unresolved = append(unresolved, predicate)
			continue
		}
		if !c.hasImplementation(predicate.Protocol, head) {
			c.report(span, predicate.Protocol, "protocol: no implementation for "+constraintKey(predicate), nil, nil)
		}
	}
	return unresolved
}

func (c *Checker) hasImplementation(protocol, head string) bool {
	key := protocol + "/" + head
	if _, ok := c.implementations[key]; ok {
		return true
	}
	_, ok := c.externalImplementations[key]
	return ok
}

func (c *Checker) dictionaryFor(assumptions []types.Predicate, wanted types.Predicate) DictionaryArgument {
	wanted = resolvePredicate(c.u, wanted)
	for index, assumption := range assumptions {
		assumption = resolvePredicate(c.u, assumption)
		if predicateEqual(c.u, assumption, wanted) {
			return ParameterDictionary{Index: index}
		}
		if path, ok := c.superclassPath(assumption, wanted, map[string]bool{}); ok {
			return ProjectionDictionary{Index: index, Path: path}
		}
	}
	if len(wanted.Args) > 0 {
		if head, concrete := typeConstructorName(wanted.Args[0]); concrete && c.hasImplementation(wanted.Protocol, head) {
			return ImplementationDictionary{Key: wanted.Protocol + "/" + head}
		}
	}
	return nil
}

func (c *Checker) superclassPath(source, wanted types.Predicate, seen map[string]bool) ([]string, bool) {
	key := constraintKey(source) + " => " + constraintKey(wanted)
	if seen[key] || len(source.Args) == 0 {
		return nil, false
	}
	seen[key] = true
	protocol, ok := c.protocols[source.Protocol]
	if !ok || len(source.Args) != len(protocol.declaration.Params) {
		return nil, false
	}
	replacements := map[string]types.Type{}
	for i, parameter := range protocol.declaration.Params {
		replacements[parameter.Name] = source.Args[i]
	}
	for _, required := range protocol.declaration.Requires {
		args := make([]types.Type, len(required.Args))
		for i, argument := range required.Args {
			args[i] = c.u.Resolve(types.Substitute(argument, replacements))
		}
		parent := types.Predicate{Protocol: required.Protocol, Args: args}
		if predicateEqual(c.u, parent, wanted) {
			return []string{required.Protocol}, true
		}
		if tail, ok := c.superclassPath(parent, wanted, seen); ok {
			return append([]string{required.Protocol}, tail...), true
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
			argument := c.dictionaryFor(assumptions, predicate)
			if argument == nil {
				resolved := resolvePredicate(c.u, predicate)
				missingImplementation := false
				if len(resolved.Args) > 0 {
					if head, concrete := typeConstructorName(resolved.Args[0]); concrete {
						missingImplementation = !c.hasImplementation(resolved.Protocol, head)
					}
				}
				if !missingImplementation {
					c.report(info.Span, "dictionary", "protocol: no dictionary source for "+constraintKey(resolved), nil, nil)
				}
			}
			info.Dictionaries[i] = argument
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
			c.elaborateDictionaries(field, assumptions)
		}
	case *Select:
		c.elaborateDictionaries(expression.Value, assumptions)
	case *Unary:
		c.elaborateDictionaries(expression.Operand, assumptions)
	case *Binary:
		c.elaborateDictionaries(expression.Left, assumptions)
		c.elaborateDictionaries(expression.Right, assumptions)
	case *Match:
		c.elaborateDictionaries(expression.Value, assumptions)
		for _, arm := range expression.Arms {
			c.elaborateDictionaries(arm.Body, assumptions)
		}
	case *Do:
		for _, step := range expression.Steps {
			c.elaborateDictionaries(step.Value, assumptions)
		}
	}
}

func typeConstructorName(t types.Type) (string, bool) {
	switch t := t.(type) {
	case types.Primitive:
		return types.Print(t), true
	case types.Apply:
		return t.Con.Name, true
	case types.ApplyVar:
		return t.Head.Name, false
	case types.Var:
		return t.Name, false
	}
	return "", false
}

func predicateEqual(unifier *types.Unifier, a, b types.Predicate) bool {
	if a.Protocol != b.Protocol || len(a.Args) != len(b.Args) {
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
	seen := map[string]bool{}
	var entails func(types.Predicate) bool
	entails = func(candidate types.Predicate) bool {
		candidate = resolvePredicate(c.u, candidate)
		key := constraintKey(candidate)
		if seen[key] {
			return false
		}
		seen[key] = true
		if predicateEqual(c.u, candidate, wanted) {
			return true
		}
		protocol, ok := c.protocols[candidate.Protocol]
		if !ok || len(candidate.Args) != len(protocol.declaration.Params) {
			return false
		}
		replacements := map[string]types.Type{}
		for i, parameter := range protocol.declaration.Params {
			replacements[parameter.Name] = candidate.Args[i]
		}
		for _, required := range protocol.declaration.Requires {
			args := make([]types.Type, len(required.Args))
			for i, argument := range required.Args {
				args[i] = types.Substitute(argument, replacements)
			}
			if entails(types.Predicate{Protocol: required.Protocol, Args: args}) {
				return true
			}
		}
		return false
	}
	for _, assumption := range assumptions {
		if entails(assumption) {
			return true
		}
	}
	return false
}

func resolvePredicate(unifier *types.Unifier, predicate types.Predicate) types.Predicate {
	args := make([]types.Type, len(predicate.Args))
	for i, argument := range predicate.Args {
		args[i] = unifier.Resolve(argument)
	}
	return types.Predicate{Protocol: predicate.Protocol, Args: args}
}

func (c *Checker) predicateHasAmbiguousVariable(predicate types.Predicate, typ types.Type) bool {
	for _, argument := range predicate.Args {
		for _, name := range typeVariableNames(c.u.Resolve(argument)) {
			if !typeMentionsVar(c.u.Resolve(typ), name) {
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
			walk(t.Domain())
			walk(t.Codomain())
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

func (c *Checker) implementationIsLocal(protocol protocolInfo, constructor string) bool {
	if protocol.owner == c.file {
		return true
	}
	return c.typeOwners[constructor] == c.file
}

func (c *Checker) checkImplementationMethods(declarations []syntax.Decl) []CheckedImplementation {
	var checked []CheckedImplementation
	for _, declaration := range declarations {
		implementation, ok := declaration.(*syntax.ImplementDecl)
		if !ok {
			continue
		}
		protocol, exists := c.protocols[implementation.Protocol]
		if !exists || len(implementation.Args) != len(protocol.declaration.Params) {
			continue
		}
		_, head, valid := implementationHead(implementation.Args)
		registered, registeredHere := c.implementations[implementation.Protocol+"/"+head]
		if !valid || !registeredHere || registered.declaration != implementation {
			continue
		}
		checkedImplementation := CheckedImplementation{Protocol: implementation.Protocol, Head: implementation.Args[0]}
		replacements := make(map[string]types.Type, len(protocol.declaration.Params))
		for i, parameter := range protocol.declaration.Params {
			replacements[parameter.Name] = implementation.Args[i]
		}
		methodTypes := map[string]types.Type{}
		for _, method := range protocol.declaration.Methods {
			methodTypes[method.Name] = c.u.Instantiate(types.Substitute(method.Type, replacements))
		}
		for _, method := range implementation.Methods {
			expected, found := methodTypes[method.Name]
			if !found {
				continue
			}
			c.activePredicates = nil
			body := c.inferExpected(method.Body, nil, expected)
			c.unify(method.Span, method.Name, expected, body.Info().Type)
			self := types.Predicate{Protocol: implementation.Protocol, Args: implementation.Args}
			unresolved := c.resolvePredicates(c.activePredicates, method.Span)
			var needsContext []types.Predicate
			for _, predicate := range unresolved {
				if !predicateEqual(c.u, predicate, self) {
					needsContext = append(needsContext, predicate)
				}
			}
			if len(needsContext) != 0 {
				c.report(method.Span, method.Name, "protocol: implementation method requires an instance context", nil, nil)
			}
			checkedImplementation.Methods = append(checkedImplementation.Methods, CheckedMethod{Name: method.Name, Type: expected, Value: body})
		}
		checked = append(checked, checkedImplementation)
	}
	return checked
}

func protocolHasMethod(protocol *syntax.ProtocolDecl, name string) bool {
	for _, method := range protocol.Methods {
		if method.Name == name {
			return true
		}
	}
	return false
}

func implementationHead(args []types.Type) (string, string, bool) {
	if len(args) != 1 {
		return "", "", false
	}
	var constructor string
	var variables []types.Type
	switch head := args[0].(type) {
	case types.Apply:
		constructor = head.Con.Name
		variables = head.Args
	case types.Primitive:
		constructor = types.Print(head)
	case types.ApplyVar:
		return "", "", false
	default:
		return "", "", false
	}
	seen := map[string]bool{}
	for _, argument := range variables {
		var name string
		switch variable := argument.(type) {
		case types.Var:
			name = variable.Name
		case types.RowVar:
			name = variable.Name
		default:
			return "", "", false
		}
		if seen[name] {
			return "", "", false
		}
		seen[name] = true
	}
	return types.Print(args[0]), constructor, constructor != ""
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
		return typeMentionsVar(t.Domain(), name) || typeMentionsVar(t.Codomain(), name)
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
		resolved[i] = types.Predicate{Protocol: predicate.Protocol, Args: args}
	}
	sort.SliceStable(resolved, func(i, j int) bool { return constraintKey(resolved[i]) < constraintKey(resolved[j]) })
	out := resolved[:0]
	previous := ""
	for _, predicate := range resolved {
		key := constraintKey(predicate)
		if len(out) == 0 || key != previous {
			out = append(out, predicate)
		}
		previous = key
	}
	return out
}
