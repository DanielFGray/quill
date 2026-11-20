package checker

import (
	"slices"

	"quill/internal/syntax"
)

type reference struct {
	name     string
	deferred bool
	// call marks a reference that is the callee of a call. The callee position is
	// the only one in which a function is invoked; a reference anywhere else is
	// the function as a value, and the call through it runs wherever the value
	// reaches. Which one it is decides whether a call can become a jump
	// (design.md#stack-safe-recursion), so the walk records it once here instead
	// of leaving every later question to re-derive it.
	call bool
}

// valueOrders derives typing and initialization-hazard graphs from one reference
// walk. Signatures remove edges only from the typing view. The emission order is
// the hazard view (design.md#top-level-order): an accepted program's hazard graph is acyclic except
// for function-only cycles, and a function's definition reads nothing while the
// module initializes, so that order never reads a const before its line.
func (c *Checker) valueOrders(decls []syntax.Decl) ([][]int, [][]string, [][]string) {
	names := map[string]int{}
	var nodes []int
	for i, d := range decls {
		if name, _, ok := valueDeclName(d); ok {
			if _, dup := names[name]; !dup {
				names[name] = i
			}
			nodes = append(nodes, i)
		}
	}
	typingEdges := map[int][]int{}
	hazardEdges := map[int][]int{}
	for _, i := range nodes {
		_, body, _ := valueDeclName(decls[i])
		function := isFunctionDecl(decls[i])
		seen, seenHazard := map[int]bool{}, map[int]bool{}
		for _, ref := range references(body, nil) {
			j, ok := names[ref.name]
			if !ok {
				continue
			}
			if !seen[j] {
				seen[j] = true
				if c.signatureOf(ref.name) == nil {
					typingEdges[i] = append(typingEdges[i], j)
				}
			}
			if (function || !ref.deferred) && !seenHazard[j] {
				hazardEdges[i] = append(hazardEdges[i], j)
				seenHazard[j] = true
			}
		}
	}
	// A refinement predicate calls the module's values, and a demand on a value of the
	// refined type needs each callee's type (is it pure?). So the values a predicate
	// reaches are typed before every value that is not one of them.
	reached := predicateReach(decls, names)
	for _, i := range nodes {
		if reached[i] {
			continue
		}
		for j := range reached {
			if !slices.Contains(typingEdges[i], j) {
				typingEdges[i] = append(typingEdges[i], j)
			}
		}
	}
	for _, i := range nodes {
		slices.Sort(typingEdges[i])
	}
	typing := stronglyConnected(nodes, typingEdges)
	hazard := stronglyConnected(nodes, hazardEdges)
	nameGroups := make([][]string, len(hazard))
	for i, group := range hazard {
		for _, declIndex := range group {
			name, _, _ := valueDeclName(decls[declIndex])
			nameGroups[i] = append(nameGroups[i], name)
		}
	}
	return typing, nameGroups, hazardCycles(decls, hazardEdges, hazard)
}

// predicateReach is the set of value declarations (by index into decls) that some
// refinement predicate of the module reaches.
func predicateReach(decls []syntax.Decl, names map[string]int) map[int]bool {
	var roots []reference
	for _, d := range decls {
		if refined, ok := d.(*syntax.RefinedDecl); ok {
			roots = append(roots, references(refined.Predicate, map[string]bool{refined.Binder: true})...)
		}
	}
	return valueReach(decls, names, roots)
}

// valueReach is the set of value declarations that roots name, and that the bodies of
// those declarations name in turn.
func valueReach(decls []syntax.Decl, names map[string]int, roots []reference) map[int]bool {
	reached := map[int]bool{}
	var queue []int
	visit := func(refs []reference) {
		for _, ref := range refs {
			if j, ok := names[ref.name]; ok && !reached[j] {
				reached[j] = true
				queue = append(queue, j)
			}
		}
	}
	visit(roots)
	for len(queue) > 0 {
		i := queue[0]
		queue = queue[1:]
		_, body, _ := valueDeclName(decls[i])
		visit(references(body, nil))
	}
	return reached
}

func isFunctionDecl(d syntax.Decl) bool {
	_, body, ok := valueDeclName(d)
	if !ok {
		return false
	}
	_, ok = body.(*syntax.Lambda)
	return ok
}

func hazardCycles(decls []syntax.Decl, edges map[int][]int, groups [][]int) [][]string {
	var cycles [][]string
	for _, group := range groups {
		cyclic := len(group) > 1
		if len(group) == 1 {
			for _, j := range edges[group[0]] {
				if j == group[0] {
					cyclic = true
				}
			}
		}
		if !cyclic {
			continue
		}
		start := -1
		for _, i := range group {
			if !isFunctionDecl(decls[i]) {
				start = i
				break
			}
		}
		if start < 0 {
			continue
		}
		path := eagerCyclePath(group, edges, start)
		cycle := make([]string, len(path))
		for i, j := range path {
			cycle[i], _, _ = valueDeclName(decls[j])
		}
		cycle = append(cycle, cycle[0])
		cycles = append(cycles, cycle)
	}
	return cycles
}

func eagerCyclePath(group []int, edges map[int][]int, start int) []int {
	allowed := map[int]bool{}
	for _, i := range group {
		allowed[i] = true
	}
	path, active := []int{start}, map[int]bool{start: true}
	var find func(int) bool
	find = func(v int) bool {
		for _, w := range edges[v] {
			if !allowed[w] {
				continue
			}
			if w == start {
				return true
			}
			if active[w] {
				continue
			}
			active[w] = true
			path = append(path, w)
			if find(w) {
				return true
			}
			path = path[:len(path)-1]
			delete(active, w)
		}
		return false
	}
	if find(start) {
		return path
	}
	return []int{start}
}

// stronglyConnected emits each SCC after every component it refers to.
// Members remain in source order for stable inference and emission.
func stronglyConnected(nodes []int, edges map[int][]int) [][]int {
	var (
		groups  [][]int
		stack   []int
		index   = map[int]int{}
		low     = map[int]int{}
		onStack = map[int]bool{}
		next    int
		visit   func(int)
	)
	visit = func(v int) {
		index[v], low[v] = next, next
		next++
		stack = append(stack, v)
		onStack[v] = true
		for _, w := range edges[v] {
			if _, visited := index[w]; !visited {
				visit(w)
				low[v] = min(low[v], low[w])
			} else if onStack[w] {
				low[v] = min(low[v], index[w])
			}
		}
		if low[v] != index[v] {
			return
		}
		var group []int
		for {
			w := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			onStack[w] = false
			group = append(group, w)
			if w == v {
				break
			}
		}
		slices.Sort(group)
		groups = append(groups, group)
	}
	for _, i := range nodes {
		if _, visited := index[i]; !visited {
			visit(i)
		}
	}
	return groups
}

func valueDeclName(d syntax.Decl) (string, syntax.Expr, bool) {
	switch d := d.(type) {
	case *syntax.ValueDecl:
		return d.Name, d.Body, true
	case *syntax.RecDecl:
		return d.Name, d.Body, true
	case *syntax.BuildStepDecl:
		return d.Name, d.Body, true
	case *syntax.MainDecl:
		return "main", d.Body, true
	}
	return "", nil, false
}

// references lists unbound references and whether module initialization defers
// them. Lambda bodies and later do steps are emitted inside callbacks that are
// not called while the module initializes. Match and call callbacks can run
// under the emitter's force path, so their references stay eager conservatively.
func references(x syntax.Expr, bound map[string]bool) []reference {
	return referencesAt(x, bound, false)
}

func referencesAt(x syntax.Expr, bound map[string]bool, deferred bool) []reference {
	with := func(names ...string) map[string]bool {
		out := make(map[string]bool, len(bound)+len(names))
		for k := range bound {
			out[k] = true
		}
		for _, n := range names {
			out[n] = true
		}
		return out
	}
	switch n := x.(type) {
	case *syntax.Name:
		if bound[n.Text] {
			return nil
		}
		return []reference{{name: n.Text, deferred: deferred}}
	case *syntax.Lambda:
		names := make([]string, len(n.Parameters))
		for i, p := range n.Parameters {
			names[i] = p.Name
		}
		return referencesAt(n.Body, with(names...), true)
	case *syntax.Call:
		// A bare callee is a call. Any other callee expression is a value, so it
		// is walked as one and nothing below it is marked.
		var out []reference
		if callee, ok := n.Function.(*syntax.Name); ok && !bound[callee.Text] {
			out = append(out, reference{name: callee.Text, deferred: deferred, call: true})
		} else {
			out = referencesAt(n.Function, bound, deferred)
		}
		for _, a := range n.Arguments {
			out = append(out, referencesAt(a, bound, deferred)...)
		}
		return out
	case *syntax.Construct:
		out := referencesAt(n.Constructor, bound, deferred)
		for _, f := range n.Fields {
			out = append(out, referencesAt(f.Value, bound, deferred)...)
		}
		return out
	case *syntax.RecordExpr:
		out := referencesAt(n.Base, bound, deferred)
		out = append(out, referencesAt(n.Overlay, bound, deferred)...)
		for _, field := range n.Fields {
			out = append(out, referencesAt(field.Value, bound, deferred)...)
		}
		return out
	case *syntax.Select:
		return referencesAt(n.Value, bound, deferred)
	case *syntax.Unary:
		return referencesAt(n.Operand, bound, deferred)
	case *syntax.Binary:
		return append(referencesAt(n.Left, bound, deferred), referencesAt(n.Right, bound, deferred)...)
	case *syntax.RangeExpr:
		return append(referencesAt(n.Lo, bound, deferred), referencesAt(n.Hi, bound, deferred)...)
	case *syntax.IfExpr:
		out := referencesAt(n.Condition, bound, deferred)
		out = append(out, referencesAt(n.Then, bound, deferred)...)
		return append(out, referencesAt(n.Else, bound, deferred)...)
	case *syntax.MatchExpr:
		out := referencesAt(n.Value, bound, deferred)
		for _, arm := range n.Arms {
			out = append(out, referencesAt(arm.Body, with(arm.Pattern.BoundNames()...), deferred)...)
		}
		return out
	case *syntax.DoExpr:
		var out []reference
		scope := bound
		for i, s := range n.Steps {
			out = append(out, referencesAt(s.Value, scope, deferred || i > 0)...)
			if s.Binding != nil {
				next := make(map[string]bool, len(scope)+1)
				for k := range scope {
					next[k] = true
				}
				next[s.Binding.Name] = true
				scope = next
			}
		}
		out = append(out, referencesAt(n.Result, scope, deferred || len(n.Steps) > 0)...)
		return out
	case *syntax.ProvideExpr:
		out := referencesAt(n.Layers, bound, deferred)
		return append(out, referencesAt(n.Body, bound, deferred)...)
	case *syntax.LetExpr:
		// Each binding's name is bound from the body onwards, so the body's walk
		// must not see it. Without this case a reference inside a local let is
		// invisible to the order graph, and the module reads the name before its
		// line: `pub derive = let a = base in a + 1` above `pub base = 41` emitted
		// `const $a0 = base;` first and node raised a ReferenceError
		// (design.md#top-level-order).
		scope := bound
		var out []reference
		for _, binding := range n.Bindings {
			out = append(out, referencesAt(binding.Value, scope, deferred)...)
			next := make(map[string]bool, len(scope)+1)
			for k := range scope {
				next[k] = true
			}
			next[binding.Name] = true
			scope = next
		}
		return append(out, referencesAt(n.Body, scope, deferred)...)
	case *syntax.Array:
		var out []reference
		for _, element := range n.Elements {
			out = append(out, referencesAt(element.Value, bound, deferred)...)
		}
		return out
	case *syntax.Tuple:
		var out []reference
		for _, element := range n.Elements {
			out = append(out, referencesAt(element, bound, deferred)...)
		}
		return out
	}
	return nil
}
