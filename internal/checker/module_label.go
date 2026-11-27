package checker

import (
	"slices"
	"strconv"
	"strings"
	"unicode"

	"quill/internal/modulepath"
	"quill/internal/syntax"
	"quill/internal/types"
)

// moduleLayerName is the declaration name of a resource module's default layer: its
// build, which gives the record of its members keyed by the module
// (design.md#memoized-defaults). `$` cannot start a Quill name, so no source
// declaration has it.
const moduleLayerName = "$layer"

// moduleLayerField is the name `Ns.layer` gives a resource module's default layer, as
// Effect gives a service a static `layer` field. No module may export a value of that
// name (grammar.md S37).
const moduleLayerField = "layer"

// moduleLabel is what a resource module gives the files that import it: the surface
// its label stands for, and the type of its default layer, or nil when a member has
// no value and so the module has no default (design.md#module-label).
type moduleLabel struct {
	surface types.Type
	layer   types.Type
	// hostFree holds when the default reaches no host (serviceInfo.hostFree).
	hostFree bool
}

// labelOfModule is the label this module gives its importers, or nil when it is not
// a resource module. The surface holds each exported member with its own type; a pure
// export stays a direct call and is not in it. The default layer runs the module's
// build and gives the members as they are, so its R is the build's R: a label a
// member reads is read when the member runs, and stays in the member's R
// (design.md#build-captures).
func (c *Checker) labelOfModule(file *syntax.File, program *Program) *moduleLabel {
	surface, members := c.moduleSurface(file, program.Bindings)
	if surface == nil {
		return nil
	}
	byLabel := func(a, b types.Entry) int { return strings.Compare(a.Label, b.Label) }
	label := &moduleLabel{surface: surface}
	if len(c.state.members.bodiless) > 0 {
		return label
	}
	errors := types.Type(types.RowEmpty{})
	needs := map[string]types.Type{}
	if program.Build != nil {
		var row types.Type
		row, errors, _, _ = c.effectRows(program.Build)
		for extend, ok := row.(types.RowExtend); ok; extend, ok = extend.Tail().(types.RowExtend) {
			needs[extend.Label] = extend.Value()
		}
	}
	var needed []types.Entry
	for label, typ := range needs {
		needed = append(needed, types.Entry{Label: label, Type: typ})
	}
	slices.SortFunc(needed, byLabel)
	label.layer = types.LayerOf(closedRecord(needed), errors, label.surface)
	label.hostFree = c.reachesNoHost(file.Declarations, needed)
	slices.SortFunc(members, byLabel)
	program.LayerMembers = members
	return label
}

// moduleSurface is the record surface of the module's label, or nil when the module
// has no member: each exported member of bindings, and each member with no body, with
// its own type. members holds the members that have a body.
func (c *Checker) moduleSurface(file *syntax.File, bindings []Binding) (surface types.Type, members []types.Entry) {
	public := publicNames(file)
	var entries []types.Entry
	for _, binding := range bindings {
		if public[binding.Name] && c.state.members.members[binding.Name] {
			member := types.Entry{Label: binding.Name, Type: c.u.Resolve(binding.Type)}
			members = append(members, member)
			entries = append(entries, member)
		}
	}
	for name := range c.state.members.bodiless {
		if typ, ok := c.valueType(name); ok {
			entries = append(entries, types.Entry{Label: name, Type: c.u.Resolve(typ)})
		}
	}
	if len(entries) == 0 {
		return nil, nil
	}
	slices.SortFunc(entries, func(a, b types.Entry) int { return strings.Compare(a.Label, b.Label) })
	return closedRecord(entries), members
}

// closedRecord is the closed record of entries, in their order.
func closedRecord(entries []types.Entry) types.Type {
	var row types.Type = types.RowEmpty{}
	for i := len(entries) - 1; i >= 0; i-- {
		row = types.Member(entries[i].Label, entries[i].Type, row)
	}
	return types.Record(row)
}

// importModuleLabel makes the label of the resource module at target known to this
// file, keyed by target, as a service is keyed by its name. Its default layer is
// bound under a name no source can write, so a builder can build it
// (design.md#module-label, design.md#memoized-defaults).
func (c *Checker) importModuleLabel(target string, label *moduleLabel, span syntax.Span) {
	if label == nil {
		return
	}
	service := serviceInfo{typ: label.surface, span: span, hostFree: label.hostFree}
	if label.layer != nil {
		service.defaultLayer = moduleLayerName + "@" + target
		id := DeclarationID{Module: target, Name: moduleLayerName}
		c.scope.bind(service.defaultLayer, id)
		c.objectFor(id).typ = label.layer
	}
	c.services[target] = service
}

// importOwnLabel makes this module's own label and default layer known to its tests,
// as importModuleLabel makes them known to an importer. The layer's type is a copy
// with variables of its own, as an importer's is, so a provide of the layer does not
// bind the variables of the members' own types.
func (c *Checker) importOwnLabel(label *moduleLabel) {
	if label != nil && label.layer != nil {
		copied := *label
		copied.layer = c.u.Instantiate(label.layer)
		label = &copied
	}
	c.importModuleLabel(c.file, label, syntax.Span{})
}

// memberRead is a use of a member of another resource module: a read of that
// module's label, as `console.log` reads a service, so the label enters the R of
// the caller (design.md#module-label). A value over the module's own label and a
// test read its own members the same way; every other value of the module calls them
// directly. A pure export of the module is not in its surface and stays a direct
// call. A test reaches no private member and no build step (S38).
func (c *Checker) memberRead(span syntax.Span, declaration DeclarationID) (Expr, bool) {
	read, isMember := c.labelRead(span, declaration)
	if !isMember && c.state.typingTest && declaration.Module == c.file {
		c.refusePrivateInTest(span, declaration.Name)
	}
	return read, isMember
}

// labelRead is the read of declaration through its module's label, when the label's
// surface holds it.
func (c *Checker) labelRead(span syntax.Span, declaration DeclarationID) (Expr, bool) {
	if declaration.Module == coreModule || (declaration.Module == c.file && !c.state.typingOverLabel) {
		return nil, false
	}
	service, ok := c.services[declaration.Module]
	if !ok {
		return nil, false
	}
	surface := c.declaredSurface(declaration.Module, service)
	methods, _ := serviceSurface(surface)
	for _, method := range methods {
		if method.Label == declaration.Name {
			typ := c.serviceMethodType(declaration.Module, surface, method.Type)
			return &Select{ExprInfo: ExprInfo{Span: span, Type: typ}, Field: declaration.Name, ServiceLabel: declaration.Module}, true
		}
	}
	return nil, false
}

// refusePrivateInTest reports S38 when name, which a test of this module reads, is a
// build step or a private member. A test reads its module as an importer
// does, through the label, and the label holds the pub members alone
// (design.md#test-is-an-effect).
func (c *Checker) refusePrivateInTest(span syntax.Span, name string) {
	switch {
	case c.state.members.buildSteps[name]:
		c.report(span, name, "S38: a test reads its own module as an importer does, through its pub members, and "+name+" is a build step, which only the module's build and members read; test what a pub member gives from it", nil, nil)
	case c.state.members.members[name]:
		c.report(span, name, "S38: a test reads its own module as an importer does, through its pub members, and "+name+" is a private member; make it pub, or test it through a pub member that calls it", nil, nil)
	}
}

// moduleKey is the identity a module label written as label is keyed by: the
// module of the namespace label names. A written label is a namespace name, and a
// record field is always lower case, so a capital label can only mean a module.
func (c *Checker) moduleKey(label string) (string, bool) {
	if label == "" || !unicode.IsUpper(rune(label[0])) {
		return "", false
	}
	if label == syntax.SelfName {
		return c.file, true
	}
	ns, ok := c.scope.namespaces[label]
	if !ok {
		return "", false
	}
	return ns.module, true
}

// keyModuleLabels re-keys each module label that the parser keyed by its namespace
// name, and the lacks-set of a tail beside it, so two files that import one module
// under two names write one label. The placeholder value becomes the module's
// surface. It returns false when t holds no written module label.
func (c *Checker) keyModuleLabels(t types.Type, expand func(types.Type) types.Type) (types.Type, bool) {
	switch x := t.(type) {
	case types.RowExtend:
		key, ok := c.moduleKey(x.Label)
		if !ok {
			return nil, false
		}
		return types.Member(key, expand(x.Value()), expand(x.Tail())), true
	case types.RowVar:
		lacks := slices.Clone(x.Lacks)
		changed := false
		for i, label := range lacks {
			if key, ok := c.moduleKey(label); ok {
				lacks[i] = key
				changed = true
			}
		}
		if !changed {
			return nil, false
		}
		slices.Sort(lacks)
		x.Lacks = slices.Compact(lacks)
		return x, true
	}
	return nil, false
}

// moduleMembers is the surface of the module that placeholder writes, a namespace in a
// type (design.md#layer-type). Self stays the placeholder until resolveSelf swaps in the
// module's own surface, and a namespace of a module with no label stays it too, for
// unknownModuleLabel to report.
func (c *Checker) moduleMembers(placeholder types.Apply) types.Type {
	key, ok := c.moduleKey(placeholder.Con.Name)
	if !ok {
		return placeholder
	}
	if service, imported := c.services[key]; imported {
		return c.declaredSurface(key, service)
	}
	return placeholder
}

// namespaceType is the members of the resource module that x, a bare name in a type,
// names by its namespace (design.md#layer-type). A type of that name wins, because a
// namespace may share its name with a type (design.md#namespace-shares-type-name), and
// the namespace of a module with no label is no type (namespaceMessage).
func (c *Checker) namespaceType(x types.Apply) (types.Type, bool) {
	if x.Con.Module != "" || len(x.Args) > 0 {
		return nil, false
	}
	if _, isType := c.scope.lookup(x.Con.Name); isType {
		return nil, false
	}
	ns, ok := c.scope.namespaces[x.Con.Name]
	if !ok {
		return nil, false
	}
	service, resource := c.services[ns.module]
	if !resource {
		return nil, false
	}
	return c.declaredSurface(ns.module, service), true
}

// unknownModuleLabel is the S15 report for a module label that entry writes but no
// namespace of this file makes a label: a capital label that is no namespace, or the
// namespace of a module with no members, whose label stays the parser's placeholder.
// keyModuleLabels has re-keyed every other module label to a path.
func (c *Checker) unknownModuleLabel(entry types.Entry) (string, bool) {
	if placeholder, ok := entry.Type.(types.Apply); ok && placeholder.Con.Module == types.ModuleLabelModule {
		if ns, named := c.scope.namespaces[placeholder.Con.Name]; named {
			return "S15: " + placeholder.Con.Name + " names " + strconv.Quote(ns.imp.Path) + ", which has no members, so it has no label to write", true
		}
	}
	if entry.Label == "" || !unicode.IsUpper(rune(entry.Label[0])) {
		return "", false
	}
	return "S15: " + entry.Label + " names no module: a module is written by the namespace name its file imports it under, as in import \"...\" as " + entry.Label, true
}

// moduleValue types the two values a namespace of a resource module gives
// (design.md#provide-a-module). `Ns` alone reads the provided module: an Effect whose
// R is the label and whose value is the surface, as `clock <- Clock` reads it once in
// a build step. `Ns.layer` is the module's default layer, which a provide, fresh or
// lazy takes. A module with a member that has no body has no default, so `Ns.layer`
// gives nothing here and is reported as unbound (namespaceMessage).
func (c *Checker) moduleValue(n *syntax.Name, info func(types.Type) ExprInfo) (Expr, bool) {
	if n.Text == syntax.SelfLayer {
		return c.selfLayer(n, info), true
	}
	if ns, ok := c.scope.namespaces[n.Text]; ok {
		service, resource := c.services[ns.module]
		if !resource {
			return nil, false
		}
		surface := c.declaredSurface(ns.module, service)
		read := types.EffectOf(types.Record(types.Member(ns.module, surface, types.RowEmpty{})), types.RowEmpty{}, surface)
		return &Name{ExprInfo: info(c.u.OpenPositiveEffects(read)), Text: n.Text, ServiceRead: ns.module}, true
	}
	namespace, field, qualified := strings.Cut(n.Text, ".")
	ns, ok := c.scope.namespaces[namespace]
	if !qualified || field != moduleLayerField || !ok {
		return nil, false
	}
	service, ok := c.services[ns.module]
	if !ok || service.defaultLayer == "" {
		return nil, false
	}
	id := c.scope.id(service.defaultLayer)
	return &Name{ExprInfo: info(c.u.OpenPositiveEffects(c.objectFor(id).typ)), Text: service.defaultLayer, Declaration: id}, true
}

// selfLayer types `Self.layer`, the module's own default layer, as `Ns.layer` gives an
// importer the same layer. Only a test writes it: a test reads its module as an
// importer does, and every other value of the module is part of that layer or, as
// main is, builds it (grammar.md S38).
func (c *Checker) selfLayer(n *syntax.Name, info func(types.Type) ExprInfo) Expr {
	unbound := &Name{ExprInfo: info(c.freshType()), Text: n.Text}
	service, resource := c.services[c.file]
	switch {
	case !c.state.typingTest:
		c.report(n.Span, n.Text, "S38: Self.layer is this module's default layer, and only a test writes it: the module's other values are that layer, and main builds it", nil, nil)
	case !resource:
		c.report(n.Span, n.Text, "S15: Self.layer names this module's default layer, and this module has no members, so it has no layer", nil, nil)
	case service.defaultLayer == "":
		c.report(n.Span, n.Text, "S11: Self.layer names no default layer, because a pub member of this module has no body; supply Self in a provide with a layer that gives it, as provide { Self: fake } in body", nil, nil)
	default:
		id := c.scope.id(service.defaultLayer)
		return &Name{ExprInfo: info(c.u.OpenPositiveEffects(c.objectFor(id).typ)), Text: service.defaultLayer, Declaration: id}
	}
	return unbound
}

// reachesNoHost reports whether the module's default reaches no host: no member and
// no build step touches a foreign import, directly or through a value of the module,
// and the default of each label it needs reaches none either.
func (c *Checker) reachesNoHost(declarations []syntax.Decl, needs []types.Entry) bool {
	for _, need := range needs {
		if !c.services[need.Label].hostFree {
			return false
		}
	}
	authority := map[string]bool{}
	for _, declaration := range declarations {
		if _, body, ok := valueDeclName(declaration); ok {
			for _, ref := range referencesAt(body, nil, false) {
				if c.isAuthority(ref.name) {
					authority[ref.name] = true
				}
			}
		}
	}
	for name := range reaching(declarations, authority) {
		if c.state.members.members[name] || c.state.members.buildSteps[name] {
			return false
		}
	}
	return true
}

// print renders t with each module label named as this file names it.
func (c *Checker) print(t types.Type) string {
	return c.scope.moduleNames.Print(t)
}

// printHoles renders t as types.PrintHoles does, with each module label named as
// this file names it.
func (c *Checker) printHoles(t types.Type) string {
	return c.scope.moduleNames.PrintHoles(t)
}

// sameNameNote is the note for a diagnostic whose types print two modules under one
// name: two modules the file does not import under a namespace whose files share a
// base name, or one whose base name is the namespace of another. It names both paths
// and says how to tell them apart (design.md#r-is-written-as-a-union). A path is
// written as this file would import it.
func (c *Checker) sameNameNote(printed ...types.Type) string {
	paths := map[string][]string{}
	for _, t := range printed {
		if t == nil {
			continue
		}
		for _, label := range types.ModuleLabels(t) {
			name, _ := c.scope.moduleNames.Module(label)
			if !slices.Contains(paths[name], label) {
				paths[name] = append(paths[name], label)
			}
		}
	}
	var notes []string
	for name, labels := range paths {
		if len(labels) < 2 {
			continue
		}
		slices.Sort(labels)
		quoted := make([]string, len(labels))
		for i, label := range labels {
			quoted[i] = strconv.Quote(modulepath.ImportPath(c.file, label))
		}
		notes = append(notes, "; "+name+" names both "+strings.Join(quoted, " and ")+": import one of them under a namespace of its own, as in import \"...\" as Ns, to tell them apart")
	}
	slices.Sort(notes)
	return strings.Join(notes, "")
}
