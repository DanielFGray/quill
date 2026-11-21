package checker

import (
	"maps"
	"slices"
	"strconv"

	"quill/internal/syntax"
	"quill/internal/types"
)

// checkBuildStep types `name <- effect` (P17i). The body is an Effect, and name has
// the Effect's value. A build makes one value for name, and every use in that build
// shares it, so the value is monomorphic, as a bind step's name is. A signature for
// name states the value's type (design.md#build-steps).
func (c *Checker) checkBuildStep(d *syntax.BuildStepDecl) Binding {
	c.state.activePredicates = nil
	var value types.Type = c.freshType()
	if own := c.own(d.Name); own != nil && own.signature != nil {
		value = c.expandAliases(own.signature)
	}
	effect := types.EffectOf(types.Record(c.freshRow()), c.freshRow(), value)
	c.state.currentBindingName = d.Name
	e := c.infer(d.Body, nil, effect)
	c.state.currentBindingName = ""
	c.flow(d.Body.Info().Span, d.Name, effect, e.Info().Type, d.Body)
	c.defaultFieldConstraints()
	c.closeEffects(d.Span, d.Name, effect)
	c.solveQualifiers()
	object := c.define(d.Name)
	object.typ = value
	object.scheme = &types.Qualified{Type: value}
	object.monomorphic = true
	return Binding{Name: d.Name, Type: c.u.Resolve(effect), Value: e}
}

// composeBuild puts the module's build into each of its own builders. The build is
// each `name <- effect` and, in a resource module, each value member inference found
// to make module state, such as `cell = Ref.new(0)`, which then runs at build and not
// at load. A module with no member and no `<-` step is no resource module, so such a
// value is a constant of it (design.md#build-steps). Main and each test run the build
// before their body, so the `<-` steps' requirements and errors are theirs: a step's
// error is main's to handle (S4) and enters a test's E, and a step's needs join each
// builder's R (design.md#build-failure, design.md#memoized-defaults).
func (c *Checker) composeBuild(program *Program, file *syntax.File) {
	declarations := file.Declarations[len(c.core):]
	steps := map[string]bool{}
	for _, step := range program.BuildSteps {
		steps[step.Name] = true
	}
	if len(steps) > 0 || c.exportsMember(file) {
		maps.Copy(steps, c.state.members.buildSteps)
	}
	if len(steps) == 0 {
		return
	}
	reaches := reaching(declarations, steps)
	for _, binding := range program.Bindings {
		if reaches[binding.Name] {
			program.Built = append(program.Built, binding.Name)
		}
	}
	for _, step := range program.BuildSteps {
		program.Built = append(program.Built, step.Name)
	}
	var needs, errors []types.Type
	span := syntax.Span{}
	for _, step := range program.BuildSteps {
		if r, e, _, ok := c.effectRows(step.Type); ok {
			needs = append(needs, r)
			errors = append(errors, e)
			span = step.Value.Info().Span
		}
	}
	built := func(t types.Type) types.Type {
		r, e, a, ok := c.effectRows(t)
		if !ok {
			return t
		}
		composed := types.EffectOf(types.Record(c.composeRows(span, append(append([]types.Type{}, needs...), r))), c.composeRows(span, append(append([]types.Type{}, errors...), e)), a)
		c.closeEffects(span, "build", composed)
		return c.u.Resolve(composed)
	}
	build := types.EffectOf(types.Record(c.composeRows(span, needs)), c.composeRows(span, errors), types.Unit)
	c.closeEffects(span, "build", build)
	program.Build = c.u.Resolve(build)
	if program.Main != nil {
		program.Main.Type = c.u.Resolve(built(program.Main.Type))
	}
	for i := range program.Tests {
		program.Tests[i].Type = c.u.Resolve(built(program.Tests[i].Type))
	}
}

// exportsMember reports whether the file exports a member, which makes it a resource
// module (design.md#module-members).
func (c *Checker) exportsMember(file *syntax.File) bool {
	for name := range publicNames(file) {
		if c.state.members.members[name] {
			return true
		}
	}
	return false
}

// refuseCallsWithoutDefault reports S33 where the module's own main or test reaches
// a member with no default, directly or through a value of the module that does.
// The module's own builders build its default, and such a module has none: only a
// provide or the host supplies those members (design.md#bodiless-member).
func (c *Checker) refuseCallsWithoutDefault(declarations []syntax.Decl) {
	reaches := reaching(declarations, c.state.members.bodiless)
	if len(reaches) == 0 {
		return
	}
	for _, declaration := range declarations {
		var body syntax.Expr
		var span syntax.Span
		switch d := declaration.(type) {
		case *syntax.MainDecl:
			body, span = d.Body, d.Span
		case *syntax.TestDecl:
			body, span = d.Body, d.Span
		default:
			continue
		}
		for _, ref := range references(body, nil) {
			if reaches[ref.name] {
				c.report(span, ref.name, "S33: "+ref.name+" reaches a member with no default, and this module's own main and tests build its default, which it does not have; call it from another module, under a provide that supplies the members", nil, nil)
				break
			}
		}
	}
}

// reaching is seed and every top-level value of the module other than main that
// references a name in the result, directly or through another such value.
func reaching(declarations []syntax.Decl, seed map[string]bool) map[string]bool {
	reaches := maps.Clone(seed)
	for changed := true; changed; {
		changed = false
		for _, declaration := range declarations {
			name, body, ok := valueDeclName(declaration)
			if !ok || name == "main" || reaches[name] {
				continue
			}
			for _, ref := range references(body, nil) {
				if reaches[ref.name] {
					reaches[name] = true
					changed = true
					break
				}
			}
		}
	}
	return reaches
}

// defaultBuildErrors is the error row of the defaults main builds. A build's error
// belongs to its builder (design.md#build-failure).
func (c *Checker) defaultBuildErrors(span syntax.Span, requirements []string, layers []Layer) types.Type {
	var rows []types.Type
	for _, layer := range DefaultsBuilt(requirements, layers) {
		if _, errors, _, ok := c.effectRows(layer.Type); ok {
			rows = append(rows, errors)
		}
	}
	if len(rows) == 0 {
		return types.RowEmpty{}
	}
	composed := types.EffectOf(types.Record(types.RowEmpty{}), c.composeRows(span, rows), types.Unit)
	c.closeEffects(span, "default", composed)
	_, errors, _, _ := c.effectRows(composed)
	return c.u.Resolve(errors)
}

// DefaultsBuilt is the default layers, of layers, that a builder whose R holds
// requirements builds: each default of a label in requirements, and each default that
// the build of one needs in turn. They keep the order of layers, which is dependency
// order (design.md#memoized-defaults).
func DefaultsBuilt(requirements []string, layers []Layer) []Layer {
	providers := map[string]string{}
	for _, layer := range layers {
		for _, provided := range layer.Provides {
			providers[provided.Label] = layer.Name
		}
	}
	built := map[string]bool{}
	for pending := slices.Clone(requirements); len(pending) > 0; pending = pending[1:] {
		name, defaulted := providers[pending[0]]
		if !defaulted || built[name] {
			continue
		}
		built[name] = true
		for _, layer := range layers {
			if layer.Name == name {
				pending = append(pending, labelsOf(layer.Needs)...)
			}
		}
	}
	var out []Layer
	for _, layer := range layers {
		if built[layer.Name] {
			out = append(out, layer)
		}
	}
	return out
}

// refuseHostDefaultsInTests reports S24 for each label left in a test's R that the
// test cannot build. A test runs with no host and grants no module, so it builds a
// fresh default only for a label whose default reaches no host; a provide supplies
// any other (grammar.md S24, design.md#test-is-an-effect).
func (c *Checker) refuseHostDefaultsInTests(tests []Test) {
	for _, test := range tests {
		r, _, _, ok := c.effectRows(test.Type)
		if !ok {
			continue
		}
		for extend, ok := c.u.Resolve(r).(types.RowExtend); ok; extend, ok = extend.Tail().(types.RowExtend) {
			if service := c.services[extend.Label]; service.defaultLayer != "" && service.hostFree {
				continue
			}
			c.report(test.Span, test.Name, "S24: test "+strconv.Quote(test.Name)+" needs "+c.labelName(extend.Label)+", and a test runs with no host, so it builds only a default that reaches no host; supply it with provide", nil, nil)
		}
	}
}

// labelName is a label as a diagnostic names it: a service by its name, a module by
// the name this file prints it under.
func (c *Checker) labelName(label string) string {
	if name, isModule := c.scope.moduleNames.Module(label); isModule {
		return name
	}
	return label
}
