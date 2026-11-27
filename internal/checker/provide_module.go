package checker

import (
	"strings"

	"quill/internal/syntax"
	"quill/internal/types"
)

// provideSpecs is one layer spec for each key of a provide's record. A capital key
// names the module label it supplies, and its value is the Layer that supplies it
// (design.md#provide-a-module). A lower-case key names a layer of services, which
// supplies the labels its record holds. Two keys whose values are one layer value
// share one build, which the run makes once (runtime/js/layer.js), so
// `provide { Clock: TestClock.layer, TestClock: TestClock.layer }` gives the body one
// test clock under both labels.
func provideSpecs(entries []types.Entry, resolve func(types.Type) types.Type, span syntax.Span) []layerSpec {
	specs := make([]layerSpec, 0, len(entries))
	for _, entry := range entries {
		spec := layerSpec{name: entry.Label, typ: resolve(entry.Type), span: span}
		if types.IsModuleLabel(entry.Label) {
			spec.supplies = entry.Label
		}
		specs = append(specs, spec)
	}
	return specs
}

// supplyModuleLabel gives definition the module label spec supplies. Its value must be
// a Layer, and the Layer's members hold every member of that label's surface, each at
// least as general as the signature, and may hold more (design.md#provide-a-module).
// An Effect there is refused by the unification, whose reason names the module's
// layer when the Effect is a read of a module.
func (c *Checker) supplyModuleLabel(graph *layerGraph, definition *layerDefinition, spec layerSpec, kind string) {
	label := spec.supplies
	expected := types.LayerOf(types.Record(c.freshRow()), c.freshRow(), c.freshType())
	if !c.unify(spec.span, c.labelName(label), spec.typ, expected) {
		return
	}
	c.simplifyEffects(spec.span, spec.name, spec.typ, nil)
	requirements, errors, members, _ := c.layerRows(spec.typ)
	c.layerNeeds(definition, graph, spec, kind, requirements, errors)
	service, known := c.services[label]
	if !known {
		c.report(spec.span, label, "S18: undeclared service "+c.labelName(label), members, nil)
		return
	}
	surface := c.declaredSurface(label, service)
	if missing := missingMembers(c.u.Resolve(members), surface); len(missing) > 0 {
		c.report(spec.span, label, "S18: "+kind+": the layer for "+c.labelName(label)+" has no member "+strings.Join(missing, ", "), nil, nil)
		return
	}
	// A member meets its signature by the subtype rule, as a value meets its declared
	// type: one that takes a plain int where the signature takes a refined one is at least
	// as general, and a fact the signature states of a result must be proved.
	c.flow(spec.span, label, openRecord(surface, c.freshRow()), members, nil)
	if previous, exists := graph.providers[label]; exists {
		c.report(spec.span, label, "S18: "+kind+": duplicate service "+c.labelName(label)+" from layers "+c.labelName(previous)+" and "+c.labelName(spec.name), nil, nil)
		return
	}
	definition.provides = append(definition.provides, LayerService{Label: label, Type: surface})
	graph.providers[label] = spec.name
}

// missingMembers is the labels of surface, in order, that the record type built has
// no field for. Members not yet known, as a layer parameter's are, miss none: the
// unification with the surface infers them.
func missingMembers(built, surface types.Type) []string {
	if _, known := built.(types.RecordType); !known {
		return nil
	}
	have := map[string]bool{}
	for _, entry := range coreRecordEntries(built) {
		have[entry.Label] = true
	}
	var missing []string
	for _, entry := range coreRecordEntries(surface) {
		if !have[entry.Label] {
			missing = append(missing, entry.Label)
		}
	}
	return missing
}

// openRecord is the record type record with tail in place of its closing row, so a
// record with more fields unifies with it.
func openRecord(record types.Type, tail types.Type) types.Type {
	if _, ok := record.(types.RecordType); !ok {
		return record
	}
	entries := coreRecordEntries(record)
	for i := len(entries) - 1; i >= 0; i-- {
		tail = types.Member(entries[i].Label, entries[i].Type, tail)
	}
	return types.Record(tail)
}
