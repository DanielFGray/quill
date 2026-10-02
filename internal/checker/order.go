package checker

import (
	"slices"

	"quill/internal/syntax"
)

// valueOrders returns the typing order and the stricter evaluation order over
// one reference graph. Signatures remove edges only from the typing view.
func (c *Checker) valueOrders(decls []syntax.Decl) ([][]int, [][]string) {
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
	evaluationEdges := map[int][]int{}
	typingEdges := map[int][]int{}
	for _, i := range nodes {
		_, body, _ := valueDeclName(decls[i])
		seen := map[int]bool{}
		for _, ref := range references(body, nil) {
			j, ok := names[ref]
			if !ok || seen[j] {
				continue
			}
			seen[j] = true
			evaluationEdges[i] = append(evaluationEdges[i], j)
			if _, signed := c.signatures[ref]; !signed {
				typingEdges[i] = append(typingEdges[i], j)
			}
		}
		slices.Sort(evaluationEdges[i])
		slices.Sort(typingEdges[i])
	}
	typing := stronglyConnected(nodes, typingEdges)
	evaluation := stronglyConnected(nodes, evaluationEdges)
	nameGroups := make([][]string, len(evaluation))
	for i, group := range evaluation {
		for _, declIndex := range group {
			name, _, _ := valueDeclName(decls[declIndex])
			nameGroups[i] = append(nameGroups[i], name)
		}
	}
	return typing, nameGroups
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
	case *syntax.MainDecl:
		return "main", d.Body, true
	}
	return "", nil, false
}

// references lists the names an expression uses that its own binders do not
// bind. Over-reporting would only merge components; under-reporting would let a
// use run before its definition, so every binder form is handled.
func references(x syntax.Expr, bound map[string]bool) []string {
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
		return []string{n.Text}
	case *syntax.Lambda:
		return references(n.Body, with(n.Parameter.Name))
	case *syntax.Call:
		out := references(n.Function, bound)
		for _, a := range n.Arguments {
			out = append(out, references(a, bound)...)
		}
		return out
	case *syntax.Construct:
		out := references(n.Constructor, bound)
		for _, f := range n.Fields {
			out = append(out, references(f.Value, bound)...)
		}
		return out
	case *syntax.Select:
		return references(n.Value, bound)
	case *syntax.Unary:
		return references(n.Operand, bound)
	case *syntax.Binary:
		return append(references(n.Left, bound), references(n.Right, bound)...)
	case *syntax.MatchExpr:
		out := references(n.Value, bound)
		for _, arm := range n.Arms {
			var binders []string
			for _, f := range arm.Pattern.Fields {
				binders = append(binders, f.Binding.Name)
			}
			out = append(out, references(arm.Body, with(binders...))...)
		}
		return out
	case *syntax.DoExpr:
		var out []string
		scope := bound
		for _, s := range n.Steps {
			out = append(out, references(s.Value, scope)...)
			if s.Binding != nil {
				next := make(map[string]bool, len(scope)+1)
				for k := range scope {
					next[k] = true
				}
				next[s.Binding.Name] = true
				scope = next
			}
		}
		return out
	}
	return nil
}
