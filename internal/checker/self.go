package checker

import (
	"quill/internal/syntax"
	"quill/internal/types"
)

// A module writes its own label as Self, keyed by the module's path as an importer's
// namespace name is (design.md#self). A record literal key `Self` needs nothing more.
// The shorthand `{ Self }` in a type stands for the module's surface, and the surface
// is the module's members, which member inference finds only once their bodies are
// typed. So a value whose signature writes the shorthand, and each value that reads
// one, is typed after every other value, and the surface is resolved between the two.

// selfOrder is order with each group that holds a value writing `{ Self }` in its
// signature, a value over the module's own label (moduleMembers.overLabel), or a value
// reading either, moved to the end, both parts in their order.
// No early group reads a late one, so the result is still a dependency order. at is
// the index of the first late group, and late names the values in the late groups.
func (c *Checker) selfOrder(declarations []syntax.Decl, order [][]int) (ordered [][]int, at int, late map[string]bool) {
	late = map[string]bool{}
	c.state.overLabel = c.classifyMembers(declarations).overLabel
	for _, declaration := range declarations {
		if name, _, ok := valueDeclName(declaration); ok && (writesSelf(c.signatureOf(name)) || c.state.overLabel[name]) {
			late[name] = true
		}
	}
	if len(late) == 0 {
		return order, len(order), late
	}
	for changed := true; changed; {
		changed = false
		for _, declaration := range declarations {
			name, body, ok := valueDeclName(declaration)
			if !ok || late[name] {
				continue
			}
			for _, ref := range references(body, nil) {
				if late[ref.name] {
					late[name] = true
					changed = true
					break
				}
			}
		}
	}
	var early, deferred [][]int
	for _, group := range order {
		moved := false
		for _, i := range group {
			if name, _, ok := valueDeclName(declarations[i]); ok && late[name] {
				moved = true
			}
		}
		if moved {
			deferred = append(deferred, group)
		} else {
			early = append(early, group)
		}
	}
	return append(early, deferred...), len(early), late
}

// resolveSelf makes the module's own label known to its own code, once each value
// that does not reach `{ Self }` is typed: the surface its members give, under the
// module's path. Each late signature then holds that surface where it wrote the
// shorthand. A module with no member leaves the shorthand unresolved, and
// refuseSelfWithoutMembers reports it.
func (c *Checker) resolveSelf(file *syntax.File, checked map[int]Binding, late map[string]bool) {
	c.state.members = c.inferMembers(file.Declarations[len(c.core):])
	var bindings []Binding
	for i, declaration := range file.Declarations {
		switch declaration.(type) {
		case *syntax.ValueDecl, *syntax.RecDecl:
			if binding, typed := checked[i]; typed {
				bindings = append(bindings, binding)
			}
		}
	}
	surface, _ := c.moduleSurface(file, bindings)
	if surface == nil {
		return
	}
	c.services[c.file] = serviceInfo{typ: surface}
	declared := c.declaredSurface(c.file, c.services[c.file])
	var swap func(types.Type) types.Type
	swap = func(t types.Type) types.Type {
		if isSelfPlaceholder(t) {
			return declared
		}
		return c.rebuild(t, swap)
	}
	for name := range late {
		own := c.own(name)
		if own == nil || !writesSelf(own.signature) {
			continue
		}
		own.signature = swap(own.signature)
		if object := c.objectOf(name); object != nil {
			if object.scheme != nil {
				object.scheme = &types.Qualified{Type: swap(object.scheme.Type), Predicates: object.scheme.Predicates}
			}
			if object.typ != nil {
				object.typ = swap(object.typ)
			}
		}
	}
}

// refuseSelfWithoutMembers reports S15 for each Self in a module with no member,
// which has no label to write: a record key in a value, and each signature whose
// shorthand stayed unresolved. A late member reads Self's surface while it is part of
// that surface, so it is refused too: one that reads a value writing `{ Self }`, and
// one that reads a value over the module's own label.
func (c *Checker) refuseSelfWithoutMembers(file *syntax.File, late map[string]bool) {
	public := publicNames(file)
	spans := map[string]syntax.Span{}
	for _, declaration := range file.Declarations {
		switch d := declaration.(type) {
		case *syntax.TypeSig:
			spans[d.Name] = d.Span
		case *syntax.ValueDecl:
			if _, signed := spans[d.Name]; !signed {
				spans[d.Name] = d.Span
			}
		case *syntax.RecDecl:
			if _, signed := spans[d.Name]; !signed {
				spans[d.Name] = d.Span
			}
		}
	}
	for name := range c.state.members.members {
		if public[name] && late[name] {
			c.report(spans[name], name, "S15: "+name+" is a member of this module and reads a value that writes Self or calls this module's own members through its label, so it would be part of the surface it reads", nil, nil)
		}
	}
	if c.hasLabel(file) {
		return
	}
	// One report for each Self the module writes in a signature, or else for each it
	// writes in a value.
	const message = "S15: Self names this module's own label, and this module has no members, so it has no label to write"
	reported := false
	for _, declaration := range file.Declarations[len(c.core):] {
		if sig, ok := declaration.(*syntax.TypeSig); ok && writesSelf(c.signatureOf(sig.Name)) {
			c.report(sig.Span, sig.Name, message, nil, nil)
			reported = true
		}
	}
	if !reported {
		for _, span := range c.state.selfKeys {
			c.report(span, syntax.SelfName, message, nil, nil)
		}
	}
}

// refuseLayerExport reports S37 for a pub value named `layer`: an importer writes
// `Ns.layer` for a module's default layer, so the name has that one meaning in every
// module, also in one with no member, which may gain one later
// (design.md#namespace-imports).
func (c *Checker) refuseLayerExport(file *syntax.File) {
	for _, declaration := range file.Declarations[len(c.core):] {
		spans := []syntax.Span{}
		switch d := declaration.(type) {
		case *syntax.TypeSig:
			if d.Public && d.Name == moduleLayerField {
				spans = append(spans, d.Span)
			}
		case *syntax.ValueDecl:
			if d.Public && d.Name == moduleLayerField {
				spans = append(spans, d.Span)
			}
		case *syntax.RecDecl:
			if d.Public && d.Name == moduleLayerField {
				spans = append(spans, d.Span)
			}
		case *syntax.FactDecl:
			if d.Public && d.Name == moduleLayerField {
				spans = append(spans, d.Span)
			}
		case *syntax.ForeignDecl:
			for _, member := range d.Members {
				if d.Public && member.Name == moduleLayerField {
					spans = append(spans, member.Span)
				}
			}
		}
		if len(spans) > 0 {
			c.report(spans[0], moduleLayerField, "S37: an importer writes Ns.layer for a module's default layer, so no module exports a value named layer; rename it", nil, nil)
			return
		}
	}
}

// hasLabel reports whether the module is a resource module: it has a pub member, with
// or without a body (design.md#module-label).
func (c *Checker) hasLabel(file *syntax.File) bool {
	if len(c.state.members.bodiless) > 0 {
		return true
	}
	public := publicNames(file)
	for name := range c.state.members.members {
		if public[name] {
			return true
		}
	}
	return false
}

// writesSelf reports whether t holds the parser's placeholder for `{ Self }`.
func writesSelf(t types.Type) bool {
	if t == nil {
		return false
	}
	if isSelfPlaceholder(t) {
		return true
	}
	for _, child := range typeChildren(t) {
		if writesSelf(child) {
			return true
		}
	}
	return false
}

func isSelfPlaceholder(t types.Type) bool {
	placeholder, ok := t.(types.Apply)
	return ok && placeholder.Con.Module == types.ModuleLabelModule && placeholder.Con.Name == syntax.SelfName
}
