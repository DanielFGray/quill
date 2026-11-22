package checker

import (
	"slices"
	"sort"
	"strings"

	"quill/internal/syntax"
	"quill/internal/types"
)

func (c *Checker) serviceLayerSpecs(bindings []Binding) ([]layerSpec, map[string]string) {
	byName := make(map[string]Binding, len(bindings))
	for _, binding := range bindings {
		byName[binding.Name] = binding
	}
	labels := make([]string, 0, len(c.services))
	for label := range c.services {
		labels = append(labels, label)
	}
	sort.Strings(labels)
	specs := []layerSpec{}
	byLayer := map[string]bool{}
	defaults := map[string]string{}
	for _, label := range labels {
		service := c.services[label]
		if service.defaultLayer == "" {
			continue
		}
		if byLayer[service.defaultLayer] {
			defaults[label] = service.defaultLayer
			continue
		}
		binding, exists := byName[service.defaultLayer]
		if !exists {
			if typ, imported := c.valueType(service.defaultLayer); imported {
				binding = Binding{Name: service.defaultLayer, Type: c.u.Resolve(typ), Imported: true}
				exists = true
			}
		}
		if !exists {
			c.report(service.span, label, "S18: service "+label+" default layer "+service.defaultLayer+" is not declared", nil, nil)
			continue
		}
		if _, _, _, ok := c.effectRows(c.u.Resolve(binding.Type)); !ok {
			c.report(service.span, label, "S18: service default must have an Effect type", c.u.Resolve(binding.Type), nil)
			continue
		}
		refSpan := service.span
		if binding.Value != nil {
			refSpan = binding.Value.Info().Span
		}
		ref := &Name{ExprInfo: ExprInfo{Type: c.u.Resolve(binding.Type), Span: refSpan}, Text: service.defaultLayer, Declaration: c.scope.id(service.defaultLayer)}
		specs = append(specs, layerSpec{name: service.defaultLayer, typ: c.u.Resolve(binding.Type), value: ref, span: service.span})
		byLayer[service.defaultLayer] = true
		defaults[label] = service.defaultLayer
	}
	return specs, defaults
}

func (c *Checker) buildLayerGraph(specs []layerSpec, span syntax.Span) layerGraph {
	graph := c.defineLayerGraph(specs, "provide")
	c.unifyLayerNeeds(graph, span)
	c.orderLayerGraph(&graph, span, "S18: provide: cyclic service ")
	return graph
}

func (c *Checker) checkDefaultLayers(specs []layerSpec, defaultFor map[string]string, mainSpan syntax.Span) []Layer {
	graph := c.defineLayerGraph(specs, "service default")
	serviceLabels := make([]string, 0, len(defaultFor))
	for label := range defaultFor {
		serviceLabels = append(serviceLabels, label)
	}
	sort.Strings(serviceLabels)
	for _, label := range serviceLabels {
		layerName := defaultFor[label]
		definition := graph.definitions[layerName]
		if definition == nil || serviceType(definition.provides, label) == nil {
			service := c.services[label]
			c.report(service.span, label, "S18: service default layer must provide service "+label, nil, nil)
			continue
		}
	}
	c.unifyLayerNeeds(graph, mainSpan)
	c.orderLayerGraph(&graph, mainSpan, "S18: cyclic service default involving ")
	return graph.layers
}

func (c *Checker) defineLayerGraph(specs []layerSpec, kind string) layerGraph {
	graph := layerGraph{definitions: map[string]*layerDefinition{}, providers: map[string]string{}}
	sortedSpecs := append([]layerSpec(nil), specs...)
	sort.Slice(sortedSpecs, func(i, j int) bool { return sortedSpecs[i].name < sortedSpecs[j].name })
	for _, spec := range sortedSpecs {
		// A layer's own R and E close here, and so does each open row in what it
		// provides that nothing else constrains. A row a provided method takes from its
		// arguments stays open, so a polymorphic member stays polymorphic
		// (SimplifyEffectRows).
		c.simplifyEffects(spec.span, spec.name, spec.typ, nil)
		definition := &layerDefinition{name: spec.name, typ: spec.typ, value: spec.value, needs: map[string]types.Type{}, errors: types.RowEmpty{}}
		graph.definitions[spec.name] = definition
		requirements, errors, output, isEffect := c.effectRows(c.u.Resolve(spec.typ))
		if !isEffect {
			c.report(spec.span, spec.name, "S18: "+kind+": layer must be an Effect", spec.typ, nil)
			continue
		}
		if module, isRead := c.moduleRead(requirements, output); isRead {
			c.report(spec.span, spec.name, "S18: "+kind+": the layer for "+c.labelName(spec.name)+" is a read of the provided module "+module+", not a layer: write "+module+"."+moduleLayerField+" for its default layer", nil, nil)
			continue
		}
		definition.errors = errors
		graph.errors = append(graph.errors, errors)
		reqEntries, reqTail, reqOK := c.recordShape(spec.span, kind+" layer "+spec.name+" requirements", types.Record(requirements))
		if reqOK {
			if !types.Equal(c.u.Resolve(reqTail), types.RowEmpty{}) {
				c.report(spec.span, spec.name, "S18: "+kind+" layer requirements must be closed", reqTail, types.RowEmpty{})
			}
			for _, required := range reqEntries {
				definition.needs[required.Label] = c.u.Resolve(required.Type)
			}
		}
		providedEntries, outputTail, outputOK := c.recordShape(spec.span, kind+" layer "+spec.name+" output", output)
		if !outputOK {
			continue
		}
		if !types.Equal(c.u.Resolve(outputTail), types.RowEmpty{}) {
			c.report(spec.span, spec.name, "S18: "+kind+" layer output record must be closed", outputTail, types.RowEmpty{})
		}
		if len(providedEntries) == 0 {
			c.report(spec.span, spec.name, "S18: "+kind+" layer output record must provide a service", output, nil)
			continue
		}
		if spec.supplies != "" {
			c.supplyModuleLabels(&graph, definition, spec, kind, providedEntries)
			continue
		}
		for _, provided := range providedEntries {
			definition.provides = append(definition.provides, LayerService{Label: provided.Label, Type: provided.Type, From: provided.Label})
			if service, declared := c.services[provided.Label]; declared {
				// The layer's members must be at least as general as declared: the
				// declared variables are held rigid, so a narrower member cannot bind them.
				c.unify(spec.span, provided.Label, provided.Type, c.declaredSurface(provided.Label, service))
			} else {
				c.report(spec.span, provided.Label, "S18: undeclared service "+provided.Label, provided.Type, nil)
			}
			if previous, exists := graph.providers[provided.Label]; exists {
				c.report(spec.span, provided.Label, "S18: "+kind+": duplicate service "+provided.Label+" from layers "+previous+" and "+spec.name, nil, nil)
				continue
			}
			graph.providers[provided.Label] = spec.name
		}
	}
	return graph
}

func (c *Checker) unifyLayerNeeds(graph layerGraph, span syntax.Span) {
	layerNames := make([]string, 0, len(graph.definitions))
	for name := range graph.definitions {
		layerNames = append(layerNames, name)
	}
	sort.Strings(layerNames)
	for _, name := range layerNames {
		definition := graph.definitions[name]
		needs := make([]string, 0, len(definition.needs))
		for label := range definition.needs {
			needs = append(needs, label)
		}
		sort.Strings(needs)
		for _, label := range needs {
			provider := graph.providers[label]
			if provider == "" || provider == name {
				continue
			}
			if provided := serviceType(graph.definitions[provider].provides, label); provided != nil {
				c.unify(span, label, definition.needs[label], provided)
			}
		}
	}
}

func (c *Checker) orderLayerGraph(graph *layerGraph, span syntax.Span, cyclePrefix string) {
	layerNames := make([]string, 0, len(graph.definitions))
	for name := range graph.definitions {
		layerNames = append(layerNames, name)
	}
	sort.Strings(layerNames)
	orderedNames, cycles := orderLayers(layerNames, graph.definitions, graph.providers)
	graph.cycles = cycles
	for _, label := range graph.cycles {
		c.report(span, label, cyclePrefix+label, nil, nil)
	}
	for _, name := range orderedNames {
		definition := graph.definitions[name]
		layer := Layer{Name: name, Type: definition.typ, Value: definition.value}
		needs := make([]string, 0, len(definition.needs))
		for label := range definition.needs {
			needs = append(needs, label)
		}
		sort.Strings(needs)
		for _, label := range needs {
			layer.Needs = append(layer.Needs, LayerService{Label: label, Type: definition.needs[label]})
		}
		layer.Provides = definition.provides
		graph.layers = append(graph.layers, layer)
	}
}

func serviceSurface(declared types.Type) ([]types.Entry, bool) {
	surface, ok := declared.(types.RecordType)
	if !ok {
		return nil, false
	}
	row := surface.Row()
	methods := []types.Entry{}
	for {
		switch member := row.(type) {
		case types.RowExtend:
			if _, function := member.Value().(types.Func); !function {
				return nil, false
			}
			methods = append(methods, types.Entry{Label: member.Label, Type: member.Value()})
			row = member.Tail()
		case types.RowEmpty:
			return methods, len(methods) > 0
		default:
			return nil, false
		}
	}
}

// declaredSurface is the service's surface as every read of its label sees it.
// A service declaration has no type parameters, so a type variable written in
// a member, in a parameter, an Effect's R or its E, belongs to that member
// alone: the surface holds each one as a skolem (rigid variable) named for the
// service, and a use of the member instantiates it (design.md#services).
func (c *Checker) declaredSurface(label string, service serviceInfo) types.Type {
	var rigid func(types.Type) types.Type
	rigid = func(t types.Type) types.Type {
		if name, ok := variableOf(t); ok && !c.state.unionHoles[name] {
			return c.rigidVariable(label, t)
		}
		return c.rebuild(t, rigid)
	}
	return rigid(service.typ)
}

// serviceMethodType is the type of a first-class service method selection.
// Only the member is instantiated, so its own requirement row lands beside the
// label in the caller's R while the label's entry is the declared surface.
// effectRows turns a requirement Var into a real record row so declared R
// (empty, concrete, open tail, or bare variable) survives beside the service
// label without a kind mismatch (design.md#js-error).
func (c *Checker) serviceMethodType(label string, surface, member types.Type) types.Type {
	method := c.u.Instantiate(member)
	if function, ok := method.(types.Func); ok {
		resultType := function.Result()
		var errorRow types.Type = types.RowEmpty{}
		var serviceRow types.Type = types.RowEmpty{}
		if row, err, value, ok := c.effectRows(resultType); ok {
			serviceRow = row
			errorRow = err
			resultType = value
		}
		result := types.NamedFunction(function.Parameters(), function.ParameterNames(), types.EffectOf(types.Record(types.Member(label, surface, serviceRow)), errorRow, resultType))
		if precondition := function.Precondition(); precondition != nil {
			result = result.WithPrecondition(precondition.Params, precondition.Predicate)
		}
		return c.u.OpenPositiveEffects(result)
	}
	return c.u.OpenPositiveEffects(types.EffectOf(types.Record(types.Member(label, surface, types.RowEmpty{})), types.RowEmpty{}, method))
}

// instantiateServiceMember gives a member selected from a value of a service's
// surface its own fresh variables, as a selection of `label.member` does. The
// surface holds each member variable as a skolem named for the service, so a
// member with none is a field of an ordinary record and stays as it is.
func (c *Checker) instantiateServiceMember(member types.Type) types.Type {
	for name := range c.u.Skolems(member) {
		if strings.HasPrefix(name, "service/") {
			return c.u.Instantiate(member)
		}
	}
	return member
}

type layerDefinition struct {
	name     string
	typ      types.Type
	value    Expr
	needs    map[string]types.Type
	provides []LayerService
	errors   types.Type
}

type layerSpec struct {
	name  string
	typ   types.Type
	value Expr
	span  syntax.Span
	// supplies is the module label the capital key of a provide names for this layer.
	// Empty, the labels are the ones the layer's record holds.
	supplies string
}

type layerGraph struct {
	layers      []Layer
	definitions map[string]*layerDefinition
	providers   map[string]string
	errors      []types.Type
	missing     []string
	cycles      []string
}

func (c *Checker) inferProvide(n *syntax.ProvideExpr, local map[string]localBinding, info func(types.Type) ExprInfo) Expr {
	layersExpr := c.infer(n.Layers, local, nil)
	layerEntries, layerTail, layersAreRecord := c.recordShape(n.Layers.Info().Span, "provide layers", layersExpr.Info().Type)
	if layersAreRecord && !types.Equal(c.u.Resolve(layerTail), types.RowEmpty{}) {
		c.report(n.Layers.Info().Span, "provide", "S18: provide layer record must be closed", layerTail, types.RowEmpty{})
	}
	graph := c.buildLayerGraph(provideSpecs(layerEntries, c.u.Resolve, n.Layers.Info().Span), n.Layers.Info().Span)

	body := c.infer(n.Body, local, nil)
	bodyReq, bodyErr, bodyValue, bodyIsEffect := c.effectRows(body.Info().Type)
	if !bodyIsEffect {
		c.report(n.Body.Info().Span, "provide", "S18: provide: body must be an Effect", body.Info().Type, nil)
		return &Provide{ExprInfo: info(types.EffectOf(types.Record(types.RowEmpty{}), types.RowEmpty{}, c.freshType())), LayersExpr: layersExpr, Layers: graph.layers, Body: body}
	}
	allErrors := append(graph.errors, bodyErr)
	layerRequirements := []types.Type{}
	layerNeedTypes := map[string]types.Type{}
	layerNames := make([]string, 0, len(graph.definitions))
	for name := range graph.definitions {
		layerNames = append(layerNames, name)
	}
	sort.Strings(layerNames)
	for _, name := range layerNames {
		definition := graph.definitions[name]
		needs := make([]string, 0, len(definition.needs))
		for label := range definition.needs {
			needs = append(needs, label)
		}
		sort.Strings(needs)
		for _, label := range needs {
			need := definition.needs[label]
			if prior, exists := layerNeedTypes[label]; exists {
				c.unify(n.Layers.Info().Span, label, prior, need)
			} else {
				layerNeedTypes[label] = need
			}
			if _, supplied := graph.providers[label]; !supplied {
				layerRequirements = append(layerRequirements, types.Member(label, need, types.RowEmpty{}))
			}
		}
	}
	c.recordProvide(n, graph, body.Info().Type)
	combined := types.Record(c.composeRows(n.Span, append(layerRequirements, bodyReq)))
	remaining := c.subtractProvided(n.Body.Info().Span, combined, graph.providers, graph.definitions)
	result := types.EffectOf(types.Record(remaining), c.composeRows(n.Span, allErrors), bodyValue)
	if !layersAreRecord {
		// recordShape emitted the source diagnostic; keep inference total.
		result = types.EffectOf(types.Record(types.RowEmpty{}), c.composeRows(n.Span, allErrors), bodyValue)
	}
	return &Provide{ExprInfo: info(result), LayersExpr: layersExpr, Layers: graph.layers, Body: body}
}

func (c *Checker) recordShape(span syntax.Span, name string, typ types.Type) ([]types.Entry, types.Type, bool) {
	typ = c.u.Resolve(typ)
	if _, variable := typ.(types.Var); variable {
		record := types.Record(c.freshRow())
		if !c.unify(span, name, typ, record) {
			return nil, nil, false
		}
		typ = c.u.Resolve(record)
	}
	record, ok := typ.(types.RecordType)
	if !ok {
		c.report(span, name, "S18: provide: expected a record type", typ, nil)
		return nil, nil, false
	}
	row := c.u.Resolve(record.Row())
	entries := []types.Entry{}
	for {
		member, ok := row.(types.RowExtend)
		if !ok {
			return entries, row, true
		}
		entries = append(entries, types.Entry{Label: member.Label, Type: member.Value(), Variance: member.Variance})
		row = c.u.Resolve(member.Tail())
	}
}

func serviceType(entries []LayerService, label string) types.Type {
	for _, entry := range entries {
		if entry.Label == label {
			return entry.Type
		}
	}
	return nil
}

func orderLayers(names []string, definitions map[string]*layerDefinition, providers map[string]string) ([]string, []string) {
	remaining := map[string]bool{}
	for _, name := range names {
		remaining[name] = true
	}
	ordered := make([]string, 0, len(names))
	for len(remaining) > 0 {
		ready := []string{}
		for name := range remaining {
			definition := definitions[name]
			blocked := false
			if definition != nil {
				for service := range definition.needs {
					if provider := providers[service]; provider != "" && remaining[provider] {
						blocked = true
						break
					}
				}
			}
			if !blocked {
				ready = append(ready, name)
			}
		}
		if len(ready) == 0 {
			return ordered, layerCycleLabels(remaining, definitions, providers)
		}
		sort.Strings(ready)
		name := ready[0]
		ordered = append(ordered, name)
		delete(remaining, name)
	}
	return ordered, nil
}

func layerCycleLabels(remaining map[string]bool, definitions map[string]*layerDefinition, providers map[string]string) []string {
	names := make([]string, 0, len(remaining))
	for name := range remaining {
		names = append(names, name)
	}
	sort.Strings(names)
	state := map[string]uint8{}
	stack := []string{}
	pathLabels := []string{}
	cycles := map[string]bool{}
	var visit func(string)
	visit = func(name string) {
		state[name] = 1
		stack = append(stack, name)
		definition := definitions[name]
		services := make([]string, 0, len(definition.needs))
		for service := range definition.needs {
			provider := providers[service]
			if provider != "" && remaining[provider] {
				services = append(services, service)
			}
		}
		sort.Strings(services)
		for _, service := range services {
			provider := providers[service]
			if state[provider] == 0 {
				pathLabels = append(pathLabels, service)
				visit(provider)
				pathLabels = pathLabels[:len(pathLabels)-1]
				continue
			}
			if state[provider] != 1 {
				continue
			}
			cycleStart := 0
			for i, layer := range stack {
				if layer == provider {
					cycleStart = i
					break
				}
			}
			for i := cycleStart; i < len(pathLabels); i++ {
				cycles[pathLabels[i]] = true
			}
			cycles[service] = true
		}
		stack = stack[:len(stack)-1]
		state[name] = 2
	}
	for _, name := range names {
		if state[name] == 0 {
			visit(name)
		}
	}
	labels := make([]string, 0, len(cycles))
	for service := range cycles {
		labels = append(labels, service)
	}
	sort.Strings(labels)
	return labels
}

func (c *Checker) subtractProvided(span syntax.Span, requirements types.Type, providers map[string]string, definitions map[string]*layerDefinition) types.Type {
	entries := []types.Entry{}
	row := c.u.Resolve(requirements)
	if record, ok := row.(types.RecordType); ok {
		row = c.u.Resolve(record.Row())
	}
	for {
		member, ok := row.(types.RowExtend)
		if !ok {
			break
		}
		if provider, supplied := providers[member.Label]; supplied {
			provided := serviceType(definitions[provider].provides, member.Label)
			if provided != nil {
				c.unify(span, member.Label, member.Value(), provided)
			}
		} else {
			entries = append(entries, types.Entry{Label: member.Label, Type: member.Value(), Variance: member.Variance})
		}
		row = c.u.Resolve(member.Tail())
	}
	return rowWithTail(entries, row)
}

// writtenServiceSurface names a service of a type variable-bearing surface that
// the Effect requirement row in t writes out, rather than as the label alone.
// Such a surface is not the declared one, because a member's variables have no
// written binder (design.md#services).
func (c *Checker) writtenServiceSurface(t types.Type) string {
	found := ""
	var walk func(types.Type)
	walk = func(t types.Type) {
		if r, _, _, ok := types.EffectParts(c.u.Resolve(t)); ok && found == "" {
			if record, ok := r.(types.RecordType); ok {
				var entries []types.Entry
				for row := c.u.Resolve(record.Row()); ; {
					extend, ok := row.(types.RowExtend)
					if !ok {
						break
					}
					entries = append(entries, types.Entry{Label: extend.Label, Type: extend.Value()})
					row = c.u.Resolve(extend.Tail())
				}
				for _, entry := range entries {
					service, declared := c.services[entry.Label]
					if declared && hasVariables(service.typ) && !types.Equal(c.u.Resolve(entry.Type), c.u.Resolve(c.declaredSurface(entry.Label, service))) {
						found = entry.Label
					}
				}
			}
		}
		for _, child := range typeChildren(t) {
			walk(child)
		}
	}
	walk(t)
	return found
}

// serviceInfo is one label this file knows: a service, or a resource module keyed by
// its identity (design.md#module-label).
type serviceInfo struct {
	defaultLayer string
	typ          types.Type
	span         syntax.Span
	// hostFree holds when the default reaches no host: no foreign import, and no
	// label whose default does. A test builds only such a default (grammar.md S24).
	hostFree bool
}

// moduleRead reports whether a layer's R and value are those of a namespace read,
// `Ns` used as a value (design.md#namespace-imports): R is one module label and the
// value holds exactly that module's members. A layer's value is keyed by the labels
// it gives, and no label is a member's name, so a layer never has this shape. It
// gives the module's name as this file writes it.
func (c *Checker) moduleRead(requirements, output types.Type) (string, bool) {
	row, ok := c.u.Resolve(requirements).(types.RowExtend)
	if !ok || !types.IsModuleLabel(row.Label) || !types.Equal(c.u.Resolve(row.Tail()), types.RowEmpty{}) {
		return "", false
	}
	service, ok := c.services[row.Label]
	if !ok {
		return "", false
	}
	members, _ := serviceSurface(c.declaredSurface(row.Label, service))
	record, ok := c.u.Resolve(output).(types.RecordType)
	if !ok {
		return "", false
	}
	var labels []string
	for extend, ok := c.u.Resolve(record.Row()).(types.RowExtend); ok; extend, ok = c.u.Resolve(extend.Tail()).(types.RowExtend) {
		labels = append(labels, extend.Label)
	}
	if len(labels) != len(members) {
		return "", false
	}
	for _, member := range members {
		if !slices.Contains(labels, member.Label) {
			return "", false
		}
	}
	return c.labelName(row.Label), true
}
