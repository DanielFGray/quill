package emit

import (
	"strconv"
	"strings"

	"quill/internal/checker"
	"quill/internal/syntax"
	"quill/internal/types"
)

// OptimizationSite describes a recursive array operation that keeps its
// source-level allocation or copy behavior.
type OptimizationSite struct {
	Function string
	Span     syntax.Span
	Reason   string
}

// An arrayOffset is a position in an array the worker is consuming: the index
// variable it reads from, plus a constant step from it. The zero value is the
// start of the array.
//
// The offset is a value and never text, so every place that reads or builds one
// renders it through value or operand. An offset spliced into a length test
// needs operand, because `p.length - i + 1 === 0` reads as
// `(p.length - i) + 1 === 0` and tests the wrong count.
type arrayOffset struct {
	base string
	step int
}

// noOffset is the start of an array, where every offset begins.
var noOffset = arrayOffset{}

// value renders the offset where it stands alone: a subscript, a call argument,
// or the right side of an assignment.
func (o arrayOffset) value() string {
	switch {
	case o.base == "":
		return strconv.Itoa(o.step)
	case o.step == 0:
		return o.base
	default:
		return o.base + " + " + strconv.Itoa(o.step)
	}
}

// operand renders the offset as one operand of a surrounding expression, so a
// step cannot reach the operator the emitter did not mean it to.
func (o arrayOffset) operand() string {
	if o.base == "" || o.step == 0 {
		return o.value()
	}
	return "(" + o.value() + ")"
}

// advance moves the offset k positions along the same array.
func (o arrayOffset) advance(k int) arrayOffset {
	return arrayOffset{base: o.base, step: o.step + k}
}

type linearPlan struct {
	params      []string
	body        checker.Expr
	handled     map[*checker.Match]bool
	arrayParams []string
	build       bool
	nonTail     bool
}

// offsets names one loop variable per consumed array parameter. Each variable
// holds that parameter's read position, so a second consumed parameter carries
// its own offset and the two advance independently.
func (p linearPlan) offsets(e *emitter) map[string]arrayOffset {
	offsets := make(map[string]arrayOffset, len(p.arrayParams))
	for _, param := range p.arrayParams {
		offsets[param] = arrayOffset{base: e.temp("offset")}
	}
	return offsets
}

// linearFunction keeps source arity on the wrapper and holds offsets and output
// in local state while its tail loop runs.
func (e *emitter) linearFunction(bind checker.Binding, plan linearPlan) {
	oldDictionaryParams := e.dictionaryParams
	dictionaryParams := make([]string, len(bind.Dictionaries))
	for i := range dictionaryParams {
		dictionaryParams[i] = e.fresh("dictarg")
	}
	e.dictionaryParams = dictionaryParams
	defer func() { e.dictionaryParams = oldDictionaryParams }()
	paramOffsets := plan.offsets(e)
	output := ""
	if plan.build {
		output = e.temp("out")
	}
	allParams := append(append([]string(nil), dictionaryParams...), plan.params...)
	marked := e.stacksafe[bind.Name]
	if marked {
		e.refuseMarkedClosures(bind.Name, plan.body)
	}
	lowering := e.beginDeepLowering(marked)
	e.withLocals(allParams, func() {
		if marked {
			e.str("{\n")
		} else {
			e.f("(%s) => {\n", strings.Join(allParams, ", "))
		}
		for _, param := range plan.arrayParams {
			e.f("  let %s = %s;\n", paramOffsets[param].value(), noOffset.value())
		}
		if output != "" {
			e.f("  const %s = [];\n", output)
		}
		context := tailContext{
			name:         bind.Name,
			params:       plan.params,
			dictionaries: dictionaryParams,
			linear:       true,
			output:       output,
			restOffsets:  map[string]arrayOffset{},
			matchOffsets: map[*checker.Match]arrayOffset{},
			paramOffsets: paramOffsets,
			restArrays:   map[string]string{},
		}
		e.stack = append(e.stack, context)
		oldDictionaryParams, _, dictionaryDeclarations := e.snapshotDictionaries(dictionaryParams)
		stmts, captures, converted := e.loopStmts(plan.body, &context)
		e.dictionaryParams = oldDictionaryParams
		e.stack = e.stack[:len(e.stack)-1]
		if converted {
			e.str("  while (true) {\n")
			for _, declaration := range dictionaryDeclarations {
				e.f("    %s\n", declaration)
			}
			for _, declaration := range captures {
				e.f("    %s\n", declaration)
			}
			for _, stmt := range stmts {
				e.str(indent(stmt, "    "))
			}
			e.str("  }\n  throw new Error(\"unreachable: tail loop\");\n")
		} else {
			for _, declaration := range dictionaryDeclarations {
				e.f("  %s\n", declaration)
			}
			for _, stmt := range stmts {
				e.str(indent(stmt, "  "))
			}
		}
		e.str("}")
	})
	if marked {
		plain, generatorCopy := e.deepForms(bind.Name, allParams, lowering.finish(true))
		e.str(plain)
		e.generatorCopy = generatorCopy
	}
}

// linearTopBinding emits a module-level worker and a wrapper that calls it. The
// worker is module-level because a closure rebuilt on every wrapper call costs
// an allocation per call, and the wrapper keeps the source arity the module's
// own callers see (design.md#arity-from-type, design.md#js-callers-get-plain-functions).
func (e *emitter) linearTopBinding(bind checker.Binding, plan linearPlan) {
	if _, guarded := e.assumedGuard(bind); guarded {
		e.attempt(func() {
			facts := "assumed result facts are"
			if bind.Lemma {
				facts = "claim is"
			}
			refuse("checked build: %s is emitted as a shared loop, and its %s not tested there yet", bind.Name, facts)
		})
	}
	oldDictionaryParams := e.dictionaryParams
	dictionaryParams := make([]string, len(bind.Dictionaries))
	for i := range dictionaryParams {
		dictionaryParams[i] = e.fresh("dictarg")
	}
	e.dictionaryParams = dictionaryParams
	defer func() { e.dictionaryParams = oldDictionaryParams }()
	worker := e.temp("linear")
	paramOffsets := plan.offsets(e)
	workerParams := append(append([]string(nil), dictionaryParams...), plan.params...)
	for _, param := range plan.arrayParams {
		workerParams = append(workerParams, paramOffsets[param].value())
	}
	output := ""
	if plan.build {
		output = e.temp("out")
		workerParams = append(workerParams, output)
	}

	marked := e.stacksafe[bind.Name]
	if marked {
		e.refuseMarkedClosures(bind.Name, plan.body)
		e.f("const %s = ", worker)
	} else {
		e.f("const %s = (%s) => ", worker, strings.Join(workerParams, ", "))
	}
	lowering := e.beginDeepLowering(marked)
	var block bool
	e.withLocals(append(append([]string(nil), dictionaryParams...), plan.params...), func() {
		context := tailContext{
			name: bind.Name, params: plan.params, dictionaries: dictionaryParams, linear: true, worker: worker, output: output,
			restOffsets: map[string]arrayOffset{}, matchOffsets: map[*checker.Match]arrayOffset{},
			paramOffsets: paramOffsets, restArrays: map[string]string{},
		}
		e.stack = append(e.stack, context)
		block = e.blockBody(plan.body)
		e.stack = e.stack[:len(e.stack)-1]
	})
	if marked {
		plain, generatorCopy := e.deepForms(worker, workerParams, lowering.finish(block))
		e.str(plain)
		e.str(";\n" + generatorCopy)
	} else {
		e.str(";\n")
	}
	e.str(e.bindingHead(bind.Name))
	wrapperParams := append(append([]string(nil), dictionaryParams...), plan.params...)
	callArgs := strings.Join(wrapperParams, ", ")
	if marked {
		wrapperParams = append(wrapperParams, "$d")
	}
	e.f("(%s) => %s(%s", strings.Join(wrapperParams, ", "), worker, callArgs)
	for range plan.arrayParams {
		e.str(", " + noOffset.value())
	}
	if output != "" {
		e.str(", []")
	}
	if marked {
		e.str(", $d")
	}
	e.str(");\n")
}

// OptimizationSites reports recursive array sites that the emitter cannot
// lower to a linear worker.
func OptimizationSites(program *checker.Program) []OptimizationSite {
	plans := analyzeLinear(program)
	bindings := map[string]checker.Binding{}
	for _, binding := range program.Bindings {
		bindings[binding.Name] = binding
	}
	var sites []OptimizationSite
	for _, binding := range program.Bindings {
		plan, optimized := plans[binding.Name]
		params, body := lambdaChain(binding.Value)
		if len(params) == 0 {
			continue
		}
		walk(body, func(expr checker.Expr) bool {
			if match, ok := expr.(*checker.Match); ok && isArrayMatch(match) {
				for _, arm := range match.Arms {
					for _, rest := range restPatterns(arm.Pattern) {
						if rest.Binding == nil || !exprReads(arm.Body, rest.Binding.Name) || !hasRecursiveCall(arm.Body, binding.Name, bindings) {
							continue
						}
						if optimized && plan.handled[match] {
							continue
						}
						sites = append(sites, OptimizationSite{
							Function: binding.Name,
							Span:     rest.Span,
							Reason:   restFailureReason(match, body, arm.Body, rest.Binding.Name, binding.Name, params, bindings),
						})
					}
				}
			}
			if array, ok := expr.(*checker.Array); ok {
				for i, element := range array.Elements {
					if !element.Spread || !hasRecursiveCall(element.Value, binding.Name, bindings) {
						continue
					}
					if optimized && plan.build {
						continue
					}
					reason := spreadFailureReason(element.Value, i, len(array.Elements), binding.Name, len(params), bindings)
					sites = append(sites, OptimizationSite{Function: binding.Name, Span: element.Value.Info().Span, Reason: reason})
				}
			}
			return true
		})
	}
	return sites
}

// restFailureReason names the first reason consumingMatch gives up on this rest.
// The order is the order a reader needs: what the scrutinee does, then what the
// call does, then what the rest itself does.
func restFailureReason(match *checker.Match, functionBody, armBody checker.Expr, rest, function string, params []string, bindings map[string]checker.Binding) string {
	scrutinee, ok := match.Value.(*checker.Name)
	if !ok || !contains(params, scrutinee.Text) || !onlyScrutineeUse(functionBody, scrutinee.Text, match) {
		return "scrutinee parameter is used outside the match scrutinee"
	}
	arrayIndex := indexOf(params, scrutinee.Text)
	unsaturated, wrongPosition, mutual := false, false, false
	candidates := maximalCalls(armBody)
	walk(armBody, func(expr checker.Expr) bool {
		name, ok := expr.(*checker.Name)
		if !ok || name.Text != rest {
			return true
		}
		for _, candidate := range candidates {
			for _, arg := range candidate.args {
				if arg != name {
					continue
				}
				if candidate.name != function {
					if isMutualCall(candidate.name, function, bindings) {
						mutual = true
					}
					continue
				}
				if len(candidate.args) != len(params) {
					unsaturated = true
					continue
				}
				if arrayIndex >= len(candidate.args) || candidate.args[arrayIndex] != name {
					wrongPosition = true
				}
			}
		}
		return true
	})
	switch {
	case mutual:
		return "rest is passed through mutual recursion"
	case unsaturated:
		return "self call is not saturated"
	case wrongPosition:
		return "rest is passed at the wrong self-call argument position"
	}
	uses, offsets := restUses(armBody, rest, function, len(params), arrayIndex)
	captured := false
	for name := range lambdaNames(armBody) {
		captured = captured || name.Text == rest
	}
	switch {
	case captured && hasSelfCall(armBody, function, len(params)):
		return "rest is read inside a lambda in an arm that recurses"
	case uses == 0:
		return "rest binding is unused"
	case escapingBranchRecurses(armBody, rest, function, len(params), arrayIndex, bindings):
		return "rest escapes a branch that recurses"
	case uses > offsets:
		return "rest is passed to no self call and no nested match"
	}
	return "rest escapes the recursive call"
}

func spreadFailureReason(expr checker.Expr, index, length int, function string, arity int, bindings map[string]checker.Binding) string {
	call, self := selfCall(expr, function)
	if index != length-1 {
		return "spread is not last in its array literal"
	}
	if self {
		args := call.Arguments
		if len(args) != arity {
			return "self call is not saturated"
		}
		return "recursive spread is not in a tail position"
	}
	if callee := callName(expr); callee != "" && isMutualCall(callee, function, bindings) {
		return "spread call uses mutual recursion"
	}
	return "spread is not a saturated direct self call"
}

func callName(expr checker.Expr) string {
	call, ok := expr.(*checker.Call)
	if !ok {
		return ""
	}
	head := call.Function
	name, ok := head.(*checker.Name)
	if !ok {
		return ""
	}
	return name.Text
}

func hasRecursiveCall(expr checker.Expr, function string, bindings map[string]checker.Binding) bool {
	found := false
	walk(expr, func(node checker.Expr) bool {
		name := callName(node)
		if name == function || isMutualCall(name, function, bindings) {
			found = true
			return false
		}
		return !found
	})
	return found
}

func isMutualCall(callee, function string, bindings map[string]checker.Binding) bool {
	if callee == "" || callee == function {
		return false
	}
	other, ok := bindings[callee]
	if !ok {
		return false
	}
	return containsSelfCall(other.Value, function)
}

func analyzeLinear(program *checker.Program) map[string]linearPlan {
	plans := map[string]linearPlan{}
	bindings := make(map[string]checker.Binding, len(program.Bindings))
	for _, binding := range program.Bindings {
		bindings[binding.Name] = binding
	}
	for _, binding := range program.Bindings {
		params, body := lambdaChain(binding.Value)
		if len(params) == 0 || isEffectType(body.Info().Type) {
			continue
		}
		plan := linearPlan{params: params, body: body, handled: map[*checker.Match]bool{}}
		plan.build = buildingBody(body, binding.Name, len(params))
		byParam := map[string][]*checker.Match{}
		consuming := map[*checker.Match]bool{}
		walk(body, func(expr checker.Expr) bool {
			match, ok := expr.(*checker.Match)
			if !ok || !isArrayMatch(match) {
				return true
			}
			scrutinee, ok := match.Value.(*checker.Name)
			if !ok || !contains(params, scrutinee.Text) {
				return true
			}
			byParam[scrutinee.Text] = append(byParam[scrutinee.Text], match)
			return true
		})
		// A rewrite saves a copy per step, so it pays for itself only where the
		// function recurses. A function that reads a rest and returns has no
		// step to save on.
		if !hasSelfCall(body, binding.Name, len(params)) {
			continue
		}
		for param, matches := range byParam {
			if !parameterUsedOnlyAsMatchScrutinee(body, param) {
				continue
			}
			for _, match := range matches {
				if consumingMatch(match, binding.Name, len(params), indexOf(params, param), bindings) {
					consuming[match] = true
				}
			}
		}
		// An offset names a position in an array the worker reads through, so
		// only a match that consumes one earns its parameter an offset. A
		// parameter a building worker only pushes needs none, and declaring one
		// costs a dead local.
		for _, param := range params {
			for _, match := range byParam[param] {
				if !consuming[match] {
					continue
				}
				plan.handled[match] = true
				if !contains(plan.arrayParams, param) {
					plan.arrayParams = append(plan.arrayParams, param)
				}
			}
		}
		if len(plan.handled) > 0 || plan.build {
			plan.nonTail = hasNonTailSelfCall(body, binding.Name, len(params))
			plans[binding.Name] = plan
		}
	}
	return plans
}

func hasNonTailSelfCall(body checker.Expr, name string, arity int) bool {
	total := 0
	for _, call := range maximalCalls(body) {
		if call.name == name && len(call.args) == arity {
			total++
		}
	}
	return total > len(tailSelfCalls(body, name, arity))
}

// parameterUsedOnlyAsMatchScrutinee reports whether every read of a parameter is
// the scrutinee of a match the worker emits in its own loop. A read inside a
// lambda is not: the lambda is emitted outside the loop, so its match would read
// the whole array from index zero instead of from the worker's offset.
func parameterUsedOnlyAsMatchScrutinee(body checker.Expr, name string) bool {
	valid, uses := true, 0
	captured := lambdaNames(body)
	scrutinees := map[checker.Expr]bool{}
	walk(body, func(expr checker.Expr) bool {
		if candidate, ok := expr.(*checker.Match); ok {
			if source, ok := candidate.Value.(*checker.Name); ok && source.Text == name {
				scrutinees[source] = true
			}
		}
		return true
	})
	walk(body, func(expr checker.Expr) bool {
		ref, ok := expr.(*checker.Name)
		if !ok || ref.Text != name {
			return true
		}
		uses++
		if !scrutinees[expr] || captured[ref] {
			valid = false
		}
		return valid
	})
	return valid && uses > 0
}

// consumingMatch reports whether every rest a match binds reaches no further
// than one offset step, so the match can read its array at an offset instead of
// copying the rest. A rest reaches that bar in two ways: it is the argument at
// the array parameter's position of a saturated self call, or it is the
// scrutinee of a nested array match. A third use, escaping the arm, copies once
// (design.md#arrays) and is allowed only where the arm makes no self call, because an arm
// that both escapes and recurses would copy at every step.
func consumingMatch(match *checker.Match, name string, arity, arrayIndex int, bindings map[string]checker.Binding) bool {
	if arrayIndex < 0 {
		return false
	}
	found := false
	for _, arm := range match.Arms {
		pattern := arm.Pattern
		if pattern.Kind != syntax.ArrayPattern || len(pattern.Elements) == 0 {
			continue
		}
		last := pattern.Elements[len(pattern.Elements)-1]
		if last.Kind != syntax.RestPattern || last.Binding == nil {
			continue
		}
		found = true
		rest := last.Binding.Name
		if referencesIn(arm.Body, rest) == 0 {
			return false
		}
		if escapingBranchRecurses(arm.Body, rest, name, arity, arrayIndex, bindings) {
			return false
		}
	}
	return found
}

// escapingBranchRecurses reports whether a branch that uses a rest any other
// way than as an offset also recurses. Such a branch copies the rest at every
// step it takes, so the rewrite would still be quadratic. A branch that escapes
// and returns copies once (design.md#arrays), which the slice at that use pays for.
func escapingBranchRecurses(body checker.Expr, rest, function string, arity, arrayIndex int, bindings map[string]checker.Binding) bool {
	for _, leaf := range leafBranches(body) {
		uses, offsets := restUses(leaf, rest, function, arity, arrayIndex)
		if uses <= offsets {
			continue
		}
		if hasSelfCall(leaf, function, arity) || escapesToMutual(leaf, rest, function, bindings) {
			return true
		}
	}
	return false
}

// leafBranches returns the expressions left when if, match and let are followed
// to the end. Copies happen one leaf at a time, so each leaf is judged on its
// own.
func leafBranches(body checker.Expr) []checker.Expr {
	switch n := body.(type) {
	case *checker.If:
		return append(leafBranches(n.Then), leafBranches(n.Else)...)
	case *checker.Match:
		var out []checker.Expr
		for _, arm := range n.Arms {
			out = append(out, leafBranches(arm.Body)...)
		}
		return out
	case *checker.Let:
		var out []checker.Expr
		for _, binding := range n.Bindings {
			out = append(out, leafBranches(binding.Value)...)
		}
		return append(out, leafBranches(n.Body)...)
	}
	return []checker.Expr{body}
}

// escapesToMutual reports whether the branch hands the rest to a function that
// calls this one back. That call returns through the branch again, so the copy
// the escape makes repeats at every step.
func escapesToMutual(body checker.Expr, rest, function string, bindings map[string]checker.Binding) bool {
	mutual := false
	calls := maximalCalls(body)
	walk(body, func(expr checker.Expr) bool {
		ref, ok := expr.(*checker.Name)
		if !ok || ref.Text != rest {
			return true
		}
		for _, call := range calls {
			for _, arg := range call.args {
				if arg == ref && call.name != function && isMutualCall(call.name, function, bindings) {
					mutual = true
					return false
				}
			}
		}
		return true
	})
	return mutual
}

// lambdaNames lists the Name nodes that sit inside a lambda body. The emitter
// writes a lambda with no enclosing loop, so a read there can use neither a
// loop offset nor a rest's offset: it needs the array itself.
func lambdaNames(root checker.Expr) map[*checker.Name]bool {
	out := map[*checker.Name]bool{}
	walk(root, func(expr checker.Expr) bool {
		if lambda, ok := expr.(*checker.Lambda); ok {
			walk(lambda.Body, func(inner checker.Expr) bool {
				if ref, ok := inner.(*checker.Name); ok {
					out[ref] = true
				}
				return true
			})
		}
		return true
	})
	return out
}

// referencesIn counts a name's occurrences in an expression.
func referencesIn(body checker.Expr, name string) int {
	count := 0
	walk(body, func(expr checker.Expr) bool {
		if ref, ok := expr.(*checker.Name); ok && ref.Text == name {
			count++
		}
		return true
	})
	return count
}

// restUses counts a rest binding's uses in one arm, and the uses the rewrite can
// carry as an offset: the scrutinee of a nested array match, and the array
// argument of a saturated self call at the parameter's own position. A use as
// any other call's argument escapes, because that callee holds its own array.
// A use inside a lambda always escapes: the lambda is emitted outside the loop,
// so it has no offset to carry and needs a real array.
func restUses(body checker.Expr, rest, function string, arity, arrayIndex int) (uses, offsets int) {
	nested := map[*checker.Name]bool{}
	walk(body, func(expr checker.Expr) bool {
		if match, ok := expr.(*checker.Match); ok && isArrayMatch(match) {
			if scrutinee, ok := match.Value.(*checker.Name); ok {
				nested[scrutinee] = true
			}
		}
		return true
	})
	calls := maximalCalls(body)
	captured := lambdaNames(body)
	walk(body, func(expr checker.Expr) bool {
		ref, ok := expr.(*checker.Name)
		if !ok || ref.Text != rest {
			return true
		}
		uses++
		if captured[ref] {
			return true
		}
		if nested[ref] {
			offsets++
			return true
		}
		for _, call := range calls {
			if call.name != function || len(call.args) != arity || arrayIndex >= len(call.args) {
				continue
			}
			if call.args[arrayIndex] == ref {
				offsets++
			}
		}
		return true
	})
	return uses, offsets
}

func hasSelfCall(body checker.Expr, name string, arity int) bool {
	for _, call := range maximalCalls(body) {
		if call.name == name && len(call.args) == arity {
			return true
		}
	}
	return false
}

func tailSelfCalls(expr checker.Expr, name string, arity int) [][]checker.Expr {
	switch n := expr.(type) {
	case *checker.Array:
		if len(n.Elements) == 0 {
			return nil
		}
		last := n.Elements[len(n.Elements)-1]
		if last.Spread {
			if args, ok := saturatedSelfCall(last.Value, name, arity); ok {
				return [][]checker.Expr{args}
			}
		}
	case *checker.Call:
		if args, ok := saturatedSelfCall(expr, name, arity); ok {
			return [][]checker.Expr{args}
		}
	case *checker.If:
		if containsSelfCall(n.Condition, name) {
			return nil
		}
		return append(tailSelfCalls(n.Then, name, arity), tailSelfCalls(n.Else, name, arity)...)
	case *checker.Match:
		if containsSelfCall(n.Value, name) {
			return nil
		}
		var calls [][]checker.Expr
		for _, arm := range n.Arms {
			calls = append(calls, tailSelfCalls(arm.Body, name, arity)...)
		}
		return calls
	case *checker.Let:
		for _, binding := range n.Bindings {
			if containsSelfCall(binding.Value, name) {
				return nil
			}
		}
		return tailSelfCalls(n.Body, name, arity)
	}
	return nil
}

type callCandidate struct {
	name string
	args []checker.Expr
}

func maximalCalls(root checker.Expr) []callCandidate {
	type indexedCall struct {
		name string
		args []checker.Expr
	}
	indices := map[checker.Expr]int{}
	var calls []indexedCall
	walk(root, func(expr checker.Expr) bool {
		call, ok := expr.(*checker.Call)
		if !ok {
			return true
		}
		head, args := call.Function, call.Arguments
		name, ok := head.(*checker.Name)
		if !ok {
			return true
		}
		if index, exists := indices[head]; exists {
			if len(args) > len(calls[index].args) {
				calls[index].args = args
			}
			return true
		}
		indices[head] = len(calls)
		calls = append(calls, indexedCall{name: name.Text, args: args})
		return true
	})
	out := make([]callCandidate, len(calls))
	for i, call := range calls {
		out[i] = callCandidate{name: call.name, args: call.args}
	}
	return out
}

func onlyScrutineeUse(body checker.Expr, name string, match *checker.Match) bool {
	valid := true
	walk(body, func(expr checker.Expr) bool {
		if ref, ok := expr.(*checker.Name); ok && ref.Text == name && !(expr == match.Value) {
			valid = false
		}
		return valid
	})
	return valid
}

func buildingBody(body checker.Expr, name string, arity int) bool {
	found := false
	var tail func(checker.Expr) bool
	tail = func(expr checker.Expr) bool {
		switch n := expr.(type) {
		case *checker.If:
			if containsSelfCall(n.Condition, name) {
				return false
			}
			return tail(n.Then) && tail(n.Else)
		case *checker.Match:
			if containsSelfCall(n.Value, name) {
				return false
			}
			for _, arm := range n.Arms {
				if !tail(arm.Body) {
					return false
				}
			}
			return true
		case *checker.Let:
			for _, binding := range n.Bindings {
				if containsSelfCall(binding.Value, name) {
					return false
				}
			}
			return tail(n.Body)
		case *checker.Call:
			if _, ok := saturatedSelfCall(expr, name, arity); ok {
				found = true
				return true
			}
			_, isArray := types.ArrayElement(expr.Info().Type)
			return isArray && !containsSelfCall(expr, name)
		case *checker.Array:
			for i, element := range n.Elements {
				if _, ok := saturatedSelfCall(element.Value, name, arity); ok {
					if !element.Spread || i != len(n.Elements)-1 {
						return false
					}
					found = true
				} else if containsSelfCall(element.Value, name) {
					return false
				}
			}
			return true
		default:
			_, isArray := types.ArrayElement(expr.Info().Type)
			return isArray && !containsSelfCall(expr, name)
		}
	}
	return tail(body) && found
}

func containsSelfCall(expr checker.Expr, name string) bool {
	found := false
	walk(expr, func(node checker.Expr) bool {
		if _, ok := selfCall(node, name); ok {
			found = true
			return false
		}
		return !found
	})
	return found
}

func saturatedSelfCall(expr checker.Expr, name string, arity int) ([]checker.Expr, bool) {
	call, ok := selfCall(expr, name)
	if !ok {
		return nil, false
	}
	args := call.Arguments
	return args, len(args) == arity
}

func selfCall(expr checker.Expr, name string) (*checker.Call, bool) {
	call, ok := expr.(*checker.Call)
	if !ok {
		return nil, false
	}
	head := call.Function
	callee, ok := head.(*checker.Name)
	return call, ok && callee.Text == name
}

func contains(values []string, value string) bool { return indexOf(values, value) >= 0 }

func indexOf(values []string, value string) int {
	for i, candidate := range values {
		if candidate == value {
			return i
		}
	}
	return -1
}
