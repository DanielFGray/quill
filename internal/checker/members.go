package checker

import (
	"quill/internal/syntax"
	"quill/internal/types"
)

// moduleMembers is which top-level values of one module belong to its service
// (design.md#module-members, design.md#build-steps).
type moduleMembers struct {
	// members holds every top-level value that touches a foreign import or reads
	// module state, directly or through another value of the module. An export in
	// it is a member of the module's service; a private one is a function the
	// members share.
	members map[string]bool
	// buildSteps holds each top-level `name <- effect`. What a build step makes is
	// module state.
	buildSteps map[string]bool
	// loadsState holds each top-level value that is not a function and whose
	// evaluation uses a Ref or a Map, calls a foreign member or reads a build step. S35
	// refuses it: only a build step makes state (design.md#build-steps).
	loadsState map[string]bool
	// bodiless holds each pub signature with no value: a member that only a provide or
	// the host supplies, so the module has no default (design.md#bodiless-member).
	bodiless map[string]bool
}

// memberValue is one top-level value as member inference reads it.
type memberValue struct {
	function bool
	refs     []reference
}

// inferMembers classifies the file's top-level values. It reads the syntax, the
// identity each name means, and the type of each top-level do block, so it runs
// after the bodies are inferred.
func (c *Checker) inferMembers(declarations []syntax.Decl) moduleMembers {
	values := map[string]memberValue{}
	var order []string
	for _, declaration := range declarations {
		switch declaration.(type) {
		case *syntax.ValueDecl, *syntax.RecDecl, *syntax.BuildStepDecl:
		default:
			continue
		}
		name, body, _ := valueDeclName(declaration)
		if _, seen := values[name]; seen {
			continue
		}
		order = append(order, name)
		refs := references(body, nil)
		if _, block := body.(*syntax.DoExpr); block && c.isEffectValue(name) {
			// A top-level do block of type Effect, such as a layer, runs none of its steps
			// when it is bound (design.md#build-steps), so what it references is deferred,
			// as a lambda body's references are. A do block of another monad runs its
			// first step when it is evaluated, as references reads it.
			refs = referencesAt(body, nil, true)
		}
		values[name] = memberValue{function: isFunctionDecl(declaration), refs: refs}
	}
	result := moduleMembers{members: map[string]bool{}, buildSteps: map[string]bool{}, loadsState: map[string]bool{}, bodiless: map[string]bool{}}
	for _, declaration := range declarations {
		if step, ok := declaration.(*syntax.BuildStepDecl); ok {
			result.buildSteps[step.Name] = true
		}
	}
	for _, signature := range bodilessSignatures(declarations) {
		if signature.Public {
			result.members[signature.Name] = true
			result.bodiless[signature.Name] = true
		}
	}
	for _, name := range order {
		if v := values[name]; !v.function && !result.buildSteps[name] && c.makesState(v.refs, result.buildSteps) {
			result.loadsState[name] = true
		}
	}
	for changed := true; changed; {
		changed = false
		for _, name := range order {
			v := values[name]
			if !result.members[name] && c.touchesService(v.refs, result) {
				result.members[name] = true
				changed = true
			}
		}
	}
	return result
}

// isEffectValue reports whether the top-level value name has an Effect type.
func (c *Checker) isEffectValue(name string) bool {
	typ, known := c.valueType(name)
	if !known {
		return false
	}
	_, _, _, isEffect := types.EffectParts(c.u.Resolve(typ))
	return isEffect
}

// makesState reports whether a value whose references are refs makes or reads
// module state when it is evaluated: it calls a foreign member, uses a Ref or a
// Map, the two mutable core types, or reads a build step, before any lambda defers
// the reference.
func (c *Checker) makesState(refs []reference, buildSteps map[string]bool) bool {
	for _, ref := range refs {
		if ref.deferred {
			continue
		}
		if (ref.call && c.isAuthority(ref.name)) || buildSteps[ref.name] || c.scope.id(ref.name) == CoreRefDeclarationID || c.scope.id(ref.name) == CoreMapDeclarationID {
			return true
		}
	}
	return false
}

// touchesService reports whether a value whose references are refs reads a
// foreign member, a build step, or a value of the module that does.
func (c *Checker) touchesService(refs []reference, known moduleMembers) bool {
	for _, ref := range refs {
		if c.isAuthority(ref.name) || known.buildSteps[ref.name] || known.members[ref.name] {
			return true
		}
	}
	return false
}

// isAuthority reports whether name means a member of an `import foreign` or
// `import runtime` block of this module or of a module it imports, not marked
// `pure` and not of the core (design.md#foreign-is-authority).
func (c *Checker) isAuthority(name string) bool {
	id, ok := c.scope.lookup(name)
	if !ok || id.Module == coreModule {
		return false
	}
	owner := c.ownerOf(id.Module)
	if owner == nil {
		return false
	}
	binding := owner.hostValue(id)
	return binding != nil && !binding.Pure
}

// declareBodilessMembers declares each pub signature with no value as a member of
// the module's service that has no default, and refuses each private one (S32): a
// private signature with no value states the type of nothing, and nothing could
// supply it (design.md#bodiless-member).
func (c *Checker) declareBodilessMembers(declarations []syntax.Decl) {
	for _, signature := range bodilessSignatures(declarations) {
		if !signature.Public {
			c.report(signature.Span, signature.Name, "S32: the signature of "+signature.Name+" has no value; write "+signature.Name+" = ... after it, or make it a pub member that a provide or the host supplies", nil, nil)
			continue
		}
		c.declare(signature.Name, signature.Span, c.file)
	}
}

// refuseNonEffectMembers reports S31 for each exported member whose result is not
// an Effect. A call of a member puts its module's label in the caller's R, and
// only an Effect has an R for the label to sit in (design.md#module-members). It
// reports S35 for a top-level value that makes or reads module state when the
// module loads: only a build step makes state, and members reach it
// (design.md#build-steps).
func (c *Checker) refuseNonEffectMembers(file *syntax.File) {
	public := publicNames(file)
	for _, declaration := range file.Declarations[len(c.core):] {
		name, span, ok := memberDeclaration(declaration)
		if _, signature := declaration.(*syntax.TypeSig); signature && !c.state.members.bodiless[name] {
			continue
		}
		if ok && c.state.members.loadsState[name] {
			c.report(span, name, "S35: "+name+" uses a Ref or a Map, calls a foreign member or reads a build step when the module loads; make the state in a build step, such as "+name+" <- ok(Ref.new(0)) or "+name+" <- sync(() -> f(x)), and reach it through members", nil, nil)
			continue
		}
		if !ok || !public[name] || !c.state.members.members[name] {
			continue
		}
		typ, known := c.valueType(name)
		if !known || c.returnsEffect(typ) {
			continue
		}
		c.report(span, name, "S31: "+name+" touches a foreign import or module state, so it is a member of its module's service, and a member returns an Effect; its type is "+c.print(c.u.Resolve(typ))+". Enter Effect with sync or trySync, or mark the export private", nil, nil)
	}
}

// returnsEffect reports whether typ is an Effect, or a function whose final result is.
func (c *Checker) returnsEffect(typ types.Type) bool {
	typ = c.u.Resolve(typ)
	if function, ok := typ.(types.Func); ok {
		return c.returnsEffect(function.Result())
	}
	_, _, _, ok := types.EffectParts(typ)
	return ok
}

// memberDeclaration is the name and span of a declaration that can be a member: a
// value, a recursive value, or a signature, which is a member only when no value
// follows it.
func memberDeclaration(declaration syntax.Decl) (string, syntax.Span, bool) {
	switch d := declaration.(type) {
	case *syntax.ValueDecl:
		return d.Name, d.Span, true
	case *syntax.RecDecl:
		return d.Name, d.Span, true
	case *syntax.TypeSig:
		return d.Name, d.Span, true
	}
	return "", syntax.Span{}, false
}
