package checker

import (
	"strconv"
	"strings"

	"quill/internal/syntax"
	"quill/internal/types"
)

// provideSpecs is one layer spec for each layer a provide's record gives. A lower-case
// key names a layer, which supplies the labels its record holds. A capital key names
// the module label it supplies, and its value is the layer that supplies it. Capital
// keys whose values are one module's default build it once, however many labels they
// supply, so `provide { Clock: TestClock, TestClock: TestClock }` gives the body one
// test clock under both labels (design.md#provide-a-module).
func provideSpecs(layers Expr, entries []types.Entry, resolve func(types.Type) types.Type, span syntax.Span) []layerSpec {
	values := map[string]Expr{}
	if record, ok := layers.(*Record); ok {
		for _, field := range record.Fields {
			values[field.Label] = field.Value
		}
	}
	specs := make([]layerSpec, 0, len(entries))
	byModule := map[DeclarationID]int{}
	for _, entry := range entries {
		spec := layerSpec{name: entry.Label, typ: resolve(entry.Type), span: span}
		if !types.IsModuleLabel(entry.Label) {
			specs = append(specs, spec)
			continue
		}
		if name, ok := values[entry.Label].(*Name); ok && name.Declaration.Name == moduleLayerName {
			if at, built := byModule[name.Declaration]; built {
				specs[at].supplies = append(specs[at].supplies, entry.Label)
				continue
			}
			byModule[name.Declaration] = len(specs)
		}
		spec.supplies = []string{entry.Label}
		specs = append(specs, spec)
	}
	return specs
}

// supplyModuleLabels gives definition the module labels that its provide's capital
// keys name. The layer's record holds one label, and each key's label is supplied
// with it: it holds every member of that label's surface, each at least as general as
// the signature, and may hold more (design.md#provide-a-module).
func (c *Checker) supplyModuleLabels(graph *layerGraph, definition *layerDefinition, spec layerSpec, kind string, entries []types.Entry) {
	if len(entries) != 1 {
		c.report(spec.span, spec.name, "S18: "+kind+": a capital key names the one module its layer supplies, and the layer for "+c.labelName(spec.name)+" supplies "+strconv.Itoa(len(entries))+" labels", nil, nil)
		return
	}
	built := entries[0]
	for _, label := range spec.supplies {
		service, known := c.services[label]
		if !known {
			c.report(spec.span, label, "S18: undeclared service "+c.labelName(label), built.Type, nil)
			continue
		}
		surface := c.declaredSurface(label, service)
		if missing := missingMembers(c.u.Resolve(built.Type), surface); len(missing) > 0 {
			c.report(spec.span, label, "S18: provide: "+c.labelName(built.Label)+" cannot supply "+c.labelName(label)+", because it has no member "+strings.Join(missing, ", "), nil, nil)
			continue
		}
		c.unify(spec.span, label, built.Type, openRecord(surface, c.freshRow()))
		if previous, exists := graph.providers[label]; exists {
			c.report(spec.span, label, "S18: "+kind+": duplicate service "+c.labelName(label)+" from layers "+c.labelName(previous)+" and "+c.labelName(spec.name), nil, nil)
			continue
		}
		definition.provides = append(definition.provides, LayerService{Label: label, Type: surface, From: built.Label})
		graph.providers[label] = spec.name
	}
}

// missingMembers is the labels of surface, in order, that the record type built has
// no field for.
func missingMembers(built, surface types.Type) []string {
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
