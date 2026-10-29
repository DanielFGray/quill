package checker

import (
	"path"
	"slices"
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
}

// assumption is the `assume name : Type` declaration being checked. While it is set, a
// refinement of the declared type that the body does not carry is taken as stated and listed.
type assumption struct {
	name string
	body syntax.Expr
	// declared holds the printed inline refinements of the declared type. Only these are
	// taken as stated, so a refinement a call inside the body demands of its argument still
	// has to be proved.
	declared []string
	found    map[string]bool
	// returned holds the expressions whose value the body returns: the body, a returned
	// lambda's body, and the argument of a returned `ok`. Only a comparison made there may take a
	// declared refinement as stated; an argument to a call inside the body is a demand and needs a
	// proof, whatever its refinement prints like.
	returned map[syntax.Expr]bool
	// comparing counts the open comparisons of a returned value with its declared type.
	comparing int
}

// checkAssumed runs check for a binding. A binding that is not `assume`d runs as it is. An
// assumed one runs with its declared result refinements taken as stated where the body does
// not prove them, and it is reported when the body proves all of them
// (design.md#assume).
func (c *Checker) checkAssumed(name string, span syntax.Span, body syntax.Expr, declared types.Type, check func()) {
	if !c.assumed[name] {
		check()
		return
	}
	a := &assumption{name: name, body: body, found: map[string]bool{}, returned: returnedValues(body)}
	types.MapInlines(declared, func(inline types.Inline, _ []string) types.Inline {
		a.declared = append(a.declared, types.Print(inline))
		return inline
	})
	c.assumption = a
	defer func() { c.assumption = nil }()
	c.u.AssumingGaps(func(at []string, expected types.Inline, _ types.Type) bool {
		if a.comparing == 0 || !slices.Contains(a.declared, types.Print(expected)) {
			return false
		}
		members, span := obligationMember(body, at)
		c.statedResult(name, members, span, expected.Predicate)
		return true
	}, check)
	if len(a.found) == 0 {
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
	c.statedResult(rf.name, nil, tail.Info().Span, rf.predicate)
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
	c.obligations = append(c.obligations, Obligation{Module: c.file, Binding: binding, Member: member, Fact: fact, Span: span})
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
func obligationMember(body syntax.Expr, at []string) ([]string, syntax.Span) {
	node := body
	var members []string
	for _, label := range at {
		record := recordOf(node)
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

// recordOf is the record literal a body returns, through lambdas, `let` and `ok(...)`.
func recordOf(node syntax.Expr) *syntax.RecordExpr {
	for {
		switch n := node.(type) {
		case *syntax.RecordExpr:
			return n
		case *syntax.Lambda:
			node = n.Body
		case *syntax.LetExpr:
			node = n.Body
		case *syntax.Call:
			if name, isName := n.Function.(*syntax.Name); !isName || name.Text != "ok" || len(n.Arguments) != 1 {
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
	refined := types.Inline{Base: base, Binder: "_", Predicate: predicate}
	if types.Equal(base, types.Bool) {
		refined.Binder = "b"
		refined.Predicate = types.PredImplies{Left: types.PredName{Name: "b"}, Right: predicate}
	}
	value.Info().Type = refined
	c.obligations = append(c.obligations, Obligation{Module: c.file, Binding: c.currentBindingName, Fact: types.PredicateString(predicate, nil), Span: n.Span})
	return value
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
	_, declared := c.env[name.Text]
	return !declared
}

// qualifyPredicateFacts tags the fact names in a predicate with their declaring module.
func (c *Checker) qualifyPredicateFacts(predicate types.PredicateExpr) types.PredicateExpr {
	return mapPredNames(predicate, func(name types.PredName) types.PredicateExpr {
		if fact, ok := c.facts[name.Name]; ok && name.Module == "" {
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
	types.MapInlines(DeclaredResult(member.Type), func(inline types.Inline, _ []string) types.Inline {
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
		c.obligations = append(c.obligations, Obligation{Module: c.file, Binding: member.Name, Fact: types.PredicateString(predicate, nil), Span: member.Span})
	}
	if result, found := c.foreignResultRefinement(member); found && len(stated) == 0 {
		c.obligations = append(c.obligations, Obligation{Module: c.file, Binding: member.Name, Fact: types.Print(result), Span: member.Span})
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

// returnedValues is the set of expressions whose value a binding's body returns, through
// lambdas, `ok(...)` and `let`. It stops at a record literal: a field of the record is
// compared as part of the record.
func returnedValues(body syntax.Expr) map[syntax.Expr]bool {
	returned := map[syntax.Expr]bool{}
	for node := body; node != nil; {
		returned[node] = true
		switch n := node.(type) {
		case *syntax.Lambda:
			node = n.Body
		case *syntax.LetExpr:
			node = n.Body
		case *syntax.Call:
			name, isName := n.Function.(*syntax.Name)
			if !isName || name.Text != "ok" || len(n.Arguments) != 1 {
				return returned
			}
			node = n.Arguments[0]
		default:
			return returned
		}
	}
	return returned
}

// comparingReturned runs compare, a comparison of value with its expected type, and lets the
// assumption take declared refinements as stated during it when value is a returned value.
func (c *Checker) comparingReturned(value syntax.Expr, compare func() bool) bool {
	a := c.assumption
	if a == nil || !a.returned[value] {
		return compare()
	}
	a.comparing++
	defer func() { a.comparing-- }()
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
	_, isFact := c.facts[name.Name]
	return isFact
}
