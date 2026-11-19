package checker

import (
	"fmt"
	"slices"
	"strings"

	"quill/internal/syntax"
	"quill/internal/types"
)

// Protocol facts (design.md#protocol-declarations): a protocol declares a fact, each
// implementation defines it as a predicate, and a method's `requires` names it. A use
// is the canonical call `Proto.fact(x, y)` (a PredCall whose head is a PredSelect on the
// protocol's name, tagged with the protocol's module). Where the implementation is
// known, the use expands to that implementation's body. Where it is not, the use stays
// an atom that only an equal atom entails.

// factUse is a call of a protocol fact inside a predicate.
type factUse struct {
	protocol DeclarationID
	declared *syntax.ProtocolDecl
	fact     syntax.ProtocolFact
	call     types.PredCall
}

// factScope is what a use is resolved against. types gives the type of each name the
// use's arguments mention. candidates are the constraints a use may select; with none,
// the argument types alone select.
type factScope struct {
	types      map[string]types.Type
	candidates []types.Predicate
}

// factExpander replaces protocol-fact uses by the bodies of the implementations they
// select. It records the uses that cannot be expanded in an unresolved atom, and a
// cycle or an ambiguity in problems.
type factExpander struct {
	c        *Checker
	scope    factScope
	seen     map[string]bool
	problems []string
}

func (c *Checker) hasProtocolFacts() bool {
	for _, info := range c.protocols {
		if info.declaration != nil && len(info.declaration.Facts) > 0 {
			return true
		}
	}
	return false
}

// qualifierProtocol finds the protocol a name qualifies. A name tagged with a module
// (a protocol-fact use that travelled through a type) selects by identity, and any
// other by the name in scope.
func (c *Checker) qualifierProtocol(qualifier *syntax.Name) (protocolInfo, DeclarationID, bool) {
	id := c.scope.id(qualifier.Text)
	if qualifier.Module != "" {
		id = DeclarationID{Module: qualifier.Module, Name: qualifier.Text}
	}
	info, found := c.protocols[id]
	return info, id, found
}

// protocolFactUse recognises the canonical use of a protocol fact.
func (c *Checker) protocolFactUse(call types.PredCall) (factUse, bool) {
	selected, ok := call.Function.(types.PredSelect)
	if !ok {
		return factUse{}, false
	}
	qualifier, ok := selected.Value.(types.PredName)
	if !ok {
		return factUse{}, false
	}
	id := c.scope.id(qualifier.Name)
	if qualifier.Module != "" {
		id = DeclarationID{Module: qualifier.Module, Name: qualifier.Name}
	}
	info, found := c.protocols[id]
	if !found || info.declaration == nil {
		return factUse{}, false
	}
	for _, fact := range info.declaration.Facts {
		if fact.Name == selected.Field {
			return factUse{protocol: id, declared: info.declaration, fact: fact, call: call}, true
		}
	}
	return factUse{}, false
}

// mentionsProtocolFact reports whether a predicate calls a protocol fact.
func (c *Checker) mentionsProtocolFact(pred types.PredicateExpr) bool {
	found := false
	mapPredCalls(pred, func(call types.PredCall) (types.PredicateExpr, bool) {
		if _, ok := c.protocolFactUse(call); ok {
			found = true
		}
		return call, false
	})
	return found
}

// expandProtocolFacts replaces each protocol fact the predicate calls by the body of the
// implementation it selects. A use that selects none stays as it is.
func (c *Checker) expandProtocolFacts(pred types.PredicateExpr, scope factScope) (types.PredicateExpr, []string) {
	if !c.mentionsProtocolFact(pred) {
		return pred, nil
	}
	expander := &factExpander{c: c, scope: scope, seen: map[string]bool{}}
	expanded := expander.expand(pred)
	return expanded, expander.problems
}

func (e *factExpander) expand(pred types.PredicateExpr) types.PredicateExpr {
	return mapPredCalls(pred, func(call types.PredCall) (types.PredicateExpr, bool) {
		use, ok := e.c.protocolFactUse(call)
		if !ok {
			return call, false
		}
		return e.expandUse(use)
	})
}

// expandUse expands one use, or reports that it stays opaque.
func (e *factExpander) expandUse(use factUse) (types.PredicateExpr, bool) {
	implementation, selected := e.selectImplementation(use)
	if !selected {
		if use.call.Constraint == nil {
			use.call.Constraint = e.constraintOf(use)
		}
		return use.call, true
	}
	var defined *syntax.ImplementationFact
	for i := range implementation.declaration.Facts {
		if implementation.declaration.Facts[i].Name == use.fact.Name {
			defined = &implementation.declaration.Facts[i]
		}
	}
	if defined == nil || len(defined.Params) != len(use.call.Arguments) {
		return use.call, true
	}
	key := implementation.key.Tuple + "/" + use.protocol.Name + "." + use.fact.Name
	if e.seen[key] {
		e.problems = append(e.problems, "the fact "+use.protocol.Name+"."+use.fact.Name+" expands through itself")
		return types.PredBool{Value: false, At: use.call.At}, true
	}
	e.seen[key] = true
	replacements := make(map[string]types.PredicateExpr, len(defined.Params))
	argumentTypes := make(map[string]types.Type, len(defined.Params))
	for i, parameter := range defined.Params {
		replacements[parameter] = use.call.Arguments[i]
		if name, isName := use.call.Arguments[i].(types.PredName); isName {
			argumentTypes[parameter] = e.scope.types[name.Name]
		} else if i < len(use.call.ArgTypes) {
			argumentTypes[parameter] = use.call.ArgTypes[i]
		}
	}
	body := e.c.expandPredicateAliasExpr(substitutePredicate(withArgumentTypes(defined.Body, argumentTypes), replacements))
	// A use inside the body selects by its arguments' types alone: the constraints that
	// chose this implementation say nothing of another protocol's.
	saved := e.scope.candidates
	e.scope.candidates = nil
	expanded := e.expand(body)
	e.scope.candidates = saved
	delete(e.seen, key)
	return expanded, true
}

// selectImplementation finds the implementation a use selects: the arguments' types
// bind the protocol's parameters the fact mentions, a constraint in scope that agrees
// with them supplies the rest, and the determining parameters pick the implementation.
func (e *factExpander) selectImplementation(use factUse) (implementationInfo, bool) {
	bound, termArgument, ok := e.bindFactArguments(use)
	if !ok {
		return implementationInfo{}, false
	}
	parameters := use.declared.Params
	arguments := make([]types.Type, len(parameters))
	for i, parameter := range parameters {
		arguments[i] = bound[parameter.Name]
	}
	// A constraint of this protocol in scope supplies the parameters the fact does not
	// mention. With none in scope, the argument types alone select.
	inScope, matches := e.matchingConstraints(use, bound)
	if inScope > 0 {
		switch len(matches) {
		case 0:
			return implementationInfo{}, false
		case 1:
			arguments = e.resolvedCandidate(matches[0]).Args
		default:
			if termArgument {
				// The term's type could tell the matches apart, and the use does not carry it.
				return implementationInfo{}, false
			}
			e.problems = append(e.problems, use.protocol.Name+"."+use.fact.Name+" is ambiguous: both "+
				constraintKey(e.resolvedCandidate(matches[0]))+" and "+constraintKey(e.resolvedCandidate(matches[1]))+" match, and the fact names neither apart")
			return implementationInfo{}, false
		}
	}
	return e.c.implementationByHead(use.protocol, use.declared, arguments)
}

// bindFactArguments reads the types of a use's arguments against the fact's declared
// parameter types and returns the protocol parameters they bind. An argument that is a
// term, not a parameter name, has the type the checker recorded on the use
// (types.PredCall.ArgTypes), and that type binds the protocol parameters as a name's does.
// A term with no recorded type binds none, and termArgument reports it: the constraints in
// scope supply what it would have bound. ok is false when the use cannot bind at all.
func (e *factExpander) bindFactArguments(use factUse) (bound map[string]types.Type, termArgument, ok bool) {
	if len(use.call.Arguments) != len(use.fact.Params) {
		return nil, false, false
	}
	bound = map[string]types.Type{}
	for i, argument := range use.call.Arguments {
		var actual types.Type
		if name, isName := argument.(types.PredName); isName {
			actual = e.scope.types[name.Name]
		} else if i < len(use.call.ArgTypes) {
			actual = use.call.ArgTypes[i]
		}
		if actual == nil {
			if _, isName := argument.(types.PredName); isName {
				return nil, false, false
			}
			termArgument = true
			continue
		}
		if !matchFactType(use.fact.Types[i], e.c.u.Resolve(actual), bound) {
			return nil, false, false
		}
	}
	return bound, termArgument, true
}

// matchingConstraints counts the constraints of the use's protocol in scope, and lists the
// positions in scope.candidates of those that agree with the parameters the arguments
// bound, each distinct constraint once.
func (e *factExpander) matchingConstraints(use factUse, bound map[string]types.Type) (inScope int, matches []int) {
	parameters := use.declared.Params
	var found []types.Predicate
	for index := range e.scope.candidates {
		candidate := e.resolvedCandidate(index)
		if predicateID(candidate) != use.protocol || len(candidate.Args) != len(parameters) {
			continue
		}
		inScope++
		agrees := true
		for i, parameter := range parameters {
			if actual, mentioned := bound[parameter.Name]; mentioned && !types.Equal(candidate.Args[i], actual) {
				agrees = false
			}
		}
		if agrees && !containsConstraint(found, candidate) {
			found = append(found, candidate)
			matches = append(matches, index)
		}
	}
	return inScope, matches
}

func (e *factExpander) resolvedCandidate(index int) types.Predicate {
	return resolvePredicate(e.c.u.Resolve, e.scope.candidates[index])
}

// constraintOf is the one constraint in scope an opaque use names, or nil when no
// constraint or several match. A checked build reads the implementation's fact from the
// dictionary that constraint passes (types.PredCall.Constraint).
func (e *factExpander) constraintOf(use factUse) *types.Predicate {
	bound, _, ok := e.bindFactArguments(use)
	if !ok {
		return nil
	}
	_, matches := e.matchingConstraints(use, bound)
	if len(matches) != 1 {
		return nil
	}
	constraint := e.resolvedCandidate(matches[0])
	return &constraint
}

func containsConstraint(constraints []types.Predicate, constraint types.Predicate) bool {
	for _, other := range constraints {
		if constraintKey(other) == constraintKey(constraint) {
			return true
		}
	}
	return false
}

// implementationByHead finds the implementation whose determining parameters have the
// constructors of arguments. It reads only the registry, so it is safe inside a
// unification.
func (c *Checker) implementationByHead(protocol DeclarationID, declared *syntax.ProtocolDecl, arguments []types.Type) (implementationInfo, bool) {
	var constructors []DeclarationID
	for _, index := range determiningParameters(declared) {
		if index >= len(arguments) || arguments[index] == nil {
			return implementationInfo{}, false
		}
		constructor, concrete := typeConstructorID(c.u.Resolve(arguments[index]))
		if !concrete {
			return implementationInfo{}, false
		}
		constructors = append(constructors, constructor)
	}
	key := NewImplementationKey(protocol, constructors...)
	if implementation, found := c.implementations[key]; found {
		return implementation, true
	}
	implementation, found := c.externalImplementations[key]
	return implementation, found
}

// matchFactType reads a fact parameter's declared type against an argument's type and
// binds the protocol parameters the declared type names. It binds a variable once; a
// second binding must agree. The shapes it enters are the ones a parameter type takes:
// a bare parameter, an application, a function. Any other shape matches only itself.
func matchFactType(pattern, actual types.Type, bound map[string]types.Type) bool {
	switch pattern := pattern.(type) {
	case types.Var:
		if prior, seen := bound[pattern.Name]; seen {
			return types.Equal(prior, actual)
		}
		bound[pattern.Name] = actual
		return true
	case types.Apply:
		other, ok := actual.(types.Apply)
		if !ok || constructorID(other.Con) != constructorID(pattern.Con) || len(other.Args) != len(pattern.Args) {
			return false
		}
		for i := range pattern.Args {
			if !matchFactType(pattern.Args[i], other.Args[i], bound) {
				return false
			}
		}
		return true
	case types.Func:
		other, ok := actual.(types.Func)
		if !ok || len(other.Parameters()) != len(pattern.Parameters()) {
			return false
		}
		for i, parameter := range pattern.Parameters() {
			if !matchFactType(parameter, other.Parameters()[i], bound) {
				return false
			}
		}
		return matchFactType(pattern.Result(), other.Result(), bound)
	}
	return types.Equal(pattern, actual)
}

// factScopeOf is the scope of a function's parameters: each name in the precondition
// has the type of the parameter at its position.
func factScopeOf(params []string, parameterTypes []types.Type, candidates []types.Predicate) factScope {
	scope := factScope{types: make(map[string]types.Type, len(params)), candidates: candidates}
	for i, name := range params {
		if i < len(parameterTypes) {
			scope.types[name] = parameterTypes[i]
		}
	}
	return scope
}

// simplifyTrue drops the conjuncts that are literally true. It returns nil when nothing
// is left: a precondition that expands to `true` makes no demand.
func simplifyTrue(pred types.PredicateExpr) types.PredicateExpr {
	var kept []types.PredicateExpr
	for _, conjunct := range predicateConjuncts(pred) {
		if literal, ok := conjunct.(types.PredBool); ok && literal.Value {
			continue
		}
		kept = append(kept, conjunct)
	}
	if len(kept) == 0 {
		return nil
	}
	return conjoinPredicates(kept)
}

// expandedPrecondition is the precondition of a function type with every protocol fact
// the selected implementations define expanded, and nil when nothing is left to demand.
// open reports that a fact is left whose implementation the types do not select yet.
// The unifier calls it to compare two function types, so it must not unify.
func (c *Checker) expandedPrecondition(precondition *types.Precondition, parameterTypes []types.Type) (expanded *types.Precondition, open bool) {
	if precondition == nil || !c.mentionsProtocolFact(precondition.Predicate) {
		return precondition, false
	}
	predicate, _ := c.expandProtocolFacts(precondition.Predicate, factScopeOf(precondition.Params, parameterTypes, nil))
	predicate = simplifyTrue(predicate)
	if predicate == nil {
		return nil, false
	}
	return &types.Precondition{Params: precondition.Params, Predicate: predicate}, c.mentionsProtocolFact(predicate)
}

// mapPredCalls rewrites the calls in a predicate from the outside in. rewrite returns the
// replacement and true when it handled the call; the replacement is not entered again.
// A call it does not handle keeps its shape and its arguments are rewritten.
func mapPredCalls(pred types.PredicateExpr, rewrite func(types.PredCall) (types.PredicateExpr, bool)) types.PredicateExpr {
	walk := func(p types.PredicateExpr) types.PredicateExpr { return mapPredCalls(p, rewrite) }
	switch p := pred.(type) {
	case types.PredCall:
		if replaced, handled := rewrite(p); handled {
			return replaced
		}
		arguments := make([]types.PredicateExpr, len(p.Arguments))
		for i, argument := range p.Arguments {
			arguments[i] = walk(argument)
		}
		return types.PredCall{Function: p.Function, Arguments: arguments, ArgTypes: p.ArgTypes, Constraint: p.Constraint, At: p.At}
	case types.PredBinary:
		return types.PredBinary{Op: p.Op, Left: walk(p.Left), Right: walk(p.Right), At: p.At}
	case types.PredUnary:
		return types.PredUnary{Op: p.Op, Operand: walk(p.Operand), At: p.At}
	case types.PredSelect:
		return types.PredSelect{Value: walk(p.Value), Field: p.Field, At: p.At}
	case types.PredImplies:
		return types.PredImplies{Left: walk(p.Left), Right: walk(p.Right), At: p.At}
	case types.PredRecord:
		fields := make([]types.PredField, len(p.Fields))
		for i, field := range p.Fields {
			fields[i] = types.PredField{Name: field.Name, Value: walk(field.Value)}
		}
		p.Fields = fields
		return p
	case types.PredArray:
		elements := make([]types.PredicateExpr, len(p.Elements))
		for i, element := range p.Elements {
			elements[i] = walk(element)
		}
		p.Elements = elements
		return p
	}
	return pred
}

// qualifyProtocolFactHeads names the protocol of each bare fact use inside the protocol
// that declares the fact: `divisible(x, y)` becomes `Div.divisible(x, y)`, tagged with
// the protocol's module as a fact of a module is (qualifyFacts). A name a function
// parameter shadows is not a fact.
func qualifyProtocolFactHeads(t types.Type, protocol string, id DeclarationID, facts []syntax.ProtocolFact) types.Type {
	if len(facts) == 0 {
		return t
	}
	declared := map[string]bool{}
	for _, fact := range facts {
		declared[fact.Name] = true
	}
	return types.MapPredicates(t, func(pred types.PredicateExpr, bound []string) types.PredicateExpr {
		return mapPredCalls(pred, func(call types.PredCall) (types.PredicateExpr, bool) {
			name, ok := call.Function.(types.PredName)
			if !ok || !declared[name.Name] || name.Module != "" || name.ID != 0 || containsString(bound, name.Name) {
				return call, false
			}
			head := types.PredSelect{Value: types.PredName{Name: protocol, Module: id.Module, At: name.At}, Field: name.Name, At: name.At}
			call.Function = head
			return call, true
		})
	})
}

func containsString(values []string, value string) bool {
	for _, other := range values {
		if other == value {
			return true
		}
	}
	return false
}

// validateProtocolFacts checks the facts a protocol declares and the method preconditions
// that name them.
func (c *Checker) validateProtocolFacts(declaration *syntax.ProtocolDecl, elaborated *syntax.ProtocolDecl) {
	seen := map[string]bool{}
	methods := map[string]bool{}
	for _, method := range declaration.Methods {
		methods[method.Name] = true
	}
	parameters := map[string]bool{}
	for _, parameter := range declaration.Params {
		parameters[parameter.Name] = true
	}
	for _, fact := range declaration.Facts {
		switch {
		case seen[fact.Name]:
			c.report(fact.Span, fact.Name, "protocol: duplicate fact "+fact.Name, nil, nil)
		case methods[fact.Name]:
			c.report(fact.Span, fact.Name, "protocol: "+fact.Name+" is both a fact and a method", nil, nil)
		}
		seen[fact.Name] = true
		if len(fact.Params) == 0 {
			c.report(fact.Span, fact.Name, "protocol: a fact takes at least one parameter", nil, nil)
		}
		for _, typ := range fact.Types {
			if free := freeVariableOutside(typ, parameters); free != "" {
				c.report(fact.Span, fact.Name, "protocol: a fact parameter is typed by the protocol's parameters, and "+free+" is not one", nil, nil)
			}
		}
	}
	for _, method := range elaborated.Methods {
		function, ok := method.Type.(types.Func)
		if !ok || function.Precondition() == nil {
			continue
		}
		c.validateFactUses(method.Span, function.Precondition().Predicate)
	}
}

// freeVariableOutside names a type variable of t that is not among allowed.
func freeVariableOutside(t types.Type, allowed map[string]bool) string {
	if v, ok := t.(types.Var); ok && !allowed[v.Name] {
		return v.Name[strings.LastIndexByte(v.Name, '/')+1:]
	}
	for _, child := range typeChildren(t) {
		if name := freeVariableOutside(child, allowed); name != "" {
			return name
		}
	}
	return ""
}

// validateFactUses checks that each protocol-fact use in a predicate names its fact's
// parameters: as many arguments as the fact declares. An argument may be any predicate
// term; selection (design.md#protocol-facts item 2) copes with terms that carry no type.
func (c *Checker) validateFactUses(span syntax.Span, pred types.PredicateExpr) {
	mapPredCalls(pred, func(call types.PredCall) (types.PredicateExpr, bool) {
		use, ok := c.protocolFactUse(call)
		if !ok {
			return call, false
		}
		name := use.protocol.Name + "." + use.fact.Name
		if len(call.Arguments) != len(use.fact.Params) {
			c.report(span, name, name+" takes "+plural(len(use.fact.Params), "argument"), nil, nil)
			return call, true
		}
		return call, true
	})
}

func plural(count int, noun string) string {
	if count == 1 {
		return "1 " + noun
	}
	return fmt.Sprintf("%d %ss", count, noun)
}

// validateImplementationFacts checks that an implementation defines each fact of its
// protocol once, over as many parameters as the protocol declares, with a body that is
// a predicate and does not expand through itself.
func (c *Checker) validateImplementationFacts(implementation *syntax.ImplementDecl, protocol protocolInfo, id DeclarationID) {
	declared := protocol.declaration
	defined := map[string]bool{}
	head := implementation.Protocol + "<" + c.implementationHead(implementation) + ">"
	for _, fact := range implementation.Facts {
		var want *syntax.ProtocolFact
		for i := range declared.Facts {
			if declared.Facts[i].Name == fact.Name {
				want = &declared.Facts[i]
			}
		}
		switch {
		case want == nil:
			c.report(fact.Span, fact.Name, "protocol: "+implementation.Protocol+" declares no fact "+fact.Name+", so "+head+" cannot define it", nil, nil)
			continue
		case defined[fact.Name]:
			c.report(fact.Span, fact.Name, "protocol: duplicate implementation fact "+fact.Name, nil, nil)
			continue
		case len(fact.Params) != len(want.Params):
			c.report(fact.Span, fact.Name, "protocol: fact "+fact.Name+" takes "+plural(len(want.Params), "parameter")+" in "+implementation.Protocol, nil, nil)
			continue
		}
		defined[fact.Name] = true
		c.validateIntPredicate(fact.Body, fact.Span)
		c.validateFactUses(fact.Span, fact.Body)
	}
	for _, fact := range declared.Facts {
		if !defined[fact.Name] {
			c.report(implementation.Span, implementation.Protocol, "protocol: missing implementation fact "+fact.Name+" in "+head, nil, nil)
		}
	}
	c.validateFactCycles(implementation, protocol, id)
}

// validateFactCycles expands each fact the implementation defines with the parameters
// typed as the implementation types them. A fact that expands through itself is an error.
func (c *Checker) validateFactCycles(implementation *syntax.ImplementDecl, protocol protocolInfo, id DeclarationID) {
	info, valid := c.implementationInfo(implementation)
	if !valid {
		return
	}
	replacements := map[string]types.Type{}
	for i, parameter := range protocol.declaration.Params {
		if i < len(info.args) {
			replacements[parameter.Name] = info.args[i]
		}
	}
	substitute := c.u.Substituter(replacements)
	for _, fact := range implementation.Facts {
		var want *syntax.ProtocolFact
		for i := range protocol.declaration.Facts {
			if protocol.declaration.Facts[i].Name == fact.Name {
				want = &protocol.declaration.Facts[i]
			}
		}
		if want == nil || len(want.Types) != len(fact.Params) {
			continue
		}
		scope := factScope{types: map[string]types.Type{}}
		for i, parameter := range fact.Params {
			scope.types[parameter] = substitute(want.Types[i])
		}
		expander := &factExpander{c: c, scope: scope, seen: map[string]bool{info.key.Tuple + "/" + id.Name + "." + fact.Name: true}}
		expander.expand(c.expandPredicateAliasExpr(fact.Body))
		for _, problem := range expander.problems {
			c.report(fact.Span, fact.Name, "protocol: "+problem, nil, nil)
		}
	}
}

func (c *Checker) implementationHead(implementation *syntax.ImplementDecl) string {
	parts := make([]string, len(implementation.Args))
	for i, argument := range implementation.Args {
		parts[i] = types.Print(argument)
	}
	return strings.Join(parts, ", ")
}

func protocolFactNamed(protocol protocolInfo, name string) (syntax.ProtocolFact, bool) {
	for _, fact := range protocol.declaration.Facts {
		if fact.Name == name {
			return fact, true
		}
	}
	return syntax.ProtocolFact{}, false
}

// inferProtocolFact types `Proto.fact` as a function from the fact's parameters to bool,
// with the protocol's parameters fresh. It adds no constraint: naming a fact asks for no
// dictionary, so a binding that names one gains no dictionary parameter.
func (c *Checker) inferProtocolFact(n *syntax.Select, qualifier string, protocol protocolInfo, fact syntax.ProtocolFact) Expr {
	if !c.state.readingPredicate {
		c.report(n.Span, n.Field, qualifier+"."+n.Field+" is a fact: name it in requires, not as a value", nil, nil)
	}
	replacements := map[string]types.Type{}
	for _, parameter := range protocol.declaration.Params {
		replacements[parameter.Name] = c.freshType()
	}
	declared := types.NamedFunction(fact.Types, fact.Params, types.Bool)
	info := ExprInfo{Span: n.Span, Type: c.u.Substituter(replacements)(declared)}
	if n.Constraint == nil {
		return &Select{ExprInfo: info, Field: fact.Name, Protocol: protocol.declaration.Name}
	}
	// A checked build's clause calls the fact through the dictionary of the constraint
	// that defines it, as it calls a protocol method; the member is the fact's.
	info.Predicates = []types.Predicate{*n.Constraint}
	return &Select{ExprInfo: info, Field: FactMember(fact.Name), Protocol: protocol.declaration.Name}
}

// deferOperatorDemand queues the `requires` demand of the protocol method an operator
// use selects, through the path a call's demand takes (dischargePrecondition). An
// operator protocol has one method, and the operands are its arguments.
func (c *Checker) deferOperatorDemand(n *syntax.Binary, constraint types.Predicate, local map[string]localBinding) {
	info, found := c.protocols[predicateID(constraint)]
	if !found || info.declaration == nil || len(info.declaration.Methods) != 1 || len(constraint.Args) != len(info.declaration.Params) {
		return
	}
	declared, ok := info.declaration.Methods[0].Type.(types.Func)
	if !ok || declared.Precondition() == nil {
		return
	}
	replacements := map[string]types.Type{}
	for i, parameter := range info.declaration.Params {
		replacements[parameter.Name] = constraint.Args[i]
	}
	method, ok := c.u.Substituter(replacements)(declared).(types.Func)
	if !ok {
		return
	}
	c.deferDemand(demandSite{
		Span: n.Span, Callee: n.Operator.String(), Arguments: []syntax.Expr{n.Left, n.Right},
		Parameters: method.Parameters(), Constraints: []types.Predicate{constraint},
	}, method.Precondition(), local)
}

// checkFactSelection reports a protocol-fact use in a signature that two of the
// signature's constraints both match: the signature would not say which one it means.
func (c *Checker) checkFactSelection(span syntax.Span, name string, signature types.Type, declared []types.Predicate) {
	if len(declared) < 2 {
		return
	}
	function, ok := c.u.Head(signature).(types.Func)
	if !ok || function.Precondition() == nil {
		return
	}
	precondition := function.Precondition()
	_, problems := c.expandProtocolFacts(precondition.Predicate, factScopeOf(precondition.Params, function.Parameters(), declared))
	for _, problem := range problems {
		c.report(span, name, name+": "+problem, nil, nil)
	}
}

// withArgumentTypes records on each call in pred the type of every argument that names a
// parameter in typeOf, unless the call already records one. A predicate body written over
// parameters gets the types of the terms that replace them (types.PredCall.ArgTypes), so
// substituting the terms keeps what selection reads.
func withArgumentTypes(pred types.PredicateExpr, typeOf map[string]types.Type) types.PredicateExpr {
	return mapPredCalls(pred, func(call types.PredCall) (types.PredicateExpr, bool) {
		argTypes := make([]types.Type, len(call.Arguments))
		copy(argTypes, call.ArgTypes)
		arguments := make([]types.PredicateExpr, len(call.Arguments))
		for i, argument := range call.Arguments {
			arguments[i] = withArgumentTypes(argument, typeOf)
			if name, ok := argument.(types.PredName); ok && argTypes[i] == nil {
				argTypes[i] = typeOf[name.Name]
			}
		}
		call.Arguments, call.ArgTypes = arguments, argTypes
		return call, true
	})
}

// checkedRequires is the precondition a checked build tests at entry to a binding: the
// binding's requires clause with each protocol fact an implementation expands replaced by
// that implementation's body, and each use that none expands marked with the constraint
// whose dictionary defines the fact (types.PredCall.Dictionary). The emitter calls the
// fact through that dictionary (design.md#checked-run).
func (c *Checker) checkedRequires(binding Binding) types.PredicateExpr {
	function, ok := c.u.Head(binding.Type).(types.Func)
	if !ok || binding.Requires == nil || function.Precondition() == nil || !c.mentionsProtocolFact(binding.Requires) {
		return binding.Requires
	}
	precondition := function.Precondition()
	scope := factScopeOf(precondition.Params, function.Parameters(), binding.Dictionaries)
	expander := &factExpander{c: c, scope: scope, seen: map[string]bool{}}
	var position func(types.PredicateExpr) types.PredicateExpr
	position = func(pred types.PredicateExpr) types.PredicateExpr {
		return mapPredCalls(pred, func(call types.PredCall) (types.PredicateExpr, bool) {
			call.Arguments = slices.Clone(call.Arguments)
			for i := range call.Arguments {
				call.Arguments[i] = position(call.Arguments[i])
			}
			for i, dictionary := range binding.Dictionaries {
				if call.Constraint != nil && predicateEqual(c.u, dictionary, *call.Constraint) {
					call.Dictionary = i + 1
					break
				}
			}
			return call, true
		})
	}
	return position(expander.expand(binding.Requires))
}

// CheckedFact is one fact an implementation defines: its parameters, its body, a
// predicate whose comparisons carry their operand types where the implementation's types
// are known, and Test, the body as a typed bool expression over the parameters for the
// emitter to lower. Test is nil when a parameter's type holds a variable or the body could
// not be typed, and a checked build refuses the fact then.
type CheckedFact struct {
	Name   string
	Params []string
	Body   types.PredicateExpr
	Test   Expr
}

// checkedFacts is the facts an implementation defines, each typed in this module.
func (c *Checker) checkedFacts(implementation *syntax.ImplementDecl, registered implementationInfo, protocol protocolInfo) []CheckedFact {
	facts := make([]CheckedFact, len(implementation.Facts))
	for i, fact := range implementation.Facts {
		facts[i] = CheckedFact{Name: fact.Name, Params: fact.Params, Body: fact.Body}
		if parameterTypes, closed := c.factParameterTypes(fact, registered, protocol); closed {
			body := c.expandPredicateAliasExpr(fact.Body)
			body, problems := c.expandProtocolFacts(body, factScopeOf(fact.Params, parameterTypes, nil))
			if len(problems) == 0 {
				facts[i].Test = c.typedTest(body, fact.Params, parameterTypes, types.Qualified{Type: types.Bool})
			}
		}
	}
	return facts
}

// primitiveFacts collects the facts of the core operator implementations this module can
// see, declared here or imported.
func (c *Checker) primitiveFacts() map[ImplementationKey][]CheckedFact {
	facts := map[ImplementationKey][]CheckedFact{}
	for _, registry := range []map[ImplementationKey]implementationInfo{c.implementations, c.externalImplementations} {
		for key, info := range registry {
			if info.declaration != nil && len(info.declaration.Facts) > 0 && isCoreOperatorPrimitive(key) {
				if protocol, found := c.protocols[key.Protocol]; found {
					facts[key] = c.checkedFacts(info.declaration, info, protocol)
				}
			}
		}
	}
	return facts
}

// factParameterTypes is the types of a fact's parameters as the implementation types the
// protocol's: the declared parameter types with the protocol's own parameters replaced by
// the implementation's arguments. It reports false when the fact does not match the
// protocol's declaration or a type still holds a variable.
func (c *Checker) factParameterTypes(fact syntax.ImplementationFact, registered implementationInfo, protocol protocolInfo) ([]types.Type, bool) {
	replacements := map[string]types.Type{}
	for i, parameter := range protocol.declaration.Params {
		if i < len(registered.args) {
			replacements[parameter.Name] = registered.args[i]
		}
	}
	substitute := c.u.Substituter(replacements)
	declared, found := protocolFactNamed(protocol, fact.Name)
	if !found || len(declared.Types) != len(fact.Params) {
		return nil, false
	}
	parameterTypes := make([]types.Type, len(fact.Params))
	for i := range fact.Params {
		parameterTypes[i] = substitute(declared.Types[i])
		if types.HasFreeVariable(parameterTypes[i]) {
			return nil, false
		}
	}
	return parameterTypes, true
}

// typeImplementationFacts records, on the body of each fact an implementation defines, the
// operand type of each comparison, with the fact's parameters typed as the implementation
// types the protocol's parameters. Expanding the fact at a use then yields a body whose
// comparisons carry their operand types, which the decider reads. A fact whose parameter
// types still hold a variable stays untyped.
func (c *Checker) typeImplementationFacts(implementation *syntax.ImplementDecl, registered implementationInfo, protocol protocolInfo) {
	for i := range implementation.Facts {
		fact := &implementation.Facts[i]
		parameterTypes, closed := c.factParameterTypes(*fact, registered, protocol)
		if !closed {
			continue
		}
		local := map[string]localBinding{}
		for j, parameter := range fact.Params {
			c.bindLocal(local, parameter, parameterTypes[j])
		}
		diagnostics, demands, constraints := len(c.diagnostics), c.demands, c.state.activePredicates
		c.demands = nil
		body := c.expandPredicateAliasExpr(fact.Body)
		var checked Expr
		c.withOwnFieldConstraints(func() { checked = c.inferPredicate(body, fact.Params, local, fact.Span) })
		typed := c.typedRequires(body, checked)
		c.diagnostics, c.demands, c.state.activePredicates = c.diagnostics[:diagnostics], demands, constraints
		fact.Body = typed
	}
}
