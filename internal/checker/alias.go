// An alias is a name for a type: `alias Name<params> = Type` (design.md#type-aliases). The checker
// expands every application away, so unification, kinds and emission never see
// the alias. Validation keeps names visible where they were written.
package checker

import (
	"fmt"
	"path"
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
	return c.qualifyFacts(types.NormalizeRowVariables(c.expand(t, map[string]bool{})))
}

// collectAlias records an alias before checking uses, including uses that appear earlier.
func (c *Checker) collectAlias(d *syntax.AliasDecl) {
	c.define(d.Name).alias = &aliasInfo{
		identity: c.scope.id(d.Name),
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
	state := map[*aliasInfo]int{}
	var visit func(*aliasInfo)
	visit = func(alias *aliasInfo) {
		state[alias] = onStack
		for _, used := range c.aliasUses(alias.target) {
			info := c.objectOf(used).alias
			switch state[info] {
			case unvisited:
				visit(info)
			case onStack:
				info.cyclic = true
				c.report(info.span, used, "S24: alias "+used+" is recursive", nil, nil)
			}
		}
		state[alias] = settled
	}
	for _, alias := range objectsWith(c, aliasOf) {
		if state[alias] == unvisited {
			visit(alias)
		}
	}
}

func (c *Checker) rememberWrittenAliases(name string, typ types.Type) {
	own := c.ownFor(name)
	seen := map[string]bool{}
	for _, alias := range own.writtenAliases {
		seen[alias] = true
	}
	for _, alias := range c.aliasUses(typ) {
		if !seen[alias] {
			seen[alias] = true
			own.writtenAliases = append(own.writtenAliases, alias)
		}
	}
}

func (c *Checker) retainWrittenAliases(name string) {
	own := c.own(name)
	if own == nil || len(own.writtenAliases) == 0 || len(c.diagnostics) == 0 {
		return
	}
	diagnostic := &c.diagnostics[len(c.diagnostics)-1]
	if diagnostic.Name == name {
		diagnostic.Message += " (type alias " + strings.Join(own.writtenAliases, ", ") + ")"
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
	owner := c.scope.id(d.Name)
	var rigid func(types.Type) types.Type
	rigid = func(t types.Type) types.Type {
		if placeholder, ok := t.(types.Var); ok {
			if u, pending := c.state.pendingUnions[placeholder.Name]; pending {
				u.Members = slices.Clone(u.Members)
				for i, member := range u.Members {
					// A bare variable in a value union is its row tail
					// (design.md#one-row-variable-per-union).
					if v, bare := member.(types.Var); bare {
						member = types.RowVar{Name: v.Name, Level: v.Level}
					}
					u.Members[i] = rigid(member)
				}
				c.state.pendingUnions[placeholder.Name] = u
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
			for _, member := range c.state.pendingUnions[placeholder.Name].Members {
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
			if _, isAlias := c.aliasNamed(x.Con.Name); isAlias && !seen[x.Con.Name] {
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
	if keyed, isModule := c.keyModuleLabels(t, func(child types.Type) types.Type { return c.expand(child, expanding) }); isModule {
		return keyed
	}
	x, ok := t.(types.Apply)
	if !ok {
		rebuild := func() types.Type {
			return c.rebuild(t, func(child types.Type) types.Type { return c.expand(child, expanding) })
		}
		if function, isFunction := t.(types.Func); isFunction {
			return c.withValueScope(function.ParameterNames(), function.Parameters(), rebuild)
		}
		return rebuild()
	}
	if x.Con.Module == types.ModuleLabelModule {
		return c.moduleMembers(x)
	}
	if members, isModule := c.namespaceType(x); isModule {
		return members
	}
	if x.Con.Module == types.ServiceLabelModule {
		// An unresolved label stays in place; validateTypeStructure reports it.
		if service, declared := c.services[x.Con.Name]; declared {
			return c.declaredSurface(x.Con.Name, service)
		}
		return x
	}
	if x.Con.Module != "" {
		x.Con = c.resolveConstructor(x.Con)
		return c.rebuild(x, func(child types.Type) types.Type { return c.expand(child, expanding) })
	}
	if ref, isRefined := c.refinementNamed(x.Con.Name); isRefined {
		return types.Refine(c.expand(ref.base, expanding), c.declaredName(x.Con.Name), ref.module)
	}
	info, isAlias := c.aliasNamed(x.Con.Name)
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
	target := c.u.Substitute(c.boundUnions(info.target), replacements)
	target = c.substituteValues(target, x.Con.Name, c.valueArguments(x.Con.Name, info, args))
	return c.expand(target, nested)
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
	case types.Slotted:
		return []types.Type{x.Rest()}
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
	case types.Slotted:
		return types.Qualify(with(x.Rest()), x.Outer())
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
	params []string
	body   types.PredicateExpr
	span   syntax.Span
}

// fitsExprs says whether a call with these arguments applies the alias: one argument per
// parameter, or, for an alias of no parameters, the one unit argument that `go()` passes
// (design.md#one-call-form).
func (info predicateAliasInfo) fitsExprs(arguments []syntax.Expr) bool {
	if len(info.params) == 0 && len(arguments) == 1 {
		literal, ok := arguments[0].(*syntax.Literal)
		return ok && literal.Kind == syntax.Unit
	}
	return len(arguments) == len(info.params)
}

// fitsPredicates is fitsExprs for a call in a predicate.
func (info predicateAliasInfo) fitsPredicates(arguments []types.PredicateExpr) bool {
	if len(info.params) == 0 && len(arguments) == 1 {
		_, ok := arguments[0].(types.PredUnit)
		return ok
	}
	return len(arguments) == len(info.params)
}

// collectPredicateAlias records a predicate alias before checking uses, including
// uses that appear earlier.
func (c *Checker) collectPredicateAlias(d *syntax.PredicateAliasDecl) {
	c.define(d.Name).predicateAlias = &predicateAliasInfo{params: d.Params, body: d.Body, span: d.Span}
}

// expandPredicateAlias replaces every predicate-alias call in expr by what the
// alias stands for, substituting the call's arguments for the alias's parameters.
// A recursive alias stops expanding at the revisit. Arguments keep their own
// binding identities, so the decider compares names by binding, not spelling.
func (c *Checker) expandPredicateAlias(expr syntax.Expr) syntax.Expr {
	return c.expandPredicateAliasSeen(expr, map[FactKey]bool{})
}

func (c *Checker) expandPredicateAliasSeen(expr syntax.Expr, seen map[FactKey]bool) syntax.Expr {
	switch n := expr.(type) {
	case *syntax.Call:
		if name, ok := n.Function.(*syntax.Name); ok {
			if info, ok := c.aliasFor(name.Text, name.Module); ok && !seen[FactKey{name.Module, name.Text}] && info.fitsExprs(n.Arguments) {
				args := make(map[string]syntax.Expr, len(info.params))
				for i, param := range info.params {
					args[param] = c.expandPredicateAliasSeen(n.Arguments[i], seen)
				}
				// seen guards the current expansion path only, so a sibling use of
				// the same alias with other arguments still expands.
				seen[FactKey{name.Module, name.Text}] = true
				expanded := c.expandPredicateAliasSeen(predicateToSyntax(info.body, args), seen)
				delete(seen, FactKey{name.Module, name.Text})
				return expanded
			}
		}
		return c.copyCallType(n, &syntax.Call{Function: c.expandPredicateAliasSeen(n.Function, seen), Arguments: expandExprs(n.Arguments, seen, c.expandPredicateAliasSeen)})
	case *syntax.Binary:
		return &syntax.Binary{Operator: n.Operator, Left: c.expandPredicateAliasSeen(n.Left, seen), Right: c.expandPredicateAliasSeen(n.Right, seen), Identity: n.Identity}
	case *syntax.Unary:
		return &syntax.Unary{Operator: n.Operator, Operand: c.expandPredicateAliasSeen(n.Operand, seen)}
	case *syntax.Select:
		return &syntax.Select{Value: c.expandPredicateAliasSeen(n.Value, seen), Field: n.Field, Constructor: n.Constructor}
	}
	return expr
}

// expandPredicateValue rewrites a call of a predicate that has a body (an `alias` or a
// `fact` with a body) used as a value into the body, each parameter replaced by its
// argument (design.md#predicate-aliases). The caller checks the result in place of the
// call, so `if big(n)` narrows as `if n > 10` does and emit sees only the body.
// A parameter the body reads more than once takes a `let` binding when its argument is
// not a plain name, literal or field path, so the argument runs once. An effectful
// argument is refused. ok is false when the call names no such predicate.
func (c *Checker) expandPredicateValue(call *syntax.Call, local map[string]localBinding) (expanded syntax.Expr, ok bool) {
	name, isName := call.Function.(*syntax.Name)
	if !isName || name.Kind == syntax.UpperName {
		return nil, false
	}
	if _, bound := local[name.Text]; bound && name.Module == "" {
		return nil, false
	}
	if _, bound := c.valueType(name.Text); bound && name.Module == "" {
		return nil, false
	}
	info, found := c.aliasFor(name.Text, name.Module)
	if !found {
		return nil, false
	}
	refused := &syntax.Literal{ExprInfo: syntax.ExprInfo{Span: call.Span, Type: types.Bool}, Kind: syntax.False, Value: "false"}
	key := FactKey{name.Module, name.Text}
	if c.valueExpanding[key] {
		c.report(call.Span, name.Text, name.Text+" is recursive: a recursive predicate has no value to read", nil, nil)
		return refused, true
	}
	if !info.fitsExprs(call.Arguments) {
		c.report(call.Span, name.Text, fmt.Sprintf("%s takes %d argument(s), not %d", name.Text, len(info.params), len(call.Arguments)), nil, nil)
		return refused, true
	}
	args := make(map[string]syntax.Expr, len(info.params))
	var bindings []syntax.LetBinding
	for i, param := range info.params {
		argument := call.Arguments[i]
		if !c.pureTermCalls(argument) {
			c.report(argument.Info().Span, name.Text, "the argument of "+name.Text+" must be pure: "+name.Text+" is its body with the arguments substituted", nil, nil)
			return refused, true
		}
		if predicateReads(info.body, param) > 1 && !cheapTerm(argument) {
			fresh := fmt.Sprintf("$arg%d", argument.Info().Span.Start.Offset)
			bindings = append(bindings, syntax.LetBinding{Span: argument.Info().Span, Name: fresh, Value: argument})
			argument = &syntax.Name{ExprInfo: syntax.ExprInfo{Span: argument.Info().Span}, Text: fresh}
		}
		args[param] = argument
	}
	body := predicateToSyntax(info.body, args)
	if len(bindings) > 0 {
		body = &syntax.LetExpr{ExprInfo: syntax.ExprInfo{Span: call.Span}, Bindings: bindings, Body: body}
	}
	return body, true
}

// inferExpandedPredicate checks the body expandPredicateValue made for a call, with the
// predicate marked so a body that names itself is refused rather than expanded forever.
func (c *Checker) inferExpandedPredicate(call *syntax.Call, body syntax.Expr, local map[string]localBinding, expected types.Type) Expr {
	name := call.Function.(*syntax.Name)
	key := FactKey{name.Module, name.Text}
	c.valueExpanding[key] = true
	defer delete(c.valueExpanding, key)
	return c.infer(body, local, expected)
}

// predicateReads counts the places pred reads the name.
func predicateReads(pred types.PredicateExpr, name string) int {
	count := 0
	mapPredNames(pred, func(n types.PredName) types.PredicateExpr {
		if n.Name == name && n.Module == "" {
			count++
		}
		return n
	})
	return count
}

// cheapTerm reports whether an expression is a name, a literal or a field path of one:
// reading it twice costs nothing and has no effect.
func cheapTerm(expr syntax.Expr) bool {
	switch n := expr.(type) {
	case *syntax.Name, *syntax.Literal:
		return true
	case *syntax.Select:
		return cheapTerm(n.Value)
	}
	return false
}

func expandExprs(args []syntax.Expr, seen map[FactKey]bool, walk func(syntax.Expr, map[FactKey]bool) syntax.Expr) []syntax.Expr {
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
	return c.expandPredicateAliasExprSeen(pred, map[FactKey]bool{})
}

func (c *Checker) expandPredicateAliasExprSeen(pred types.PredicateExpr, seen map[FactKey]bool) types.PredicateExpr {
	switch p := pred.(type) {
	case types.PredCall:
		if name, ok := p.Function.(types.PredName); ok {
			if info, ok := c.aliasFor(name.Name, name.Module); ok && !seen[FactKey{name.Module, name.Name}] && info.fitsPredicates(p.Arguments) {
				repl := make(map[string]types.PredicateExpr, len(info.params))
				for i, param := range info.params {
					repl[param] = c.expandPredicateAliasExprSeen(p.Arguments[i], seen)
				}
				// seen guards the current expansion path only, as in expandPredicateAliasSeen.
				seen[FactKey{name.Module, name.Name}] = true
				expanded := c.expandPredicateAliasExprSeen(substitutePredicate(info.body, repl), seen)
				delete(seen, FactKey{name.Module, name.Name})
				return expanded
			}
		}
		return types.PredCall{Function: c.expandPredicateAliasExprSeen(p.Function, seen), Arguments: expandPreds(p.Arguments, seen, c.expandPredicateAliasExprSeen), ArgTypes: p.ArgTypes, Constraint: p.Constraint, At: p.At}
	case types.PredBinary:
		return types.PredBinary{Op: p.Op, Left: c.expandPredicateAliasExprSeen(p.Left, seen), Right: c.expandPredicateAliasExprSeen(p.Right, seen), At: p.At}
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

func expandPreds(args []types.PredicateExpr, seen map[FactKey]bool, walk func(types.PredicateExpr, map[FactKey]bool) types.PredicateExpr) []types.PredicateExpr {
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
		return types.PredBinary{Op: p.Op, Left: substitutePredicate(p.Left, repl), Right: substitutePredicate(p.Right, repl), At: p.At}
	case types.PredSelect:
		return types.PredSelect{Value: substitutePredicate(p.Value, repl), Field: p.Field, At: p.At}
	case types.PredCall:
		args := make([]types.PredicateExpr, len(p.Arguments))
		for i, a := range p.Arguments {
			args[i] = substitutePredicate(a, repl)
		}
		return types.PredCall{Function: substitutePredicate(p.Function, repl), Arguments: args, ArgTypes: p.ArgTypes, Constraint: p.Constraint, At: p.At}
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

// factInfo is one collected `fact` (design.md#module-facts-two-kinds). A fact with a
// body is also a predicate alias, so the checker expands it where a demand or a known
// fact names it. A bodiless fact (body nil) stays an atom no expansion removes, and
// owner is the only module that introduces it.
type FactKey struct{ Module, Name string }

type factInfo struct {
	name   string
	params []string
	body   types.PredicateExpr
	owner  string
}

// collectFact records a fact before checking uses. The body of a fact is validated as an
// alias body is, and expands through the same code.
func (c *Checker) collectFact(d *syntax.FactDecl) {
	fact := factInfo{name: d.Name, params: d.Params, body: d.Body, owner: c.file}
	c.define(d.Name).fact = new(fact)
	c.allFacts[FactKey{c.file, d.Name}] = fact
	if d.Body == nil {
		return
	}
	c.define(d.Name).predicateAlias = &predicateAliasInfo{params: d.Params, body: d.Body, span: d.Span}
	c.validateIntPredicate(d.Body, d.Span)
}

// inferFactName types a fact named in a predicate as a function from its parameters to
// bool, so a call with the wrong number of arguments is an ordinary arity error. A fact
// outside a predicate has no value to read: it emits nothing.
func (c *Checker) inferFactName(n *syntax.Name, info func(types.Type) ExprInfo) (Expr, bool) {
	fact, ok := c.factNamed(n.Text)
	if !ok {
		return nil, false
	}
	if !c.state.readingPredicate {
		c.report(n.Span, n.Text, n.Text+" is a fact: name it in requires, in a result refinement or in a Proof, not as a value", nil, nil)
		return &Name{ExprInfo: info(c.freshType()), Text: n.Text}, true
	}
	params := make([]types.Type, len(fact.params))
	for i := range params {
		params[i] = c.freshType()
	}
	return &Name{ExprInfo: info(types.Function(params, types.Bool)), Text: n.Text, Declaration: c.scope.id(n.Text)}, true
}

// ownerNote explains an unestablished goal that names a bodiless fact another module
// owns: this module has no body to prove it from and no right to state it, so the
// owner's exported check is its only source (design.md#module-facts-two-kinds). It
// returns "" when the goal names no such fact.
func (c *Checker) ownerNote(goal types.PredicateExpr) string {
	note := ""
	mapPredNames(goal, func(name types.PredName) types.PredicateExpr {
		fact, ok := c.allFacts[FactKey{name.Module, name.Name}]
		if ok && note == "" && fact.body == nil && fact.owner != c.file {
			owner := strings.TrimSuffix(path.Base(fact.owner), ".quill")
			note = ". " + fact.name + " has no body: only " + owner + " introduces it"
		}
		return name
	})
	return note
}

// qualifyFacts tags each fact a written type names with the module that declares it, so
// the name keeps its meaning when the type reaches another module. Two modules may each
// declare `isOwnerOf`; a demand of one is not met by the other's fact. A name a function
// parameter shadows is not a fact.
func (c *Checker) qualifyFacts(t types.Type) types.Type {
	protocolFacts := c.hasProtocolFacts()
	if !c.hasFacts() && !protocolFacts {
		return t
	}
	return types.MapPredicates(t, func(pred types.PredicateExpr, bound []string) types.PredicateExpr {
		return mapPredNames(pred, func(name types.PredName) types.PredicateExpr {
			if protocolFacts && name.Module == "" && name.ID == 0 && !slices.Contains(bound, name.Name) {
				// A protocol named in a fact use keeps the module that declares it.
				if id := c.scope.id(name.Name); c.protocols[id].declaration != nil && len(c.protocols[id].declaration.Facts) > 0 {
					name.Module = id.Module
					return name
				}
			}
			fact, ok := c.factNamed(name.Name)
			if !ok || name.Module != "" || name.ID != 0 || slices.Contains(bound, name.Name) {
				return name
			}
			name.Module = fact.owner
			return name
		})
	})
}

// aliasFor finds the predicate alias a name stands for. A fact name carries its declaring
// module, and a fact with a body expands to its own body even when the module in hand
// declares another fact of that name.
func (c *Checker) aliasFor(name, module string) (predicateAliasInfo, bool) {
	if module != "" {
		fact, ok := c.allFacts[FactKey{module, name}]
		if !ok || fact.body == nil {
			return predicateAliasInfo{}, false
		}
		return predicateAliasInfo{params: fact.params, body: fact.body}, true
	}
	info, ok := c.predicateAliasNamed(name)
	return info, ok
}

// checkResultFacts checks the predicates a service or foreign member states in its result. A name
// that resolves to nothing is reported as `requires` reports it. Then it reports a declaration that states, in what a member returns, a
// bodiless fact another module owns. A service layer or a JavaScript host would introduce
// that fact with nothing in Quill to check it, and only the owning module may introduce a
// bodiless fact (design.md#module-facts-two-kinds). A `requires` is a demand and passes.
func (c *Checker) checkResultFacts(span syntax.Span, member string, declared types.Type) (refused bool) {
	function, ok := c.u.Resolve(declared).(types.Func)
	if !ok {
		return false
	}
	refused = c.reportUnboundResultNames(span, member, function)
	seen := map[FactKey]bool{}
	var visit func(pred types.PredicateExpr)
	visit = func(pred types.PredicateExpr) {
		mapPredNames(pred, func(name types.PredName) types.PredicateExpr {
			key := FactKey{name.Module, name.Name}
			fact, ok := c.allFacts[key]
			if !ok || seen[key] {
				return name
			}
			seen[key] = true
			switch {
			case fact.body != nil:
				visit(fact.body)
			case fact.owner != c.file:
				owner := strings.TrimSuffix(path.Base(fact.owner), ".quill")
				c.report(span, member, member+" cannot state "+fact.name+" in its result: "+fact.name+" has no body, so only "+owner+" introduces it", nil, nil)
				refused = true
			}
			return name
		})
	}
	types.MapInlines(function.Result(), func(inline types.Where, inlineBase types.Type, _ []string) types.Where {
		visit(inline.Predicate)
		return inline
	})
	return refused
}

// qualifyFactBodies tags the fact names in each body this module declares with their
// declaring module. The body is exported as it stands, so an importer expanding it must not
// resolve a name in it against the importer's own facts. A fact's parameters are not facts.
// It runs once every fact of the module is collected, so a body may name a later fact.
func (c *Checker) qualifyFactBodies() {
	for id, fact := range objectsWith(c, factOf) {
		if fact.body == nil || fact.owner != c.file {
			continue
		}
		fact.body = mapPredNames(fact.body, func(n types.PredName) types.PredicateExpr {
			if other, ok := c.factNamed(n.Name); ok && n.Module == "" && n.ID == 0 && !slices.Contains(fact.params, n.Name) {
				n.Module = other.owner
			}
			return n
		})
		c.allFacts[FactKey{c.file, id.Name}] = *fact
		c.objects[id].predicateAlias.body = fact.body
	}
}

// reportUnboundResultNames reports each name in a function's result refinements that is
// neither a parameter, the refinement's own binder, nor a fact, predicate alias or value in
// scope. Without it a mistyped or unimported fact in a service result would check silently.
func (c *Checker) reportUnboundResultNames(span syntax.Span, member string, function types.Func) (reported bool) {
	reportedNames := map[string]bool{}
	parameters := function.ParameterNames()
	types.MapInlines(function.Result(), func(inline types.Where, inlineBase types.Type, bound []string) types.Where {
		mapPredNames(inline.Predicate, func(name types.PredName) types.PredicateExpr {
			if name.Module != "" || name.ID != 0 || name.Name == inline.Binder || slices.Contains(bound, name.Name) || slices.Contains(parameters, name.Name) || reportedNames[name.Name] {
				return name
			}
			if _, ok := c.valueType(name.Name); ok {
				return name
			}
			if _, ok := c.constructorNamed(name.Name); ok {
				return name
			}
			if _, ok := c.predicateAliasNamed(name.Name); ok {
				return name
			}
			if _, ok := c.factNamed(name.Name); ok {
				return name
			}
			reportedNames[name.Name] = true
			c.report(span, member, c.unboundMessage(name.Name, "unbound name "+name.Name, c.valueNamesInScope(nil)), nil, nil)
			reported = true
			return name
		})
		return inline
	})
	return reported
}

// notServiceMessage is the diagnostic for a bare label in a record type that names
// no service in scope (design.md#label-shorthand). A name bound as a value gets its
// own wording, because the author wrote a value where a service goes.
func (c *Checker) notServiceMessage(name string) string {
	if _, isValue := c.valueType(name); isValue {
		return "S11: " + name + " is a value, not a service name"
	}
	if c.signatureOf(name) != nil {
		return "S11: " + name + " is a value, not a service name"
	}
	return c.unboundMessage(name, "S11: "+name+" is not a service in scope", c.serviceNamesInScope())
}

func (c *Checker) serviceNamesInScope() []string {
	names := make([]string, 0, len(c.services))
	for name := range c.services {
		names = append(names, name)
	}
	slices.Sort(names)
	return names
}
