package checker

import (
	"quill/internal/syntax"
	"quill/internal/types"
	"sort"
	"strings"
)

// Diagnostics enumerate matches without improving the caller's unknown operands.
// Choosing one while inferring a generic function would amount to defaulting.
func (c *Checker) constraintDiagnostic(reason string, predicate types.Predicate) string {
	predicate = resolvePredicate(c.u.Resolve, predicate)
	protocol := c.protocols[predicateID(predicate)].declaration
	unknown := false
	for _, index := range determiningParameters(protocol) {
		unknown = unknown || len(typeVariableNames(predicate.Args[index])) > 0
	}
	if !unknown {
		return "protocol: " + reason + " " + c.constraintDisplay(predicate)
	}
	instances := map[ImplementationKey]implementationInfo{}
	for key, info := range c.externalImplementations {
		instances[key] = info
	}
	for key, info := range c.implementations {
		instances[key] = info
	}
	var candidates []string
	for key, instance := range instances {
		if key.Protocol != predicateID(predicate) {
			continue
		}
		u := types.New(types.Checked)
		pattern := u.Instantiate(types.Function(instance.args, types.Unit)).(types.Func)
		wanted := u.Instantiate(types.Function(predicate.Args, types.Unit)).(types.Func)
		if u.UnifyTypes(pattern.Parameters(), wanted.Parameters()) == nil {
			candidates = append(candidates, predicate.Protocol+"<"+instance.head+">")
		}
	}
	if len(candidates) < 2 {
		return "protocol: " + reason + " " + c.constraintDisplay(predicate)
	}
	sort.Strings(candidates)
	return "protocol: ambiguous " + c.constraintDisplay(predicate) + "; candidates " + strings.Join(candidates, ", ") + "; annotate operand types"
}

func (c *Checker) operatorConstraintKey(predicate types.Predicate) string {
	parts := make([]string, len(predicate.Args))
	for i, argument := range predicate.Args {
		argument = c.u.Resolve(argument)
		parts[i] = types.PrintHoles(argument)
		if i == 2 {
			if _, variable := argument.(types.Var); variable {
				parts[i] = "out"
			}
		}
	}
	return predicate.Protocol + "<" + strings.Join(parts, ", ") + ">"
}

// Equal determining arguments imply equal outputs even before an instance is
// selected. This also merges repeated uses in a generic function's dictionary.
func (c *Checker) improvePredicates(predicates []types.Predicate, span syntax.Span) {
	for i, left := range predicates {
		protocol := c.protocols[predicateID(left)].declaration
		if protocol == nil || len(left.Args) != len(protocol.Params) {
			continue
		}
		for _, right := range predicates[i+1:] {
			if predicateID(left) != predicateID(right) || len(right.Args) != len(left.Args) {
				continue
			}
			for _, dependency := range protocol.Fundeps {
				equal := true
				var outputsLeft, outputsRight []types.Type
				for index, parameter := range protocol.Params {
					for _, name := range dependency.Determining {
						if parameter.Name == name {
							equal = equal && types.Equal(c.u.Resolve(left.Args[index]), c.u.Resolve(right.Args[index]))
						}
					}
					for _, name := range dependency.Determined {
						if parameter.Name == name {
							outputsLeft = append(outputsLeft, left.Args[index])
							outputsRight = append(outputsRight, right.Args[index])
						}
					}
				}
				if equal {
					if err := c.u.UnifyTypes(outputsLeft, outputsRight); err != nil {
						c.reportUnify(span, left.Protocol, "protocol: conflicting determined types for "+c.constraintDisplay(left)+": "+err.Error(), nil, nil, err)
					}
				}
			}
		}
	}
}

// Each dependency must hold independently, even when a protocol has more than
// one dependency and the complete lookup tuples differ.
func fundepConflict(protocol *syntax.ProtocolDecl, left, right implementationInfo) bool {
	if protocol == nil || len(left.args) != len(protocol.Params) || len(right.args) != len(protocol.Params) {
		return false
	}
	for _, dependency := range protocol.Fundeps {
		u := types.New(types.Checked)
		l := u.Instantiate(types.Function(left.args, types.Unit)).(types.Func).Parameters()
		r := u.Instantiate(types.Function(right.args, types.Unit)).(types.Func).Parameters()
		var lp, rp, lo, ro []types.Type
		for i, parameter := range protocol.Params {
			for _, name := range dependency.Determining {
				if parameter.Name == name {
					lp = append(lp, l[i])
					rp = append(rp, r[i])
				}
			}
			for _, name := range dependency.Determined {
				if parameter.Name == name {
					lo = append(lo, l[i])
					ro = append(ro, r[i])
				}
			}
		}
		if u.UnifyTypes(lp, rp) == nil {
			for i := range lo {
				if !types.Equal(u.Resolve(lo[i]), u.Resolve(ro[i])) {
					return true
				}
			}
		}
	}
	return false
}

func implementationConflict(protocol *syntax.ProtocolDecl, prior, next implementationInfo) string {
	if fundepConflict(protocol, prior, next) {
		return "protocol: functional dependency conflict for " + next.key.Protocol.Name + "<" + next.head + ">"
	}
	if prior.key == next.key {
		return "protocol: duplicate implementation for " + prior.head
	}
	return ""
}

// determiningParameters excludes outputs from lookup. Parameters with no
// incoming dependency remain part of the key, including ordinary unary classes.
func determiningParameters(protocol *syntax.ProtocolDecl) []int {
	if protocol == nil {
		return nil
	}
	determined := map[string]bool{}
	determining := map[string]bool{}
	for _, dependency := range protocol.Fundeps {
		for _, name := range dependency.Determining {
			determining[name] = true
		}
		for _, name := range dependency.Determined {
			determined[name] = true
		}
	}
	var indices []int
	for i, parameter := range protocol.Params {
		if determining[parameter.Name] || !determined[parameter.Name] {
			indices = append(indices, i)
		}
	}
	return indices
}

func implementationArgumentValid(argument types.Type) bool {
	switch argument := argument.(type) {
	case types.Var, types.RowVar, types.Primitive:
		return true
	case types.RecordType:
		_, variable := headVariable(argument)
		return variable
	case types.Apply:
		for _, child := range argument.Args {
			if !implementationArgumentValid(child) {
				return false
			}
		}
		return true
	case types.Slotted:
		// A named refined type is a valid implementation argument.
		if _, refinedBase, nominal := types.NamedOuter(argument); nominal {
			return implementationArgumentValid(refinedBase)
		}
		return false
	case types.Func:
		for _, child := range argument.Parameters() {
			if !implementationArgumentValid(child) {
				return false
			}
		}
		return implementationArgumentValid(argument.Result())
	default:
		return false
	}
}

func (c *Checker) validateFundeps(protocol *syntax.ProtocolDecl) {
	parameters := map[string]bool{}
	for _, parameter := range protocol.Params {
		parameters[parameter.Name] = true
	}
	for _, dependency := range protocol.Fundeps {
		seen := map[string]bool{}
		for _, name := range append(append([]string(nil), dependency.Determining...), dependency.Determined...) {
			if !parameters[name] {
				c.report(dependency.Span, protocol.Name, "protocol: dependency names unknown parameter "+name, nil, nil)
			}
			if seen[name] {
				c.report(dependency.Span, protocol.Name, "protocol: dependency repeats parameter "+name, nil, nil)
			}
			seen[name] = true
		}
	}
}

func (c *Checker) validateFundepCoverage(protocol *syntax.ProtocolDecl, implementation *syntax.ImplementDecl) bool {
	valid := true
	for _, dependency := range protocol.Fundeps {
		known := map[string]bool{}
		for i, parameter := range protocol.Params {
			for _, name := range dependency.Determining {
				if parameter.Name == name {
					for _, variable := range typeVariableNames(implementation.Args[i]) {
						known[variable] = true
					}
				}
			}
		}
		for i, parameter := range protocol.Params {
			for _, name := range dependency.Determined {
				if parameter.Name != name {
					continue
				}
				for _, variable := range typeVariableNames(implementation.Args[i]) {
					if !known[variable] {
						c.report(implementation.Span, implementation.Protocol, "protocol: determined output variable must occur in determining operands", nil, nil)
						valid = false
					}
				}
			}
		}
	}
	return valid
}

// A dependency can determine an argument that another dependency uses as input.
// Ground inputs let us project each matching instance's output without choosing
// any unknown operand. All matching projections must agree before improvement.
func (c *Checker) improveDependencyInstances(predicate types.Predicate, protocol *syntax.ProtocolDecl) bool {
	for _, dependency := range protocol.Fundeps {
		var inputs, outputs []int
		ready := true
		for i, parameter := range protocol.Params {
			for _, name := range dependency.Determining {
				if parameter.Name == name {
					inputs = append(inputs, i)
					ready = ready && len(typeVariableNames(c.u.Resolve(predicate.Args[i]))) == 0
				}
			}
			for _, name := range dependency.Determined {
				if parameter.Name == name {
					outputs = append(outputs, i)
				}
			}
		}
		if !ready {
			continue
		}
		instances := map[ImplementationKey]implementationInfo{}
		for key, instance := range c.externalImplementations {
			instances[key] = instance
		}
		for key, instance := range c.implementations {
			instances[key] = instance
		}
		var projection []types.Type
		agree := true
		for key, instance := range instances {
			if key.Protocol != predicateID(predicate) {
				continue
			}
			replacements := map[string]types.Type{}
			matches := true
			for _, i := range inputs {
				matches = matches && matchGroundInstance(instance.args[i], c.u.Resolve(predicate.Args[i]), replacements)
			}
			if !matches {
				continue
			}
			selected := make([]types.Type, len(outputs))
			for i, index := range outputs {
				selected[i] = c.u.Substitute(instance.args[index], replacements)
			}
			if projection == nil {
				projection = selected
				continue
			}
			for i := range projection {
				agree = agree && types.Equal(projection[i], selected[i])
			}
		}
		if projection == nil || !agree {
			continue
		}
		actual := make([]types.Type, len(outputs))
		changed := false
		for i, index := range outputs {
			actual[i] = c.u.Resolve(predicate.Args[index])
			changed = changed || !types.Equal(actual[i], projection[i])
		}
		if changed && c.u.UnifyTypes(actual, projection) == nil {
			return true
		}
	}
	return false
}

func matchGroundInstance(pattern, actual types.Type, replacements map[string]types.Type) bool {
	switch pattern := pattern.(type) {
	case types.Var:
		if prior, found := replacements[pattern.Name]; found {
			return types.Equal(prior, actual)
		}
		replacements[pattern.Name] = actual
		return true
	case types.Apply:
		value, ok := actual.(types.Apply)
		if !ok || constructorID(pattern.Con) != constructorID(value.Con) || len(pattern.Args) != len(value.Args) {
			return false
		}
		for i, arg := range pattern.Args {
			if !matchGroundInstance(arg, value.Args[i], replacements) {
				return false
			}
		}
		return true
	case types.Func:
		value, ok := actual.(types.Func)
		if !ok || len(pattern.Parameters()) != len(value.Parameters()) {
			return false
		}
		for i, arg := range pattern.Parameters() {
			if !matchGroundInstance(arg, value.Parameters()[i], replacements) {
				return false
			}
		}
		return matchGroundInstance(pattern.Result(), value.Result(), replacements)
	default:
		return types.Equal(pattern, actual)
	}
}
