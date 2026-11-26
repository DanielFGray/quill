package checker

import (
	"slices"
	"sort"

	"quill/internal/syntax"
	"quill/internal/types"
)

// A provide key that neither the body nor another key's layer reads supplies nothing,
// and the author meant it to: a fake Clock around a call of a module whose build read
// its Clock outside the provide does not reach that build. So the checker refuses the
// key (grammar.md S18), and the message names where the label was read instead, as
// ZIO 2's provide macro reports a layer that nothing uses
// (design.md#provide-a-module).

// provideUse is one provide, kept until every body of the module is typed, so the R of
// its body is as known as it gets.
type provideUse struct {
	span syntax.Span
	// keys holds each key of the provide with the labels its layer supplies.
	keys []providedKey
	// supplied holds every label the provide supplies.
	supplied map[string]bool
	// needs holds each label some key's layer reads when the provide builds it.
	needs map[string]bool
	body  types.Type
	// inTest holds for a provide in a test, which reads its own module as an importer
	// does; main and the module's values read it from the build main runs.
	inTest bool
}

// providedKey is one key of a provide: its label as written, the span of the key, and
// the labels its layer supplies. A layer of services can supply several.
type providedKey struct {
	name   string
	span   syntax.Span
	labels []string
}

// recordProvide keeps the provide at span for refuseUnreadKeys.
func (c *Checker) recordProvide(n *syntax.ProvideExpr, graph layerGraph, body types.Type) {
	use := provideUse{span: n.Layers.Info().Span, supplied: map[string]bool{}, needs: map[string]bool{}, body: body, inTest: c.state.typingTest}
	written := map[string]syntax.Span{}
	if record, ok := n.Layers.(*syntax.RecordExpr); ok {
		for _, field := range record.Fields {
			written[field.Name] = field.Span
		}
	}
	names := make([]string, 0, len(graph.definitions))
	for name := range graph.definitions {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		definition := graph.definitions[name]
		key := providedKey{name: c.labelName(name), span: use.span}
		if span, ok := written[key.name]; ok {
			key.span = span
		}
		for _, provided := range definition.provides {
			key.labels = append(key.labels, provided.Label)
			use.supplied[provided.Label] = true
		}
		for label := range definition.needs {
			use.needs[label] = true
		}
		use.keys = append(use.keys, key)
	}
	c.state.provides = append(c.state.provides, use)
}

// refuseUnreadKeys reports S18 for each provide key that nothing reads. It runs once
// the module's bodies and its build are typed (program.Build).
func (c *Checker) refuseUnreadKeys(program *Program) {
	for _, use := range c.state.provides {
		read := c.bodyReads(use.body)
		for _, key := range use.keys {
			if len(key.labels) == 0 || slices.ContainsFunc(key.labels, func(label string) bool { return read[label] || use.needs[label] }) {
				continue
			}
			c.report(key.span, key.name, "S18: provide supplies "+key.name+", and nothing in this provide reads it: "+c.readElsewhere(key.labels[0], read, use, program), nil, nil)
		}
	}
	c.state.provides = nil
}

// bodyReads is the set of labels in the R of the provide's body. A tail of the R is
// not a read: the provide passes the tail through, so it supplies no label to it
// (subtractProvided).
func (c *Checker) bodyReads(body types.Type) map[string]bool {
	read := map[string]bool{}
	requirements, _, _, ok := types.EffectParts(c.u.Resolve(body))
	if !ok {
		return read
	}
	row := c.u.Resolve(requirements)
	if record, isRecord := row.(types.RecordType); isRecord {
		row = c.u.Resolve(record.Row())
	}
	for extend, ok := row.(types.RowExtend); ok; extend, ok = row.(types.RowExtend) {
		read[extend.Label] = true
		row = c.u.Resolve(extend.Tail())
	}
	return read
}

// readElsewhere says where label is read instead of in the provide: in the build of a
// module the body reads, which its builder runs outside the provide, or, outside a
// test, in this module's own build, which main runs before its body. A test reads its
// own module as an importer does, so the first case names Self there.
func (c *Checker) readElsewhere(label string, read map[string]bool, use provideUse, program *Program) string {
	readers := make([]string, 0, len(read))
	for reader := range read {
		if !use.supplied[reader] && (reader != c.file || use.inTest) {
			readers = append(readers, reader)
		}
	}
	sort.Strings(readers)
	for _, reader := range readers {
		if !slices.Contains(c.buildReads(reader, map[string]bool{}), label) {
			continue
		}
		name, layer := c.labelName(reader), c.services[reader].defaultLayer
		if types.IsModuleLabel(reader) {
			layer = name + ": " + name + "." + moduleLayerField
		}
		return name + " reads " + c.labelName(label) + " when its default is built, and its builder builds it outside this provide; supply " + name + " here too, as " + layer + ", so its build reads " + c.labelName(label) + " from this provide"
	}
	if !use.inTest && program.Build != nil && slices.Contains(RequirementLabels(program.Build), label) {
		return "this module's build reads " + c.labelName(label) + ", and it runs before the body, outside this provide; read " + c.labelName(label) + " where the call runs, or supply Self and " + c.labelName(label) + " together in a test, as provide { Self: Self.layer, " + c.labelName(label) + ": ... }"
	}
	return "delete the key"
}

// buildReads is each label the default layer of module reads when it is built,
// directly or through the default of a module it reads.
func (c *Checker) buildReads(module string, seen map[string]bool) []string {
	if seen[module] {
		return nil
	}
	seen[module] = true
	service, ok := c.services[module]
	if !ok || service.defaultLayer == "" {
		return nil
	}
	object := c.objectFor(c.scope.id(service.defaultLayer))
	if object.typ == nil {
		return nil
	}
	var labels []string
	for _, label := range RequirementLabels(c.u.Resolve(object.typ)) {
		labels = append(labels, label)
		labels = append(labels, c.buildReads(label, seen)...)
	}
	return labels
}
