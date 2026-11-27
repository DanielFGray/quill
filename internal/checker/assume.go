package checker

import (
	"path"
	"slices"
	"strconv"
	"strings"

	"quill/internal/syntax"
	"quill/internal/types"
)

// Obligation is one result fact a module states without proof: the checker could not show
// that the value at Span carries Fact, and an `assume` of the module that owns the fact says
// it does (design.md#assume). `quill check` lists every one.
type Obligation struct {
	Module  string
	Binding string
	// Member is the record path to the stated result, empty when the binding's own result states it.
	Member string
	Fact   string
	Span   syntax.Span
	// Declaration is true when an `assume name : Type` declaration states the fact, a binding or
	// a foreign member: its declared type is then the contract a checked build tests. The expression
	// `assume(value, P)` leaves it false.
	Declaration bool
	// Predicate is the typed fact of an expression-form obligation, which a checked build would have to test.
	Predicate types.PredicateExpr
}

// assumption is the `assume name : Type` declaration being checked. While it is set, a
// refinement of the declared type that the body does not carry is taken as stated and listed.
type assumption struct {
	name string
	body syntax.Expr
	// declared holds the inline refinements of the declared type. Only these are taken as
	// stated, so a refinement a call inside the body demands of its argument still has to
	// be proved.
	declared []types.Where
	// declaredNamed holds the named refined types of the declared type that this module
	// declares. A named refined type is nominal, so only its own module may state it
	// (design.md#assume); the same type written in an importing module is proved or checked.
	declaredNamed []types.Named
	found         map[string]bool
	// returned holds the expressions whose value the body returns: the body, a returned
	// lambda's body, and the argument of a returned `ok`. Only a comparison made there may take a
	// declared refinement as stated; an argument to a call inside the body is a demand and needs a
	// proof, whatever its refinement prints like.
	returned map[syntax.Expr][]string
	// comparing counts the open comparisons of a returned value with its declared type, and
	// compared is the innermost one, with the record members that lead to it.
	comparing int
	compared  syntax.Expr
	members   []string
}

// checkAssumed runs check for a binding. A binding that is not `assume`d runs as it is. An
// assumed one runs with its declared result refinements taken as stated where the body does
// not prove them, and it is reported when the body proves all of them
// (design.md#assume).
func (c *Checker) checkAssumed(name string, span syntax.Span, body syntax.Expr, declared types.Type, check func()) {
	if own := c.own(name); own == nil || !own.assumed {
		check()
		return
	}
	a := &assumption{name: name, body: body, found: map[string]bool{}, returned: c.returnedValues(body)}
	types.MapInlines(declared, func(inline types.Where, _ types.Type, _ []string) types.Where {
		a.declared = append(a.declared, inline)
		return inline
	})
	types.EachNamed(declared, func(named types.Named) {
		if named.Module == c.file {
			a.declaredNamed = append(a.declaredNamed, named)
		}
	})
	c.assumption = a
	defer func() { c.assumption = nil }()
	reported := len(c.diagnostics)
	check()
	// A body that failed its check may have stopped before it reached the obligations.
	if len(a.found) == 0 && len(c.diagnostics) == reported {
		c.report(span, name, "assume "+name+" is unnecessary: the checker proves every result fact its type states", nil, nil)
	}
}

// assumeTail takes the result fact of the assumed binding's own function as stated, at the
// tail the body returns. It answers false for any other function, whose result fact the
// checker must prove.
func (c *Checker) assumeTail(tail syntax.Expr, rf *resultFactCheck) bool {
	if c.assumption == nil || !rf.assumed {
		return false
	}
	members, _ := c.returnedByAssumption(rf.lambda)
	c.statedResult(rf.name, resultMembers(members), tail.Info().Span, rf.predicate)
	return true
}

// statedResult lists one obligation, once per member and fact, after the owner check.
func (c *Checker) statedResult(binding string, at []string, span syntax.Span, predicate types.PredicateExpr) {
	member := strings.Join(at, ".")
	// A bool result states its fact only when true, so the obligation is the right side.
	if implies, ok := predicate.(types.PredImplies); ok {
		predicate = implies.Right
	}
	fact := types.PredicateString(predicate, nil)
	key := member + " " + fact
	if c.assumption != nil {
		if c.assumption.found[key] {
			return
		}
		c.assumption.found[key] = true
	}
	if !c.ownsStatedFacts(span, binding, predicate) {
		return
	}
	c.obligations = append(c.obligations, Obligation{Module: c.file, Binding: binding, Member: member, Fact: fact, Span: span, Declaration: true})
}

// ownsStatedFacts reports whether this module owns every fact the predicate names, and
// reports the first it does not. An assume of a fact is legal only in the module that
// declares it, and a predicate that names no fact is a plain refinement, which any module
// may assume of its own result (design.md#assume).
func (c *Checker) ownsStatedFacts(span syntax.Span, binding string, predicate types.PredicateExpr) bool {
	owned := true
	mapPredNames(predicate, func(name types.PredName) types.PredicateExpr {
		fact, isFact := c.allFacts[FactKey{name.Module, name.Name}]
		if owned && isFact && fact.owner != c.file {
			module := strings.TrimSuffix(path.Base(fact.owner), ".quill")
			c.report(span, binding, "assume of "+fact.name+" is legal only in the module that owns it. "+module+" declares it.", nil, nil)
			owned = false
		}
		return name
	})
	return owned
}

// obligationMember finds where a body builds the member the unifier reached along at: the
// field value of the record the body returns, and the labels that led to it. The path also
// holds positions that are not fields, such as an element type, so it stops at the first
// label the body's record literal does not write, and falls back to the whole body when the
// body is not a record literal.
func (c *Checker) obligationMember(body syntax.Expr, at []string) ([]string, syntax.Span) {
	node := body
	var members []string
	for _, label := range at {
		record := c.recordOf(node)
		if record == nil {
			break
		}
		index := slices.IndexFunc(record.Fields, func(f syntax.PayloadField) bool { return f.Name == label })
		if index < 0 {
			break
		}
		members = append(members, label)
		node = record.Fields[index].Value
	}
	return members, node.Info().Span
}

// recordOf is the record literal a body returns, through lambdas, `let`, a block's last
// expression and a call that passes its argument's value on (passesValue).
func (c *Checker) recordOf(node syntax.Expr) *syntax.RecordExpr {
	for {
		switch n := node.(type) {
		case *syntax.RecordExpr:
			return n
		case *syntax.Lambda:
			node = n.Body
		case *syntax.LetExpr:
			node = n.Body
		case *syntax.DoExpr:
			node = n.Result
		case *syntax.Call:
			if !c.passesValue(n) {
				return nil
			}
			node = n.Arguments[0]
		default:
			return nil
		}
	}
}

// inferAssumeCall reads `assume(value, P)`: the value, carrying the fact P. P may name only
// facts this module owns, and the call is listed as an obligation. A bool value carries P
// only when it is true, as a service check does.
func (c *Checker) inferAssumeCall(n *syntax.Call, local map[string]localBinding, info func(types.Type) ExprInfo) Expr {
	value := c.infer(n.Arguments[0], local, nil)
	predicate, ok := syntax.PredicateFromExpr(n.Arguments[1])
	if !ok {
		c.report(n.Arguments[1].Info().Span, "assume", "assume states a fact: write a predicate such as isOwnerOf(who, org) as its second argument", nil, nil)
		return value
	}
	predicate = c.qualifyPredicateFacts(c.tagLocalNames(predicate, local))
	if !c.ownsStatedFacts(n.Span, "assume", predicate) {
		return value
	}
	base := c.u.Resolve(value.Info().Type)
	binder, stated := "_", predicate
	isBool := types.Equal(base, types.Bool)
	if isBool {
		binder, stated = "b", types.PredImplies{Left: types.PredName{Name: "b"}, Right: predicate}
	} else if term, isTerm := c.pureTerm(n.Arguments[0], local); isTerm {
		// The refinement a value carries speaks of the value itself, so a part of a larger
		// value (a record field, an array element) that the value flows into meets it by
		// its binder, as it meets a refinement written in a type.
		binder, stated = abstractTerm(predicate, term)
	}
	value.Info().Type = types.InlineWhere(base, binder, stated)
	if c.assumeCalls == nil {
		c.assumeCalls = map[*syntax.Call]bool{}
	}
	c.assumeCalls[n] = true
	if !isBool {
		c.state.knownFacts = append(c.state.knownFacts, c.proofFact(predicate))
	}
	c.obligations = append(c.obligations, Obligation{Module: c.file, Binding: c.state.currentBindingName, Fact: types.PredicateString(predicate, nil), Span: n.Span, Predicate: predicate})
	return value
}

// assumeAsValue rewrites a demand so each `assume(value, P)` in it reads as its value: the
// term of the call is the term of its first argument, and P is a known fact about that term
// from the call on (inferAssumeCall adds it).
func (c *Checker) assumeAsValue(x syntax.Expr) syntax.Expr {
	switch n := x.(type) {
	case *syntax.Unary:
		return &syntax.Unary{ExprInfo: n.ExprInfo, Operator: n.Operator, Operand: c.assumeAsValue(n.Operand)}
	case *syntax.Binary:
		return &syntax.Binary{ExprInfo: n.ExprInfo, Operator: n.Operator, Left: c.assumeAsValue(n.Left), Right: c.assumeAsValue(n.Right), Identity: n.Identity}
	case *syntax.Select:
		return &syntax.Select{ExprInfo: n.ExprInfo, Value: c.assumeAsValue(n.Value), Field: n.Field, Constructor: n.Constructor}
	case *syntax.Call:
		if c.assumeCalls[n] {
			return c.assumeAsValue(n.Arguments[0])
		}
		arguments := make([]syntax.Expr, len(n.Arguments))
		for i, argument := range n.Arguments {
			arguments[i] = c.assumeAsValue(argument)
		}
		return &syntax.Call{ExprInfo: n.ExprInfo, Function: n.Function, Arguments: arguments}
	default:
		return x
	}
}

// isAssumeCall reports whether a call is the expression form `assume(value, P)`.
func (c *Checker) isAssumeCall(n *syntax.Call, local map[string]localBinding) bool {
	name, ok := n.Function.(*syntax.Name)
	if !ok || name.Text != "assume" || len(n.Arguments) != 2 {
		return false
	}
	if _, shadowed := local[name.Text]; shadowed {
		return false
	}
	_, declared := c.valueType(name.Text)
	return !declared
}

// qualifyPredicateFacts tags the fact names in a predicate with their declaring module.
func (c *Checker) qualifyPredicateFacts(predicate types.PredicateExpr) types.PredicateExpr {
	return mapPredNames(predicate, func(name types.PredName) types.PredicateExpr {
		if fact, ok := c.factNamed(name.Name); ok && name.Module == "" {
			name.Module = fact.owner
		}
		return name
	})
}

// sortedObligations orders the list by position, so it reads top to bottom through the file.
func sortedObligations(list []Obligation) []Obligation {
	slices.SortStableFunc(list, func(a, b Obligation) int { return a.Span.Start.Offset - b.Span.Start.Offset })
	return list
}

// checkAssumedForeign checks a foreign member written `assume name : Type`: the module
// states the facts of the result because the host cannot be checked. It may state a plain
// refinement of its own result and facts this module owns; a check atom is no fact of this
// module's, and a fact another module owns is that module's to state. The member is one
// obligation. It reports false when it refused the member (design.md#assume).
func (c *Checker) checkAssumedForeign(member syntax.ForeignMember) bool {
	function, isFunction := c.u.Resolve(member.Type).(types.Func)
	if isFunction && c.reportUnboundResultNames(member.Span, member.Name, function) {
		return false
	}
	if atom, found := c.effectfulResultFact(member, true); found {
		c.report(member.Span, member.Name, "assume of "+c.checkAtomHead(atom)+" is legal only in the module that owns it.", nil, nil)
		return false
	}
	var stated []types.PredicateExpr
	types.MapInlines(DeclaredResult(member.Type), func(inline types.Where, inlineBase types.Type, _ []string) types.Where {
		stated = append(stated, inline.Predicate)
		return inline
	})
	for _, predicate := range stated {
		if !c.ownsStatedFacts(member.Span, member.Name, predicate) {
			return false
		}
	}
	_, refinedValue := c.foreignResultRefinement(member)
	if len(stated) == 0 && !refinedValue {
		c.report(member.Span, member.Name, "assume "+member.Name+" is unnecessary: its result states no fact", nil, nil)
		return false
	}
	for _, predicate := range stated {
		if implies, ok := predicate.(types.PredImplies); ok {
			predicate = implies.Right
		}
		c.obligations = append(c.obligations, Obligation{Module: c.file, Binding: member.Name, Fact: types.PredicateString(predicate, nil), Span: member.Span, Declaration: true})
	}
	if result, found := c.foreignResultRefinement(member); found && len(stated) == 0 {
		c.obligations = append(c.obligations, Obligation{Module: c.file, Binding: member.Name, Fact: c.print(result), Span: member.Span, Declaration: true})
	}
	return true
}

// checkAtomHead is the name of the first call in a predicate that is not a fact, or the whole
// predicate when it holds none. A predicate alias is called by its own name, so the name is
// the one the author wrote.
func (c *Checker) checkAtomHead(predicate types.PredicateExpr) string {
	switch p := predicate.(type) {
	case types.PredCall:
		if name, ok := p.Function.(types.PredName); ok && !c.callsFact(p) {
			return name.Name
		}
	case types.PredUnary:
		return c.checkAtomHead(p.Operand)
	case types.PredBinary:
		if head := c.checkAtomHead(p.Left); head != types.PredicateString(p.Left, nil) {
			return head
		}
		return c.checkAtomHead(p.Right)
	case types.PredImplies:
		if head := c.checkAtomHead(p.Left); head != types.PredicateString(p.Left, nil) {
			return head
		}
		return c.checkAtomHead(p.Right)
	}
	return types.PredicateString(predicate, nil)
}

// tagLocalNames gives each local value a predicate names the binding it reads, so the
// predicate compares by binding and not by spelling.
func (c *Checker) tagLocalNames(predicate types.PredicateExpr, local map[string]localBinding) types.PredicateExpr {
	return mapPredNames(predicate, func(name types.PredName) types.PredicateExpr {
		if binding, found := local[name.Name]; found {
			name.ID = binding.id
		}
		return name
	})
}

// returnedValues maps each expression whose value a binding's body returns to the labels of
// the record members that lead to it. A value is returned through lambdas, a call that
// passes its argument's value on (passesValue), `let`
// and the fields of a record literal, the elements of an array and the elements of a tuple. A field is checked against its declared member type (a
// layer member proves its own facts), so it is a returned value as well as part of the record.
func (c *Checker) returnedValues(body syntax.Expr) map[syntax.Expr][]string {
	returned := map[syntax.Expr][]string{}
	var collect func(node syntax.Expr, members []string)
	collect = func(node syntax.Expr, members []string) {
		for node != nil {
			// A call that passes its argument's value on is not itself compared: its result
			// carries what its argument proves or states, so a fact is listed once, where the
			// argument builds it.
			if call, isCall := node.(*syntax.Call); isCall && c.passesValue(call) {
				node = call.Arguments[0]
				continue
			}
			returned[node] = members
			switch n := node.(type) {
			case *syntax.Lambda:
				node, members = n.Body, resultMembers(members)
			case *syntax.LetExpr:
				node = n.Body
			case *syntax.DoExpr:
				node = n.Result
			case *syntax.RecordExpr:
				if n.Base != nil {
					return
				}
				for _, field := range n.Fields {
					collect(field.Value, append(slices.Clone(members), field.Name))
				}
				return
			case *syntax.Array:
				// An element is returned at the member its array is: the array's type names
				// the element's refinement, and no label separates them.
				for _, element := range n.Elements {
					if !element.Spread {
						collect(element.Value, members)
					}
				}
				return
			case *syntax.Tuple:
				for _, element := range n.Elements {
					collect(element, members)
				}
				return
			default:
				return
			}
		}
	}
	collect(body, nil)
	return returned
}

// comparingReturned runs compare, a comparison of value with its expected type, and lets the
// assumption take declared refinements as stated during it when value is a returned value.
func (c *Checker) comparingReturned(value syntax.Expr, compare func() bool) bool {
	a := c.assumption
	if a == nil {
		return compare()
	}
	members, isReturned := a.returned[value]
	if !isReturned {
		return compare()
	}
	a.comparing++
	savedCompared, savedMembers := a.compared, a.members
	a.compared, a.members = value, members
	defer func() { a.comparing--; a.compared, a.members = savedCompared, savedMembers }()
	return compare()
}

// callsFact reports whether a predicate call names a fact. A fact is stated by `assume`; a
// call to anything else, such as a service check, is a check atom and no fact of the module
// that states it.
func (c *Checker) callsFact(call types.PredCall) bool {
	name, ok := call.Function.(types.PredName)
	if !ok {
		return false
	}
	if name.Module != "" {
		_, isFact := c.allFacts[FactKey{name.Module, name.Name}]
		return isFact
	}
	_, isFact := c.factNamed(name.Name)
	return isFact
}

// returnedByAssumption reports whether the assumed binding being checked returns value, and
// the record members that lead to it.
func (c *Checker) returnedByAssumption(value syntax.Expr) ([]string, bool) {
	if c.assumption == nil {
		return nil, false
	}
	members, ok := c.assumption.returned[value]
	return members, ok
}

// resultMembers names the result of the function at the end of members, so a listed obligation
// reads as a fact about what the member returns: `postStore.insert(result)`. The binding's own
// function has no member and keeps the binding's name.
func resultMembers(members []string) []string {
	if len(members) == 0 {
		return members
	}
	named := slices.Clone(members)
	named[len(named)-1] += "(result)"
	return named
}

// Assumptions counts the claims the module takes on trust by `assume`: each `assume name : Type`
// declaration, whether a binding or a foreign member, and each `assume(value, P)` expression. A
// declaration states one obligation per result fact, and counts once.
func (p *Program) Assumptions() int {
	declared := map[string]bool{}
	expressions := 0
	for _, obligation := range p.Obligations {
		if obligation.Declaration {
			declared[obligation.Binding] = true
		} else {
			expressions++
		}
	}
	return len(declared) + expressions
}

// statedAt is a comparison of an assumed binding's returned value with its declared type,
// as a flow site keeps it: the assumption, the value compared, and the record members
// that lead to it.
type statedAt struct {
	assumption *assumption
	compared   syntax.Expr
	members    []string
}

// takeAsStated is the assumption's answer to a declared refinement that a returned value
// does not carry: it lists the fact as an obligation of the member the value leads to and
// takes it as stated. The refinement is an inline one the declared type states, or a named
// refined type that this module declares. It answers false outside a comparison of a returned
// value (stated is nil), and for a refinement the declared type does not state, which the
// body must prove. at is the record labels below the compared value.
func (c *Checker) takeAsStated(stated *statedAt, at []string, expected types.Qualifier) bool {
	if stated == nil {
		return false
	}
	members, span := c.obligationMember(stated.compared, at)
	member := append(slices.Clone(stated.members), members...)
	switch r := expected.(type) {
	case types.Where:
		if !slices.ContainsFunc(stated.assumption.declared, func(w types.Where) bool { return inlineText(w) == inlineText(r) }) {
			return false
		}
		c.statedResult(stated.assumption.name, member, span, r.Predicate)
		return true
	case types.Named:
		if !slices.Contains(stated.assumption.declaredNamed, r) {
			return false
		}
		c.statedNamed(stated.assumption.name, member, span, r)
		return true
	}
	return false
}

// statedNamed lists the obligation that a value is of the named refined type r, once per
// member. The fact reads as the type's name, and a checked build tests the declared type.
func (c *Checker) statedNamed(binding string, at []string, span syntax.Span, r types.Named) {
	member := strings.Join(at, ".")
	key := member + " " + r.Name
	if c.assumption.found[key] {
		return
	}
	c.assumption.found[key] = true
	c.obligations = append(c.obligations, Obligation{Module: c.file, Binding: binding, Member: member, Fact: r.Name, Span: span, Declaration: true})
}

// inlineText is the key by which an inline refinement a flow demands is matched against
// the ones the assumed declaration states: its binder and printed predicate.
func inlineText(w types.Where) string {
	return w.Binder + " -> " + types.PredicateString(w.Predicate, nil)
}

// abstractTerm writes a fresh binder in place of term wherever predicate reads it, so
// `within(tree, at)` about the value `at` becomes `v -> within(tree, v)`. A predicate that
// does not read the term keeps the unnamed binder.
func abstractTerm(predicate, term types.PredicateExpr) (string, types.PredicateExpr) {
	taken := map[string]bool{}
	mapPredNames(predicate, func(name types.PredName) types.PredicateExpr {
		taken[name.Name] = true
		return name
	})
	binder := "v"
	for i := 1; taken[binder]; i++ {
		binder = "v" + strconv.Itoa(i)
	}
	found := false
	var replace func(types.PredicateExpr) types.PredicateExpr
	replace = func(p types.PredicateExpr) types.PredicateExpr {
		if sameTerm(p, term) {
			found = true
			return types.PredName{Name: binder}
		}
		switch n := p.(type) {
		case types.PredUnary:
			n.Operand = replace(n.Operand)
			return n
		case types.PredBinary:
			n.Left, n.Right = replace(n.Left), replace(n.Right)
			return n
		case types.PredImplies:
			n.Left, n.Right = replace(n.Left), replace(n.Right)
			return n
		case types.PredSelect:
			n.Value = replace(n.Value)
			return n
		case types.PredCall:
			arguments := make([]types.PredicateExpr, len(n.Arguments))
			for i, argument := range n.Arguments {
				arguments[i] = replace(argument)
			}
			n.Arguments = arguments
			return n
		}
		return p
	}
	abstracted := replace(predicate)
	if !found {
		return "_", predicate
	}
	return binder, abstracted
}

// sameTerm reports whether two predicate terms are the same name, by binding, or the same
// field selections of one.
func sameTerm(a, b types.PredicateExpr) bool {
	switch x := a.(type) {
	case types.PredName:
		y, ok := b.(types.PredName)
		return ok && x.Name == y.Name && x.ID == y.ID
	case types.PredSelect:
		y, ok := b.(types.PredSelect)
		return ok && x.Field == y.Field && sameTerm(x.Value, y.Value)
	}
	return false
}

// passesValue reports whether call hands its one argument's value on as its own: `ok(x)`,
// and any function whose type, with no constraint, takes a value of a type variable a, or an
// Effect or Layer of a, and gives an Effect or Layer of that same a. Such a function cannot
// make an a of its own, so the value its result carries is the argument's, and a fact the
// declared type states of it is a fact of the argument (Wadler, "Theorems for free!",
// https://doi.org/10.1145/99370.99404). So `Layer.succeed({ ... })` and
// `Layer.effect(do { ...; ok({ ... }) })` return their record, as `ok` does.
func (c *Checker) passesValue(call *syntax.Call) bool {
	name, isName := call.Function.(*syntax.Name)
	if !isName || len(call.Arguments) != 1 {
		return false
	}
	if c.scope.id(name.Text) == coreOK {
		return true
	}
	scheme := c.schemeOf(name.Text)
	if scheme == nil || len(scheme.Predicates) > 0 {
		return false
	}
	function, isFunction := scheme.Type.(types.Func)
	if !isFunction || len(function.Parameters()) != 1 {
		return false
	}
	_, _, given, wrapped := types.RowParts(function.Result())
	if !wrapped {
		return false
	}
	variable, isVar := given.(types.Var)
	if !isVar {
		return false
	}
	taken := function.Parameters()[0]
	if _, _, value, isWrapped := types.RowParts(taken); isWrapped {
		taken = value
	}
	argument, isVar := taken.(types.Var)
	return isVar && argument.Name == variable.Name
}
