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
	// A written type cannot say Host, so a step whose Effect gives a Host value would
	// drop the mark at its signature (design.md#foreign-host-type).
	if _, _, a, ok := types.EffectParts(c.u.Resolve(e.Info().Type)); ok && types.ContainsHost(a) {
		value = types.CarryHost(c.u.Resolve(value), a)
	}
	object := c.define(d.Name)
	object.typ = value
	object.scheme = &types.Qualified{Type: value}
	object.monomorphic = true
	return Binding{Name: d.Name, Type: c.u.Resolve(effect), Value: e}
}

// composeBuild puts the module's build into each of its own builders. The build is
// each `name <- effect` (design.md#build-steps). Main and each test run the build
// before their body, so the `<-` steps' requirements and errors are theirs: a step's
// error is main's to handle (S4) and enters a test's E, and a step's needs join each
// builder's R (design.md#build-failure, design.md#memoized-defaults).
func (c *Checker) composeBuild(program *Program, file *syntax.File) {
	declarations := file.Declarations[len(c.core):]
	steps := map[string]bool{}
	for _, step := range program.BuildSteps {
		steps[step.Name] = true
	}
	if len(steps) == 0 {
		return
	}
	reaches := reaching(declarations, steps)
	for _, binding := range program.Bindings {
		// A value over the label reads the members it names through the label, not
		// from the build, so it stays a value of the module.
		if reaches[binding.Name] && !c.state.members.overLabel[binding.Name] {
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

// settleRuns settles how each run of the module reads it: main, each test, and each
// entry a runner runs by name (Program.Entries).
//
// It takes the module's own label out of the R of main and of each test, and marks
// each one it took it from. A value over the label reads the module's own members
// through it, and a module's own builders build its default, so they supply the label
// with the members of that same build as they are. A label a member reads is already
// in the R of the value over the label (design.md#build-captures). A module with a
// bodiless member has no default, so its label stays for a provide or the host
// (design.md#over-label).
//
// An entry other than main keeps its binding's type, which importers and tools read,
// and records only the labels its run reads. Its R is read, never unified: a value
// whose R is still a variable needs nothing.
func (c *Checker) settleRuns(program *Program) {
	supplies := len(c.state.members.bodiless) == 0 && len(c.state.members.overLabel) > 0
	own := func(typ types.Type) (types.Type, bool) {
		if !supplies {
			return typ, false
		}
		return c.ownLabelSupplied(typ)
	}
	if program.Main != nil {
		var mainOwn bool
		program.Main.Type, mainOwn = own(program.Main.Type)
		program.Entries = append(program.Entries, Entry{Name: "main", Requirements: RequirementLabels(c.u.Resolve(program.Main.Type)), SuppliesOwnLabel: mainOwn})
	}
	for i := range program.Tests {
		program.Tests[i].Type, program.Tests[i].SuppliesOwnLabel = own(program.Tests[i].Type)
	}
	built := map[string]bool{}
	for _, name := range program.Built {
		built[name] = true
	}
	for _, binding := range program.Bindings {
		if binding.Imported || len(binding.Dictionaries) > 0 {
			continue
		}
		requirements, _, _, isEffect := types.EffectParts(c.u.Resolve(binding.Type))
		if !isEffect {
			continue
		}
		entry := Entry{Name: binding.Name}
		typ := binding.Type
		if _, open := requirements.(types.Var); !open {
			typ, entry.SuppliesOwnLabel = own(typ)
		}
		entry.Requirements = RequirementLabels(c.u.Resolve(typ))
		// A run that builds the module runs every build step first.
		if (built[binding.Name] || entry.SuppliesOwnLabel) && program.Build != nil {
			entry.Requirements = append(entry.Requirements, RequirementLabels(program.Build)...)
		}
		program.Entries = append(program.Entries, entry)
	}
}

// RequirementLabels is the labels in the R of the Effect typ, a resolved type. An open
// tail adds none.
func RequirementLabels(typ types.Type) []string {
	requirements, _, _, _ := types.EffectParts(typ)
	var labels []string
	if record, ok := requirements.(types.RecordType); ok {
		for extend, ok := record.Row().(types.RowExtend); ok; extend, ok = extend.Tail().(types.RowExtend) {
			labels = append(labels, extend.Label)
		}
	}
	return labels
}

// ownLabelSupplied is typ, an Effect, with this module's label taken out of its R, and
// whether R held the label.
func (c *Checker) ownLabelSupplied(typ types.Type) (types.Type, bool) {
	r, e, a, ok := c.effectRows(typ)
	if !ok {
		return typ, false
	}
	var entries []types.Entry
	held := false
	row := c.u.Resolve(r)
	for extend, ok := row.(types.RowExtend); ok; extend, ok = row.(types.RowExtend) {
		if extend.Label == c.file {
			held = true
		} else {
			entries = append(entries, types.Entry{Label: extend.Label, Type: extend.Value(), Variance: extend.Variance})
		}
		row = c.u.Resolve(extend.Tail())
	}
	if !held {
		return typ, false
	}
	return c.u.Resolve(types.EffectOf(types.Record(rowWithTail(entries, row)), e, a)), true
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

// refuseBuildOverLabel reports S36 for each build step that reads a value over the
// module's own label. Such a value reads the members through the label, and the
// build is what makes the label, so the step would read a label that does not exist
// yet. A build step calls the members directly (design.md#module-members).
func (c *Checker) refuseBuildOverLabel(declarations []syntax.Decl) {
	for _, declaration := range declarations {
		step, ok := declaration.(*syntax.BuildStepDecl)
		if !ok {
			continue
		}
		for _, ref := range references(step.Body, nil) {
			if c.state.members.overLabel[ref.name] {
				c.report(step.Span, step.Name, "S36: build step "+step.Name+" reads "+ref.name+", which calls this module's own members through its label, and the build makes that label; call the members directly", nil, nil)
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
// any other (grammar.md S24, design.md#test-is-an-effect). A label this module's own
// build reads is read before any test runs, so no provide in a test reaches it.
func (c *Checker) refuseHostDefaultsInTests(program *Program) {
	var built []string
	if program.Build != nil {
		built = RequirementLabels(program.Build)
	}
	for _, test := range program.Tests {
		r, _, _, ok := c.effectRows(test.Type)
		if !ok {
			continue
		}
		for extend, ok := c.u.Resolve(r).(types.RowExtend); ok; extend, ok = extend.Tail().(types.RowExtend) {
			if service := c.services[extend.Label]; service.defaultLayer != "" && service.hostFree {
				continue
			}
			supply := "supply it with provide"
			if slices.Contains(built, extend.Label) {
				supply = "this module's build reads it before the test runs, so no provide in the test reaches it; read it where the call runs, or test the module from a file that imports it and provides it"
			}
			c.report(test.Span, test.Name, "S24: test "+strconv.Quote(test.Name)+" needs "+c.labelName(extend.Label)+", and a test runs with no host, so it builds only a default that reaches no host; "+supply, nil, nil)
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
