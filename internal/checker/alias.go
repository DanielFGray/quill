// An alias is a name for a type: `alias Name<params> = Type` (design.md#type-aliases). The checker
// expands every application away, so unification, kinds and emission never see
// the alias. Validation keeps names visible where they were written.
package checker

import (
	"strings"

	"quill/internal/syntax"
	"quill/internal/types"
)

// expandAliases replaces every alias application in t by what the alias stands
// for. A cycle is already reported, and expansion stops at an alias that takes
// part in one, so the type it returns is the one as written.
func (c *Checker) expandAliases(t types.Type) types.Type {
	return types.NormalizeRowVariables(c.expand(t, map[string]bool{}))
}

// collectAlias records an alias before checking uses, including uses that appear earlier.
func (c *Checker) collectAlias(d *syntax.AliasDecl) {
	c.declare(d.Name, d.Span)
	c.typeParams[d.Name] = d.Params
	c.aliases[d.Name] = aliasInfo{
		params: d.Params,
		target: c.aliasTarget(d),
		rows:   aliasRowParams(d.Target, d.Params),
		span:   d.Span,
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
// site can otherwise bind.
type aliasInfo struct {
	params []types.Param
	target types.Type
	// rows names parameters the target uses as row tails.
	rows   map[string]bool
	span   syntax.Span
	cyclic bool
}

// aliasTarget makes the declaration's parameters rigid until an application
// substitutes its own arguments.
func (c *Checker) aliasTarget(d *syntax.AliasDecl) types.Type {
	var rigid func(types.Type) types.Type
	rigid = func(t types.Type) types.Type {
		for _, param := range d.Params {
			if isParameter(t, param.Name) {
				return aliasVariable(t, "rigid/alias/"+d.Name+"/"+param.Name)
			}
		}
		return rebuild(t, rigid)
	}
	return rigid(d.Target)
}

// aliasRowParams marks parameters used as row tails by the alias target.
func aliasRowParams(target types.Type, params []types.Param) map[string]bool {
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
		if x, ok := t.(types.Apply); ok {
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
		return rebuild(t, func(child types.Type) types.Type { return c.expand(child, expanding) })
	}
	if ref, isRefined := c.refinements[x.Con.Name]; isRefined {
		return types.Refined{Name: x.Con.Name, Base: c.expand(ref.base, expanding)}
	}
	info, isAlias := c.aliases[x.Con.Name]
	if !isAlias || len(x.Args) != len(info.params) {
		typ := rebuild(t, func(child types.Type) types.Type { return c.expand(child, expanding) })
		if applied, ok := typ.(types.Apply); ok {
			if params, declared := c.typeParams[applied.Con.Name]; declared {
				applied.Con = types.NewCon(applied.Con.Name, params...)
			}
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
		replacements["rigid/alias/"+x.Con.Name+"/"+param.Name] = args[i]
	}
	nested := make(map[string]bool, len(expanding)+1)
	for name := range expanding {
		nested[name] = true
	}
	nested[x.Con.Name] = true
	return c.expand(types.Substitute(info.target, replacements), nested)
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
func aliasVariable(t types.Type, name string) types.Type {
	switch x := t.(type) {
	case types.Var:
		return types.Var{Name: name, Level: -1}
	case types.RowVar:
		return types.RowVar{Name: name, Level: -1, Lacks: x.Lacks}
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
func rebuild(t types.Type, with func(types.Type) types.Type) types.Type {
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
	case types.RowExtend:
		return types.Member(x.Label, with(x.Value()), with(x.Tail()))
	case types.RowCase:
		return types.Case(x.Label, with(x.Value()), with(x.Tail()))
	case types.Refined:
		return types.Refined{Name: x.Name, Base: with(x.Base)}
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
