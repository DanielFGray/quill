package emit

import (
	"strconv"
	"strings"

	"quill/internal/checker"
	"quill/internal/types"
)

// mutualGroup is a recursive group the emitter can run as one loop. Every call
// from a member of the group to a member of the group is a saturated tail call,
// so each becomes a jump rather than a JavaScript frame: the whole group emits as
// one function over a slot per distinct parameter name, plus one wrapper per
// member for its callers outside the group.
//
// This is the mutual case of "self tail calls become loops"
// (design.md#stack-safe-recursion). A self call is one member; a group is several.
type mutualGroup struct {
	// names lists the members in tag order.
	names []string
	// tags maps a member to its switch case.
	tags map[string]int
	// params maps a member to its own parameter names.
	params       map[string][]string
	dictionaries map[string][]string
	// predicates maps a member to its constraints, for the host contract
	// written above its wrapper (design.md#js-callers-get-plain-functions).
	predicates      map[string][]types.Predicate
	dictionarySlots []string
	// bodies maps a member to its body with transparent local aliases resolved
	// to the member they denote. The planner checked this representation and
	// the driver emits it, so the two share one resolved-call representation
	// and cannot disagree about what a call means.
	bodies map[string]checker.Expr
	// memberSlots maps a member to the slots its parameters live in, in the
	// member's own parameter order. A jump assigns these.
	memberSlots map[string][]string
	// slots is one variable per distinct parameter name. Every name is a temp,
	// so no source binding can shadow a slot: a match arm that binds a name the
	// callee also uses must not be able to hide the slot the jump writes.
	slots []string
	// tag is the driver's case variable, and driver is the driver's name.
	tag    string
	driver string
}

// memberCall matches a saturated call to any member of the group.
//
// A callee whose name a local binding shadows is a different function, and the
// caller says so through the emitter's scope: matching on the name alone turned
// `let f = (x) -> 42 in f(n)` into a jump to the member f.
func (g *mutualGroup) memberCall(e *emitter, x checker.Expr) (tag int, member string, args []checker.Expr, dictionaries []checker.DictionaryArgument, ok bool) {
	call, isCall := x.(*checker.Call)
	if !isCall {
		return 0, "", nil, nil, false
	}
	fn, isName := call.Function.(*checker.Name)
	if !isName {
		return 0, "", nil, nil, false
	}
	if e.locals[fn.Text] {
		return 0, "", nil, nil, false
	}
	tag, found := g.tags[fn.Text]
	if !found {
		return 0, "", nil, nil, false
	}
	if len(call.Arguments) != len(g.params[fn.Text]) {
		return 0, "", nil, nil, false
	}
	return tag, fn.Text, call.Arguments, call.Function.Info().Dictionaries, true
}

// mutualDriver plans a promised group as one driver loop, or reports nil when the
// group needs no driver and must be emitted member by member.
//
// A group of one member needs no driver: a self tail call is already a loop. A
// group the checker promised needs one: its members call each other, so neither
// has a self call and both would otherwise be plain calls on the host stack. A
// promised group the emitter cannot plan is refused, because emitting it as
// calls would break a promise the author was told the language keeps.
func (e *emitter) mutualDriver(program *checker.Program, group []string,
	bindings map[string]checker.Binding) *mutualGroup {
	if len(group) < 2 {
		return nil
	}
	if !program.BoundedGroups[group[0]] {
		return nil
	}
	plan := e.mutualPlan(group, bindings)
	if plan == nil {
		refuse("a let bounded group was accepted by the checker and cannot be emitted "+
			"as one loop: %s", strings.Join(group, ", "))
	}
	return plan
}

// mutualPlan reports whether a group can run as one loop, and how.
//
// A group qualifies when it has more than one member, every member is a plain
// function, no member is Effect-typed (those run on the runtime's trampoline) or
// already lifted by the linear rest rewrite, and every call from a member to a
// member is a saturated tail call. One non-tail call disqualifies the group,
// because a frame would have to be held across it.
func (e *emitter) mutualPlan(group []string, bindings map[string]checker.Binding) *mutualGroup {
	if len(group) < 2 {
		return nil
	}
	members := make(map[string]bool, len(group))
	for _, name := range group {
		members[name] = true
	}
	params := make(map[string][]string, len(group))
	dictionaries := make(map[string][]string, len(group))
	predicates := make(map[string][]types.Predicate, len(group))
	dictionaryCount := 0
	for _, name := range group {
		bind, ok := bindings[name]
		if !ok || bind.Value == nil {
			return nil
		}
		if _, isLambda := bind.Value.(*checker.Lambda); !isLambda {
			return nil
		}
		if isEffectType(bind.Type) {
			return nil
		}
		if _, lifted := e.linear[name]; lifted {
			return nil
		}
		own, _ := lambdaChain(bind.Value)
		params[name] = own
		dictionaries[name] = make([]string, len(bind.Dictionaries))
		predicates[name] = bind.Dictionaries
		if len(bind.Dictionaries) > dictionaryCount {
			dictionaryCount = len(bind.Dictionaries)
		}
	}
	// A call through a transparent local alias is the same direct call, so
	// the planner resolves aliases before checking tail positions, and the
	// driver emits the resolved bodies. Checking one representation and
	// emitting another would let the two disagree.
	//
	// Locals that reuse a member's name are renamed first: substituting an
	// alias with the member's name is unsound where a later local hides it,
	// because the new text would point at the local instead.
	bodies := make(map[string]checker.Expr, len(group))
	for _, name := range group {
		_, body := lambdaChain(bindings[name].Value)
		resolved := checker.ResolveMemberAliases(checker.UniquifyLocals(body, members, e.temp), members, params[name])
		bodies[name] = resolved
		scope := checker.NewScope(nil)
		for _, param := range params[name] {
			scope = scope.Extend([]string{param})
		}
		if !tailCallsOnly(resolved, members, params, true, scope) {
			return nil
		}
	}
	plan := &mutualGroup{
		names:           append([]string(nil), group...),
		params:          params,
		dictionaries:    dictionaries,
		predicates:      predicates,
		dictionarySlots: make([]string, dictionaryCount),
		bodies:          bodies,
		tags:            make(map[string]int, len(group)),
		memberSlots:     make(map[string][]string, len(group)),
	}
	for i := range plan.dictionarySlots {
		plan.dictionarySlots[i] = e.temp("dict")
	}
	seen := map[string]string{}
	for tag, name := range group {
		plan.tags[name] = tag
		for _, param := range params[name] {
			slot, found := seen[param]
			if !found {
				slot = e.temp("p")
				seen[param] = slot
				plan.slots = append(plan.slots, slot)
			}
			plan.memberSlots[name] = append(plan.memberSlots[name], slot)
		}
	}
	plan.tag = e.temp("tag")
	plan.driver = e.temp("rec")
	return plan
}

// tailCallsOnly reports whether every call in x to a member of the group is a
// saturated call in tail position. tail says whether x is in its parent's result
// position, so a call that is the returned value qualifies and a call whose
// result is used does not.
//
// Calls resolve by scope, never by name: a call to a local that shadows a
// member is a different function. scope carries the names bound around x — the
// member's own parameters, then each lambda, match arm and sequential let or do
// binding the walk passes under.
func tailCallsOnly(x checker.Expr, members map[string]bool, params map[string][]string, tail bool, scope *checker.Scope) bool {
	if x == nil {
		return true
	}
	switch n := x.(type) {
	case *checker.Call:
		if fn, ok := n.Function.(*checker.Name); ok {
			if target, isMember := scope.Resolve(fn.Text, members); isMember {
				if !tail || len(n.Arguments) != len(params[target]) {
					return false
				}
			}
		}
		if !tailCallsOnly(n.Function, members, params, false, scope) {
			return false
		}
		for _, arg := range n.Arguments {
			if !tailCallsOnly(arg, members, params, false, scope) {
				return false
			}
		}
	case *checker.Lambda:
		// A nested lambda is a value, not a tail call: the member returns the
		// closure, and a call inside its body runs when the closure is invoked,
		// so it is never in the member's tail position.
		return tailCallsOnly(n.Body, members, params, false, scope.Extend(n.Parameters))
	case *checker.Construct:
		return fieldsTailCallsOnly(n.Fields, members, params, scope)
	case *checker.Record:
		return fieldsTailCallsOnly(n.Fields, members, params, scope)
	case *checker.Update:
		if !tailCallsOnly(n.Base, members, params, false, scope) {
			return false
		}
		return fieldsTailCallsOnly(n.Fields, members, params, scope)
	case *checker.Select:
		// The field read is work after the call, so a call in the receiver is not
		// a tail call.
		return tailCallsOnly(n.Value, members, params, false, scope)
	case *checker.Unary:
		// The negation applies after the call, so a call in the operand is not a
		// tail call.
		return tailCallsOnly(n.Operand, members, params, false, scope)
	case *checker.Binary:
		return tailCallsOnly(n.Left, members, params, false, scope) && tailCallsOnly(n.Right, members, params, false, scope)
	case *checker.If:
		return tailCallsOnly(n.Condition, members, params, false, scope) &&
			tailCallsOnly(n.Then, members, params, tail, scope) &&
			tailCallsOnly(n.Else, members, params, tail, scope)
	case *checker.Match:
		if !tailCallsOnly(n.Value, members, params, false, scope) {
			return false
		}
		for _, arm := range n.Arms {
			if !tailCallsOnly(arm.Body, members, params, tail, scope.Extend(arm.Pattern.BoundNames())) {
				return false
			}
		}
	case *checker.Do:
		inner := scope
		for i, step := range n.Steps {
			if !tailCallsOnly(step.Value, members, params, tail && i == len(n.Steps)-1, inner) {
				return false
			}
			if step.Name != "" {
				inner = inner.Extend([]string{step.Name})
			}
		}
	case *checker.Let:
		inner := scope
		for _, binding := range n.Bindings {
			if !tailCallsOnly(binding.Value, members, params, false, inner) {
				return false
			}
			inner = inner.Extend([]string{binding.Name})
		}
		return tailCallsOnly(n.Body, members, params, tail, inner)
	case *checker.Provide:
		return tailCallsOnly(n.LayersExpr, members, params, false, scope) && tailCallsOnly(n.Body, members, params, tail, scope)
	case *checker.Array:
		for _, element := range n.Elements {
			if !tailCallsOnly(element.Value, members, params, false, scope) {
				return false
			}
		}
	case *checker.Tuple:
		for _, element := range n.Elements {
			if !tailCallsOnly(element, members, params, false, scope) {
				return false
			}
		}
	}
	return true
}

func fieldsTailCallsOnly(fields []checker.RecordField, members map[string]bool, params map[string][]string, scope *checker.Scope) bool {
	for _, field := range fields {
		if !tailCallsOnly(field.Value, members, params, false, scope) {
			return false
		}
	}
	return true
}

// emitMutual writes the merged driver and one wrapper per member. The driver
// comes first because a wrapper closes over it.
func (e *emitter) emitMutual(plan *mutualGroup) {
	oldDictionaryParams := e.dictionaryParams
	defer func() { e.dictionaryParams = oldDictionaryParams }()
	header := append(append([]string{plan.tag}, plan.dictionarySlots...), plan.slots...)
	e.f("const %s = (%s) => {\n", plan.driver, join(header))
	e.str("  for (;;) {\n")
	e.str("    switch (" + plan.tag + ") {\n")
	for tag, name := range plan.names {
		e.f("      case %d: {\n", tag)
		loop := tailContext{mutual: plan}
		activeDictionaries := make([]string, len(plan.dictionaries[name]))
		for i, slot := range plan.dictionarySlots[:len(activeDictionaries)] {
			activeDictionaries[i] = e.fresh("dictcap")
			e.f("        const %s = %s;\n", activeDictionaries[i], slot)
		}
		e.dictionaryParams = activeDictionaries
		e.stack = append(e.stack, loop)
		// The pop is here, not in a defer: every case is one member of the same
		// driver, and a defer would run at the end of emitMutual, so the next
		// member's body would still see this member's loop context on the stack.
		// The body is the planner's resolved representation, with transparent
		// aliases already replaced by the member they denote.
		body := plan.bodies[name]
		// The member's parameters are read from the slots, and a jump writes a
		// slot, never a name the body could have shadowed. rewriteNames tracks
		// match-arm and lambda bindings, so a reference to a shadowed name is
		// left alone and only a free parameter reference becomes a slot read.
		subst := map[string]string{}
		for i, param := range plan.params[name] {
			subst[param] = plan.memberSlots[name][i]
		}
		// A parameter a nested closure reads is captured by value, not by slot. The
		// closure runs when it is called, which is after the jump that reused the
		// slot, so reading the slot would give the closure the next member's
		// parameters. Binding the parameter to a temporary at the top of the case,
		// the way captureClosureParams does for a self tail call, is what keeps it.
		var captured []string
		for _, param := range closureReads(body, plan.params[name]) {
			temp := e.temp("cap")
			captured = append(captured, "const "+temp+" = "+subst[param]+";")
			subst[param] = temp
		}
		for _, stmt := range captured {
			e.str("        " + stmt + "\n")
		}
		stmts, _ := e.stmts(rewriteNames(body, subst), &loop)
		for _, stmt := range stmts {
			e.str("        " + stmt + "\n")
		}
		e.str("      }\n")
		e.stack = e.stack[:len(e.stack)-1]
	}
	e.str("    }\n")
	e.str("  }\n")
	e.str("};\n")

	for _, name := range plan.names {
		e.str("\n")
		e.str(dictionaryContract(name, plan.predicates[name]))
		params := make([]string, len(plan.dictionaries[name]))
		for i := range params {
			params[i] = e.fresh("dictarg")
		}
		all := append(append([]string(nil), params...), plan.params[name]...)
		dictionaryArgs := ""
		if len(plan.dictionarySlots) > 0 {
			arguments := append([]string(nil), params...)
			for len(arguments) < len(plan.dictionarySlots) {
				arguments = append(arguments, "undefined")
			}
			dictionaryArgs = ", " + strings.Join(arguments, ", ")
		}
		e.str(e.bindingHead(name))
		e.f("(%s) => %s(%d%s%s);\n",
			join(all), plan.driver, plan.tags[name], dictionaryArgs, wrapperArgs(plan, name))
	}
}

// closureReads lists the parameters of a member that a lambda nested in its body
// reads. A reference to one of these outlives the jump that overwrites its slot:
// the lambda reads it when it is called, not where it was written.
//
// Only a lambda below the member's own parameter list counts. That list is the
// member's parameters, and its body reads them by definition. Each lambda is
// read in the scope around it, so a parameter a nested binder rebinds is not
// captured.
func closureReads(body checker.Expr, params []string) []string {
	var read []string
	seen := map[string]bool{}
	checker.ForEachLambdaFree(body, nil, func(_ *checker.Lambda, free map[string]bool) {
		for _, param := range params {
			if free[param] && !seen[param] {
				seen[param] = true
				read = append(read, param)
			}
		}
	})
	return read
}

// wrapperArgs lists the arguments a wrapper passes to the driver, in the
// driver's slot order. A slot the member does not take is undefined: the driver
// ignores it, and the member's own case never reads it.
func wrapperArgs(plan *mutualGroup, member string) string {
	owned := map[string]bool{}
	for _, slot := range plan.memberSlots[member] {
		owned[slot] = true
	}
	var parts []string
	for _, slot := range plan.slots {
		if owned[slot] {
			parts = append(parts, slotNameFor(plan, member, slot))
		} else {
			parts = append(parts, "undefined")
		}
	}
	return ", " + join(parts)
}

// slotNameFor is the wrapper's own parameter that feeds a slot. The wrapper's
// parameters are the member's source names, in the member's order.
func slotNameFor(plan *mutualGroup, member, slot string) string {
	for i, own := range plan.memberSlots[member] {
		if own == slot {
			return plan.params[member][i]
		}
	}
	return "undefined"
}

func join(names []string) string {
	out := ""
	for i, name := range names {
		if i > 0 {
			out += ", "
		}
		out += name
	}
	return out
}

// mutualJump is a tail call to a member of the group: set the case, write the
// callee's slots, and run the switch again. Nothing is pushed.
//
// Every argument is read into its own temporary before any slot is written. A
// caller reads its parameters through the same slots the callee writes, so
// other(b, a) written as `p0 = p1; p1 = p0` would clobber the first value
// before the second assignment reads it. Binding each argument first makes the
// reads all happen in source order and the writes happen after.
func (e *emitter) mutualJump(plan *mutualGroup, tag int, member string, args []checker.Expr, sources []checker.DictionaryArgument) []string {
	var out []string
	dictionaryValues := make([]string, len(plan.dictionarySlots))
	dictionaryTemps := make([]string, len(plan.dictionarySlots))
	for i := range dictionaryValues {
		if i < len(sources) {
			dictionaryValues[i] = e.dictionaryValue(sources[i])
		} else {
			dictionaryValues[i] = plan.dictionarySlots[i]
		}
		dictionaryTemps[i] = e.fresh("dictarg")
		out = append(out, "const "+dictionaryTemps[i]+" = "+dictionaryValues[i]+";")
	}
	values := make([]string, len(args))
	argumentTemps := make([]string, len(args))
	argumentStatements := make([][]string, len(args))
	for i, arg := range args {
		var statements []string
		values[i] = e.jsWith(arg, &statements)
		argumentStatements[i] = statements
		argumentTemps[i] = e.fresh("arg")
	}
	for i := range args {
		out = append(out, argumentStatements[i]...)
		out = append(out, "const "+argumentTemps[i]+" = "+values[i]+";")
	}
	for i, slot := range plan.dictionarySlots {
		out = append(out, slot+" = "+dictionaryTemps[i]+";")
	}
	for i, slot := range plan.memberSlots[member] {
		out = append(out, slot+" = "+argumentTemps[i]+";")
	}
	out = append(out, plan.tag+" = "+strconv.Itoa(tag)+";")
	return append(out, "continue;")
}
