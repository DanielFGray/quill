package checker

import (
	"slices"
	"strings"

	"quill/internal/syntax"
	"quill/internal/types"
)

// A value parameter of an alias, `alias Located<tree: Array<Entry>> = { at: Path where
// p -> within(tree, p), ... }`, is a value the alias's predicates name. A use writes a
// value in scope in its slot, `Located<tree>`, and expansion writes that name in place of
// the parameter in every predicate, as a signature-written inline refinement names a
// parameter: tagResultNames and substituteArguments then bind the name at each call
// (design.md#value-parameters).

// valueSlotCheck is what validateType holds while it expands a declared type: the values in
// scope at the point being expanded, and the problems the value slots reported. It is nil
// elsewhere (an export, an inferred type), where an expansion takes a slot's name as it
// stands and the declaring site has already been checked.
type valueSlotCheck struct {
	scopes   []map[string]types.Type
	problems []string
}

// withValueScope runs expand with names in scope as values, when slots are being checked.
func (c *Checker) withValueScope(names []string, typs []types.Type, expand func() types.Type) types.Type {
	if c.state.slotCheck == nil {
		return expand()
	}
	scope := make(map[string]types.Type, len(names))
	for i, name := range names {
		if name != "" && i < len(typs) {
			scope[name] = typs[i]
		}
	}
	c.state.slotCheck.scopes = append(c.state.slotCheck.scopes, scope)
	defer func() { c.state.slotCheck.scopes = c.state.slotCheck.scopes[:len(c.state.slotCheck.scopes)-1] }()
	return expand()
}

// valueArguments reads the argument of each value parameter of an alias use as the name of a
// value, and checks the name against the parameter: it is in scope, and its type is the type
// the parameter declares. It returns the names by parameter. An argument that is no name, or
// names no such value, is a problem of the use and keeps the name it has.
func (c *Checker) valueArguments(alias string, info aliasInfo, args []types.Type) map[string]string {
	var names map[string]string
	for i, param := range info.params {
		if param.Value == nil {
			continue
		}
		if names == nil {
			names = map[string]string{}
		}
		variable, isName := args[i].(types.Var)
		if !isName {
			names[param.Name] = param.Name
			c.slotProblem("alias " + alias + " takes a value in slot " + param.Name + ": write a name in scope there, not " + types.Print(args[i]))
			continue
		}
		name := variable.Name[strings.LastIndexByte(variable.Name, '/')+1:]
		names[param.Name] = name
		c.checkValueSlot(alias, param, name)
	}
	return names
}

// checkValueSlot reports a value argument that is not in scope or has the wrong type.
func (c *Checker) checkValueSlot(alias string, param types.Param, name string) {
	if c.state.slotCheck == nil {
		return
	}
	for i := len(c.state.slotCheck.scopes) - 1; i >= 0; i-- {
		have, ok := c.state.slotCheck.scopes[i][name]
		if !ok {
			continue
		}
		want := c.u.Unqualified(c.expandAliases(param.Value))
		if got := c.u.Unqualified(c.expandAliases(have)); !types.Equal(got, want) {
			c.slotProblem("alias " + alias + " takes " + param.Name + " of type " + types.Print(want) + ", and " + name + " is " + types.Print(got))
		}
		return
	}
	c.slotProblem("alias " + alias + " takes a value in slot " + param.Name + ", and " + name + " is no value in scope here: name a parameter of this signature")
}

func (c *Checker) slotProblem(message string) {
	if c.state.slotCheck != nil {
		c.state.slotCheck.problems = append(c.state.slotCheck.problems, message)
	}
}

// substituteValues writes each value argument's name in place of its parameter in every
// predicate of target. A name the refinement's own binder already uses would be captured, so
// that use is a problem of the alias use.
func (c *Checker) substituteValues(target types.Type, alias string, values map[string]string) types.Type {
	if len(values) == 0 {
		return target
	}
	return types.MapPredicates(target, func(predicate types.PredicateExpr, bound []string) types.PredicateExpr {
		return mapPredNames(predicate, func(name types.PredName) types.PredicateExpr {
			value, isValue := values[name.Name]
			if !isValue || name.ID != 0 || name.Module != "" || slices.Contains(bound, name.Name) {
				return name
			}
			if slices.Contains(bound, value) {
				c.slotProblem("alias " + alias + " binds " + value + " in its own refinement, so " + value + " cannot be the value of " + name.Name + ": rename the parameter")
			}
			name.Name = value
			return name
		})
	})
}

// expandChecked expands the aliases of a declared type and reports the problems its value
// slots found, at span. scope holds values in scope outside any function parameter list.
func (c *Checker) expandChecked(t types.Type, span syntax.Span, scope map[string]types.Type) types.Type {
	previous := c.state.slotCheck
	c.state.slotCheck = &valueSlotCheck{}
	if scope != nil {
		c.state.slotCheck.scopes = append(c.state.slotCheck.scopes, scope)
	}
	expanded := c.expandAliases(t)
	problems := c.state.slotCheck.problems
	c.state.slotCheck = previous
	for _, problem := range problems {
		c.report(span, "type", "S11: "+problem, nil, nil)
	}
	return expanded
}

// aliasValueScope lists the value parameters of an alias with their types.
func aliasValueScope(params []types.Param) map[string]types.Type {
	var scope map[string]types.Type
	for _, param := range params {
		if param.Value != nil {
			if scope == nil {
				scope = map[string]types.Type{}
			}
			scope[param.Name] = param.Value
		}
	}
	return scope
}
