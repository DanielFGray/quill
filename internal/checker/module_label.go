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
// a resource module. The surface holds each exported member with its type; a pure
// export stays a direct call and is not in it. The default layer runs the module's
// build and gives the members. The build reads each label a member needs once, and
// the member closes over it, so that label leaves the member's surface type and
// joins the layer's R beside the build's own needs (design.md#build-captures).
func (c *Checker) labelOfModule(file *syntax.File, program *Program) *moduleLabel {
	surface, members, captured := c.moduleSurface(file, program.Bindings)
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
	for label, typ := range captured {
		program.LayerCaptures = append(program.LayerCaptures, label)
		if _, known := needs[label]; !known {
			needs[label] = typ
		}
	}
	slices.Sort(program.LayerCaptures)
	var needed []types.Entry
	for label, typ := range needs {
		needed = append(needed, types.Entry{Label: label, Type: typ})
	}
	slices.SortFunc(needed, byLabel)
	label.layer = types.EffectOf(closedRecord(needed), errors, types.Record(types.Member(c.file, label.surface, types.RowEmpty{})))
	label.hostFree = c.reachesNoHost(file.Declarations, needed)
	slices.SortFunc(members, byLabel)
	program.LayerMembers = members
	return label
}

// moduleSurface is the record surface of the module's label, or nil when the module
// has no member: each exported member of bindings with its type, past the labels its
// build reads (captured), and each member with no body. members holds each exported
// member with its own type, labels included (design.md#build-captures).
func (c *Checker) moduleSurface(file *syntax.File, bindings []Binding) (surface types.Type, members []types.Entry, captured map[string]types.Type) {
	public := publicNames(file)
	var entries []types.Entry
	captured = map[string]types.Type{}
	for _, binding := range bindings {
		if public[binding.Name] && c.state.members.members[binding.Name] {
			own := c.u.Resolve(binding.Type)
			members = append(members, types.Entry{Label: binding.Name, Type: own})
			entries = append(entries, types.Entry{Label: binding.Name, Type: captureLabels(own, captured)})
		}
	}
	for name := range c.state.members.bodiless {
		if typ, ok := c.valueType(name); ok {
			entries = append(entries, types.Entry{Label: name, Type: c.u.Resolve(typ)})
		}
	}
	if len(entries) == 0 {
		return nil, nil, nil
	}
	slices.SortFunc(entries, func(a, b types.Entry) int { return strings.Compare(a.Label, b.Label) })
	return closedRecord(entries), members, captured
}

// captureLabels takes each label out of the R of the Effect that typ ends with, past
// any parameters, and records it in captured. A row variable behind the labels stays,
// so a member that runs an Effect it is given still needs what that Effect needs.
func captureLabels(typ types.Type, captured map[string]types.Type) types.Type {
	if function, ok := typ.(types.Func); ok {
		return function.WithResult(captureLabels(function.Result(), captured))
	}
	r, e, a, ok := types.EffectParts(typ)
	if !ok {
		return typ
	}
	record, ok := r.(types.RecordType)
	if !ok {
		return typ
	}
	row := record.Row()
	for extend, ok := row.(types.RowExtend); ok; extend, ok = row.(types.RowExtend) {
		captured[extend.Label] = extend.Value()
		row = extend.Tail()
	}
	return types.EffectOf(types.Record(row), e, a)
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

// memberRead is a use of a member of another resource module: a read of that
// module's label, as `console.log` reads a service, so the label enters the R of
// the caller (design.md#module-label). A value over the module's own label reads its
// own members the same way; every other value of the module calls them directly. A
// pure export of the module is not in its surface and stays a direct call.
func (c *Checker) memberRead(span syntax.Span, declaration DeclarationID) (Expr, bool) {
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
		value := x.Value()
		if placeholder, isPlaceholder := value.(types.Apply); isPlaceholder && placeholder.Con.Module == types.ModuleLabelModule {
			if service, imported := c.services[key]; imported {
				value = c.declaredSurface(key, service)
			}
		} else {
			value = expand(value)
		}
		return types.Member(key, value, expand(x.Tail())), true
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

// moduleDefault reads a namespace alone, as a value, as its module's default layer, so
// `provide { Clock: Clock }` builds the module's own default (grammar.md S15,
// design.md#provide-a-module). A module with no default gives nothing here, and the
// name is reported as unbound.
func (c *Checker) moduleDefault(n *syntax.Name, info func(types.Type) ExprInfo) (Expr, bool) {
	ns, ok := c.scope.namespaces[n.Text]
	if !ok {
		return nil, false
	}
	service, ok := c.services[ns.module]
	if !ok || service.defaultLayer == "" {
		return nil, false
	}
	id := c.scope.id(service.defaultLayer)
	return &Name{ExprInfo: info(c.u.OpenPositiveEffects(c.objectFor(id).typ)), Text: service.defaultLayer, Declaration: id}, true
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
