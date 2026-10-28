// An alias is a name for a type: `alias Name<params> = Type` (design.md#type-aliases). The checker
// expands every application away, so unification, kinds and emission never see
// the alias. Validation keeps names visible where they were written.
package checker

import (
	"slices"

	"strings"

	"quill/internal/syntax"
	"quill/internal/types"
)

// expandAliases replaces every alias application in t by what the alias stands
// for, resolves constructors so their inferred Param.Row flags are visible, and
// normalizes free variables in row slots to row variables. A cycle is already
// reported, and expansion stops at an alias that takes part in one, so the type
// it returns is the one as written with kinds made consistent for Instantiation.
func (c *Checker) expandAliases(t types.Type) types.Type {
	return types.NormalizeRowVariables(c.expand(t, map[string]bool{}))
}

// collectAlias records an alias before checking uses, including uses that appear earlier.
func (c *Checker) collectAlias(d *syntax.AliasDecl) {
	c.aliases[d.Name] = aliasInfo{
		identity: c.identities[d.Name],
		params:   d.Params,
		target:   c.aliasTarget(d),
		rows:     c.aliasRowParams(d.Target, d.Params),
		span:     d.Span,
	}
}

// checkAliasCycles reports recursive aliases and stops their later expansion.
func (c *Checker) checkAliasCycles() {
	const (
		unvisited = iota
		onStack
		settled
	)
	state := map[string]int{}
	var visit func(string)
	visit = func(name string) {
		state[name] = onStack
		for _, used := range c.aliasUses(c.aliases[name].target) {
			switch state[used] {
			case unvisited:
				visit(used)
			case onStack:
				info := c.aliases[used]
				info.cyclic = true
				c.aliases[used] = info
				c.report(info.span, used, "S24: alias "+used+" is recursive", nil, nil)
			}
		}
		state[name] = settled
	}
	for name := range c.aliases {
		if state[name] == unvisited {
			visit(name)
		}
	}
}

func (c *Checker) rememberWrittenAliases(name string, typ types.Type) {
	seen := map[string]bool{}
	for _, alias := range c.writtenAliases[name] {
		seen[alias] = true
	}
	for _, alias := range c.aliasUses(typ) {
		if !seen[alias] {
			seen[alias] = true
			c.writtenAliases[name] = append(c.writtenAliases[name], alias)
		}
	}
}

func (c *Checker) retainWrittenAliases(name string) {
	aliases := c.writtenAliases[name]
	if len(aliases) == 0 || len(c.diagnostics) == 0 {
		return
	}
	diagnostic := &c.diagnostics[len(c.diagnostics)-1]
	if diagnostic.Name == name {
		diagnostic.Message += " (type alias " + strings.Join(aliases, ", ") + ")"
	}
}

// aliasInfo is one collected alias. Target carries rigid parameters in place of
// the declaration's own, so an application substitutes into a type that no use
// site can otherwise bind. identity is the alias's DeclarationID so rigid
// parameter names match across import (same scheme as nominal types).
type aliasInfo struct {
	identity DeclarationID
	params   []types.Param
	target   types.Type
	// rows names parameters the target uses as row tails.
	rows   map[string]bool
	span   syntax.Span
	cyclic bool
}

// aliasTarget makes the declaration's parameters rigid until an application
// substitutes its own arguments.
func (c *Checker) aliasTarget(d *syntax.AliasDecl) types.Type {
	owner := c.identities[d.Name]
	var rigid func(types.Type) types.Type
	rigid = func(t types.Type) types.Type {
		if placeholder, ok := t.(types.Var); ok {
			if u, pending := c.pendingUnions[placeholder.Name]; pending {
				u.Members = slices.Clone(u.Members)
				for i, member := range u.Members {
					// A bare variable in a value union is its row tail
					// (design.md#one-row-variable-per-union).
					if v, bare := member.(types.Var); bare {
						member = types.RowVar{Name: v.Name, Level: v.Level}
					}
					u.Members[i] = rigid(member)
				}
				c.pendingUnions[placeholder.Name] = u
				return t
			}
		}
		for _, param := range d.Params {
			if isParameter(t, param.Name) {
				return c.aliasVariable(t, rigidParamName(owner, param.Name))
			}
		}
		return c.rebuild(t, rigid)
	}
	return rigid(d.Target)
}

// aliasRowParams marks parameters used as row tails by the alias target,
// including the tails of the value unions it writes.
func (c *Checker) aliasRowParams(target types.Type, params []types.Param) map[string]bool {
	rows := map[string]bool{}
	var walk func(types.Type)
	walk = func(t types.Type) {
		if v, ok := t.(types.RowVar); ok {
			for _, param := range params {
				if isParameter(v, param.Name) {
					rows[param.Name] = true
				}
			}
			return
		}
		if placeholder, ok := t.(types.Var); ok {
			for _, member := range c.pendingUnions[placeholder.Name].Members {
				walk(member)
			}
		}
		for _, child := range typeChildren(t) {
			walk(child)
		}
	}
	walk(target)
	return rows
}

// aliasUses lists each alias in the target once, in source type traversal order.
func (c *Checker) aliasUses(target types.Type) []string {
	var used []string
	seen := map[string]bool{}
	var walk func(types.Type)
	walk = func(t types.Type) {
		if x, ok := t.(types.Apply); ok && x.Con.Module == "" {
			if _, isAlias := c.aliases[x.Con.Name]; isAlias && !seen[x.Con.Name] {
				seen[x.Con.Name] = true
				used = append(used, x.Con.Name)
			}
		}
		for _, child := range typeChildren(t) {
			walk(child)
		}
	}
	walk(target)
	return used
}

func (c *Checker) expand(t types.Type, expanding map[string]bool) types.Type {
	x, ok := t.(types.Apply)
	if !ok {
		return c.rebuild(t, func(child types.Type) types.Type { return c.expand(child, expanding) })
	}
	if x.Con.Module != "" {
		x.Con = c.resolveConstructor(x.Con)
		return c.rebuild(x, func(child types.Type) types.Type { return c.expand(child, expanding) })
	}
	if ref, isRefined := c.refinements[x.Con.Name]; isRefined {
		return types.Refined{Name: x.Con.Name, Base: c.expand(ref.base, expanding), Module: ref.module}
	}
	info, isAlias := c.aliases[x.Con.Name]
	if !isAlias || len(x.Args) != len(info.params) {
		typ := c.rebuild(t, func(child types.Type) types.Type { return c.expand(child, expanding) })
		if applied, ok := typ.(types.Apply); ok {
			applied.Con = c.resolveConstructor(applied.Con)
			return applied
		}
		return typ
	}
	return c.expandAlias(x, info, expanding)
}

func (c *Checker) expandAlias(x types.Apply, info aliasInfo, expanding map[string]bool) types.Type {
	if info.cyclic || expanding[x.Con.Name] {
		return x
	}
	args := make([]types.Type, len(x.Args))
	for i, arg := range x.Args {
		args[i] = asRow(c.expand(arg, expanding), info.rows[info.params[i].Name])
	}
	replacements := make(map[string]types.Type, len(info.params))
	for i, param := range info.params {
		replacements[rigidParamName(info.identity, param.Name)] = args[i]
	}
	nested := make(map[string]bool, len(expanding)+1)
	for name := range expanding {
		nested[name] = true
	}
	nested[x.Con.Name] = true
	return c.expand(c.u.Substitute(c.boundUnions(info.target), replacements), nested)
}

// asRow reads a bare name as the row it stands for where the alias's target puts
// its parameter in a row slot. The parser does the same for a declared name that
// states a row parameter; an alias's parameters are read off its target, so the
// reading happens here.
func asRow(t types.Type, row bool) types.Type {
	if !row {
		return t
	}
	if variable, ok := t.(types.Var); ok {
		return types.RowVar{Name: variable.Name, Level: variable.Level}
	}
	return t
}

// isParameter reports whether t is one occurrence of the named parameter: the
// parser ends such a name with "/name", and nothing else in a type does.
func isParameter(t types.Type, name string) bool {
	switch x := t.(type) {
	case types.Var:
		return hasVarSuffix(x.Name, name)
	case types.RowVar:
		return hasVarSuffix(x.Name, name)
	}
	return false
}

func hasVarSuffix(name, parameter string) bool {
	suffix := "/" + parameter
	return len(name) >= len(suffix) && name[len(name)-len(suffix):] == suffix
}

// aliasVariable names a rigid parameter of an alias, keeping the kind and the
// labels a row parameter carries.
func (c *Checker) aliasVariable(t types.Type, name string) types.Type {
	switch x := t.(type) {
	case types.Var:
		return c.u.Skolem(name, false, nil)
	case types.RowVar:
		return c.u.Skolem(name, true, x.Lacks)
	}
	return t
}

// typeChildren lists the types one type value holds, so a walk over a type does
// not have to enumerate the algebra again.
func typeChildren(t types.Type) []types.Type {
	switch x := t.(type) {
	case types.Apply:
		return x.Args
	case types.ApplyVar:
		return append([]types.Type{x.Head}, x.Args...)
	case types.Func:
		return append(x.Parameters(), x.Result())
	case types.RecordType:
		return []types.Type{x.Row()}
	case types.UnionType:
		return []types.Type{x.Row()}
	case types.RowExtend:
		return []types.Type{x.Value(), x.Tail()}
	case types.RowCase:
		return []types.Type{x.Value(), x.Tail()}
	case types.Refined:
		return []types.Type{x.Base}
	case types.Inline:
		return []types.Type{x.Base}
	}
	return nil
}

// rebuild copies each composite type with its children expanded. A type alias
// can occur at any position, including a function side or a row value.
func (c *Checker) rebuild(t types.Type, with func(types.Type) types.Type) types.Type {
	children := typeChildren(t)
	switch x := t.(type) {
	case types.Apply:
		return types.Apply{Con: x.Con, Args: rebuildAll(children, with)}
	case types.ApplyVar:
		return types.ApplyVar{Head: x.Head, Args: rebuildAll(x.Args, with)}
	case types.Func:
		return x.Map(with)
	case types.RecordType:
		return types.Record(with(x.Row()))
	case types.UnionType:
		return c.u.CopiedUnion(with(x.Row()))
	case types.RowExtend:
		return types.Member(x.Label, with(x.Value()), with(x.Tail()))
	case types.RowCase:
		return types.Case(x.Label, with(x.Value()), with(x.Tail()))
	case types.Refined:
		return types.Refined{Name: x.Name, Base: with(x.Base), Module: x.Module}
	case types.Inline:
		return types.Inline{Base: with(x.Base), Binder: x.Binder, Predicate: x.Predicate}
	}
	return t
}

func rebuildAll(children []types.Type, with func(types.Type) types.Type) []types.Type {
	out := make([]types.Type, len(children))
	for i, child := range children {
		out[i] = with(child)
	}
	return out
}

// predicateAliasInfo is one collected predicate alias (design.md#predicate-aliases):
// `alias mayRead(user, path) = P` names a predicate over its parameters. It emits
// nothing; the checker expands it where a demand or a fact names it.
type predicateAliasInfo struct {
	name   string
	params []string
	body   types.PredicateExpr
	span   syntax.Span
}

// collectPredicateAlias records a predicate alias before checking uses, including
// uses that appear earlier.
func (c *Checker) collectPredicateAlias(d *syntax.PredicateAliasDecl) {
	c.predicateAliases[d.Name] = predicateAliasInfo{name: d.Name, params: d.Params, body: d.Body, span: d.Span}
}

// expandPredicateAlias replaces every predicate-alias call in expr by what the
// alias stands for, substituting the call's arguments for the alias's parameters.
// A recursive alias stops expanding at the revisit. Arguments keep their own
// binding identities, so the decider compares names by binding, not spelling.
func (c *Checker) expandPredicateAlias(expr syntax.Expr) syntax.Expr {
	return c.expandPredicateAliasSeen(expr, map[string]bool{})
}

func (c *Checker) expandPredicateAliasSeen(expr syntax.Expr, seen map[string]bool) syntax.Expr {
	switch n := expr.(type) {
	case *syntax.Call:
		if name, ok := n.Function.(*syntax.Name); ok {
			if info, ok := c.predicateAliases[name.Text]; ok && !seen[name.Text] && len(n.Arguments) == len(info.params) {
				args := make(map[string]syntax.Expr, len(info.params))
				for i, param := range info.params {
					args[param] = c.expandPredicateAliasSeen(n.Arguments[i], seen)
				}
				// seen guards the current expansion path only, so a sibling use of
				// the same alias with other arguments still expands.
				seen[name.Text] = true
				expanded := c.expandPredicateAliasSeen(predicateToSyntax(info.body, args), seen)
				delete(seen, name.Text)
				return expanded
			}
		}
		return c.copyCallType(n, &syntax.Call{Function: c.expandPredicateAliasSeen(n.Function, seen), Arguments: expandExprs(n.Arguments, seen, c.expandPredicateAliasSeen)})
	case *syntax.Binary:
		return &syntax.Binary{Operator: n.Operator, Left: c.expandPredicateAliasSeen(n.Left, seen), Right: c.expandPredicateAliasSeen(n.Right, seen), Identity: n.Identity}
	case *syntax.Unary:
		return &syntax.Unary{Operator: n.Operator, Operand: c.expandPredicateAliasSeen(n.Operand, seen)}
	case *syntax.Select:
		return &syntax.Select{Value: c.expandPredicateAliasSeen(n.Value, seen), Field: n.Field}
	}
	return expr
}

func expandExprs(args []syntax.Expr, seen map[string]bool, walk func(syntax.Expr, map[string]bool) syntax.Expr) []syntax.Expr {
	out := make([]syntax.Expr, len(args))
	for i, arg := range args {
		out[i] = walk(arg, seen)
	}
	return out
}

// expandPredicateAliasExpr is expandPredicateAlias at the predicate level, for
// printing the expanded form in a diagnostic. The alias body's parameter names
// are replaced by the application's argument predicates.
func (c *Checker) expandPredicateAliasExpr(pred types.PredicateExpr) types.PredicateExpr {
	return c.expandPredicateAliasExprSeen(pred, map[string]bool{})
}

func (c *Checker) expandPredicateAliasExprSeen(pred types.PredicateExpr, seen map[string]bool) types.PredicateExpr {
	switch p := pred.(type) {
	case types.PredCall:
		if name, ok := p.Function.(types.PredName); ok {
			if info, ok := c.predicateAliases[name.Name]; ok && !seen[name.Name] && len(p.Arguments) == len(info.params) {
				repl := make(map[string]types.PredicateExpr, len(info.params))
				for i, param := range info.params {
					repl[param] = c.expandPredicateAliasExprSeen(p.Arguments[i], seen)
				}
				// seen guards the current expansion path only, as in expandPredicateAliasSeen.
				seen[name.Name] = true
				expanded := c.expandPredicateAliasExprSeen(substitutePredicate(info.body, repl), seen)
				delete(seen, name.Name)
				return expanded
			}
		}
		return types.PredCall{Function: c.expandPredicateAliasExprSeen(p.Function, seen), Arguments: expandPreds(p.Arguments, seen, c.expandPredicateAliasExprSeen), At: p.At}
	case types.PredBinary:
		return types.PredBinary{Op: p.Op, Left: c.expandPredicateAliasExprSeen(p.Left, seen), Right: c.expandPredicateAliasExprSeen(p.Right, seen), Operand: p.Operand, At: p.At}
	case types.PredUnary:
		return types.PredUnary{Op: p.Op, Operand: c.expandPredicateAliasExprSeen(p.Operand, seen), At: p.At}
	case types.PredSelect:
		return types.PredSelect{Value: c.expandPredicateAliasExprSeen(p.Value, seen), Field: p.Field, At: p.At}
	case types.PredImplies:
		return types.PredImplies{Left: c.expandPredicateAliasExprSeen(p.Left, seen), Right: c.expandPredicateAliasExprSeen(p.Right, seen), At: p.At}
	case types.PredRecord:
		fields := make([]types.PredField, len(p.Fields))
		for i, field := range p.Fields {
			fields[i] = types.PredField{Name: field.Name, Value: c.expandPredicateAliasExprSeen(field.Value, seen)}
		}
		p.Fields = fields
		return p
	case types.PredArray:
		p.Elements = expandPreds(p.Elements, seen, c.expandPredicateAliasExprSeen)
		return p
	}
	return pred
}

func expandPreds(args []types.PredicateExpr, seen map[string]bool, walk func(types.PredicateExpr, map[string]bool) types.PredicateExpr) []types.PredicateExpr {
	out := make([]types.PredicateExpr, len(args))
	for i, arg := range args {
		out[i] = walk(arg, seen)
	}
	return out
}

// substitutePredicate replaces every PredName in pred that keys repl with the
// predicate it stands for. It is the predicate-level counterpart of
// predicateToSyntax's argument substitution.
func substitutePredicate(pred types.PredicateExpr, repl map[string]types.PredicateExpr) types.PredicateExpr {
	switch p := pred.(type) {
	case types.PredName:
		if r, ok := repl[p.Name]; ok {
			return r
		}
		return p
	case types.PredUnary:
		return types.PredUnary{Op: p.Op, Operand: substitutePredicate(p.Operand, repl), At: p.At}
	case types.PredBinary:
		return types.PredBinary{Op: p.Op, Left: substitutePredicate(p.Left, repl), Right: substitutePredicate(p.Right, repl), Operand: p.Operand, At: p.At}
	case types.PredSelect:
		return types.PredSelect{Value: substitutePredicate(p.Value, repl), Field: p.Field, At: p.At}
	case types.PredCall:
		args := make([]types.PredicateExpr, len(p.Arguments))
		for i, a := range p.Arguments {
			args[i] = substitutePredicate(a, repl)
		}
		return types.PredCall{Function: substitutePredicate(p.Function, repl), Arguments: args, At: p.At}
	case types.PredImplies:
		return types.PredImplies{Left: substitutePredicate(p.Left, repl), Right: substitutePredicate(p.Right, repl), At: p.At}
	case types.PredRecord:
		fields := make([]types.PredField, len(p.Fields))
		for i, field := range p.Fields {
			fields[i] = types.PredField{Name: field.Name, Value: substitutePredicate(field.Value, repl)}
		}
		p.Fields = fields
		return p
	case types.PredArray:
		elements := make([]types.PredicateExpr, len(p.Elements))
		for i, element := range p.Elements {
			elements[i] = substitutePredicate(element, repl)
		}
		p.Elements = elements
		return p
	}
	return pred
}
