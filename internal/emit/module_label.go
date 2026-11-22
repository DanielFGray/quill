package emit

import (
	"slices"
	"strconv"
	"strings"

	"quill/internal/checker"
	"quill/internal/types"
)

// labelKey is the runtime key of a requirement label. A service label is its own
// key. A module label is the module's identity, its path, and the key is the
// module's output path, so every importer that names the module gets one key
// and the key does not hold the machine's directories (design.md#service-keys).
func (e *emitter) labelKey(label string) string {
	if !types.IsModuleLabel(label) {
		return label
	}
	if output, found := e.moduleOutputs[label]; found {
		return output
	}
	return label
}

// recordKey is a record field's key as JavaScript writes it: a module label,
// which is a path, is quoted.
func (e *emitter) recordKey(label string) string {
	if types.IsModuleLabel(label) {
		return strconv.Quote(e.labelKey(label))
	}
	return label
}

// isModuleLayer reports whether id is a resource module's default layer, which
// the checker names `$layer` (design.md#memoized-defaults).
func isModuleLayer(id checker.DeclarationID) bool {
	return id.Name == "$layer"
}

// moduleLayerLocal is the local name this module imports the default layer of
// module under, recorded so the import line is written (emitModuleLayerImports).
func (e *emitter) moduleLayerLocal(module string) string {
	if e.layerImports == nil {
		e.layerImports = map[string]string{}
	}
	local, found := e.layerImports[module]
	if !found {
		local = "$layer$" + strconv.Itoa(len(e.layerImports))
		e.layerImports[module] = local
	}
	return local
}

// emitModuleLayerImports writes one import line for each module whose default
// layer this module builds.
func (e *emitter) emitModuleLayerImports() {
	modules := make([]string, 0, len(e.layerImports))
	for module := range e.layerImports {
		modules = append(modules, module)
	}
	slices.Sort(modules)
	for _, module := range modules {
		e.f("import { $layer as %s } from %s;\n", e.layerImports[module], strconv.Quote(e.moduleSpecifier(module)))
	}
}

// layerValue is the Effect a resource module's default layer ends with: the record
// of its exported members as they are, keyed by the module, as a provide reads it
// (design.md#memoized-defaults). A label a member reads is read when the member runs
// (design.md#build-captures). It is "null" when the module has no default.
func (e *emitter) layerValue(program *checker.Program) string {
	if len(program.LayerMembers) == 0 {
		return "null"
	}
	members := make([]string, len(program.LayerMembers))
	for i, member := range program.LayerMembers {
		members[i] = e.recordKey(member.Label) + ": " + member.Label
	}
	return e.use("Succeed") + "({ " + strconv.Quote(e.labelKey(e.modulePath)) + ": { " + strings.Join(members, ", ") + " } })"
}

// ownSupplied is body run under its own module's label, as layer, the module's default
// layer, gives it. A main or a test that reads its own module's label builds the
// module, so it supplies the label from the members of that same build
// (design.md#over-label).
func (e *emitter) ownSupplied(layer, body string) string {
	key := strconv.Quote(e.labelKey(e.modulePath))
	return e.use("FlatMap") + "(" + layer + ", ($own) => " + e.use("Provide") + "(" + body + ", " + key + ", $own[" + key + "]))"
}

// fieldAccess reads the field label of a record value: `.label`, or `["key"]` for a
// module label, whose key is a path.
func (e *emitter) fieldAccess(label string) string {
	if types.IsModuleLabel(label) {
		return "[" + strconv.Quote(e.labelKey(label)) + "]"
	}
	return "." + label
}

// testDefaults is the defaults, of defaults, that test builds: those its R reaches.
func testDefaults(test checker.Test, defaults []checker.Layer) []checker.Layer {
	return checker.DefaultsBuilt(checker.RequirementLabels(test.Type), defaults)
}

// withDefaults is body, a test's Effect, run in a Scope after it builds each of
// built, in order. Each run of the test builds them again, so two tests share no
// state (design.md#test-is-an-effect).
func (e *emitter) withDefaults(built []checker.Layer, body string) string {
	saved := e.w
	e.w = newWriter(nil)
	e.wireLayers(built, 0,
		func(layer checker.Layer, _ int) { e.str(e.eff(layer.Value)) },
		func() { e.str(body) },
	)
	wired := e.w.text.String()
	e.w = saved
	return e.use("Scoped") + "(" + wired + ")"
}
