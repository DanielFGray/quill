package checker

import (
	"slices"
	"strings"

	"quill/internal/types"
)

// stacksafeInstances is the instance rule (design.md#stacksafe-methods): a recursion
// cycle that holds a marked function and runs through a protocol instance of this
// module is rejected, because an instance method cannot carry the depth.
//
// The graph has a node for every top-level binding and every instance. A binding has
// an edge to each binding its body names and to each instance a dictionary in its
// body names. A binding that takes a dictionary parameter has an edge to every
// instance a caller passes it: the polymorphic function runs the method, and the
// call site is the only place the checker sees which instance that is. An instance has
// the same edges from its method bodies. A strongly connected component with a marked
// function and an instance is a cycle through the instance.
//
// A dictionary the checker cannot name at any call site of this module (one a value
// carries, or one an imported function receives) adds no edge: that part of the
// polymorphic case is unvalidated.
func (c *Checker) auditStacksafeInstances(program *Program) {
	marked := program.Marked
	if len(program.Implementations) == 0 {
		return
	}
	known := map[string]bool{}
	for _, binding := range program.Bindings {
		known[binding.Name] = true
	}
	local := map[ImplementationKey]string{}
	for _, impl := range program.Implementations {
		local[impl.Key] = instanceNode(impl.Key)
	}
	graph := map[string][]string{}
	edge := func(from, to string) {
		if !slices.Contains(graph[from], to) {
			graph[from] = append(graph[from], to)
		}
	}
	read := func(from string, body Expr) {
		scopeWalk(body, NewScope(nil), nil, func(node Expr, scope *Scope) bool {
			target := ""
			if name, ok := node.(*Name); ok && !scope.Shadowed(name.Text) && known[name.Text] {
				target = name.Text
				edge(from, target)
			}
			for _, key := range instanceKeys(node.Info().Dictionaries) {
				if node, ok := local[key]; ok {
					edge(from, node)
					if target != "" {
						edge(target, node)
					}
				}
			}
			return true
		})
	}
	for _, binding := range program.Bindings {
		read(binding.Name, binding.Value)
	}
	for _, impl := range program.Implementations {
		for _, method := range impl.Methods {
			read(local[impl.Key], method.Value)
		}
	}
	for _, component := range cycles(graph) {
		var functions, instances []string
		for _, node := range component {
			switch {
			case marked[node]:
				functions = append(functions, node)
			case strings.HasPrefix(node, instancePrefix):
				instances = append(instances, node)
			}
		}
		if len(functions) == 0 || len(instances) == 0 {
			continue
		}
		slices.Sort(functions)
		for _, impl := range program.Implementations {
			if !slices.Contains(instances, local[impl.Key]) || len(impl.Methods) == 0 {
				continue
			}
			name := impl.Key.Protocol.Name + " " + types.Print(impl.Head)
			c.report(impl.Methods[0].Value.Info().Span, name,
				"the instance "+name+" is in a recursion cycle with let stacksafe "+strings.Join(functions, ", ")+
					": an instance method cannot carry the depth, so the count restarts each time the cycle passes through it; "+
					"write the recursion as a let stacksafe function that does not use the instance, and have the instance method call that function", nil, nil)
			program.Marked = nil
		}
	}
}

const instancePrefix = "instance "

func instanceNode(key ImplementationKey) string { return instancePrefix + key.String() }

// instanceKeys lists every instance a dictionary argument names, including the
// instances applied inside it.
func instanceKeys(dictionaries []DictionaryArgument) []ImplementationKey {
	var keys []ImplementationKey
	for _, dictionary := range dictionaries {
		switch d := dictionary.(type) {
		case ImplementationDictionary:
			keys = append(keys, d.Key)
		case AppliedImplementationDictionary:
			keys = append(keys, d.Key)
			keys = append(keys, instanceKeys(d.Arguments)...)
		}
	}
	return keys
}

// cycles returns the components of graph that recurse, as lists of node names.
func cycles(graph map[string][]string) [][]string {
	names := make([]string, 0, len(graph))
	for name := range graph {
		names = append(names, name)
	}
	for _, targets := range graph {
		for _, target := range targets {
			if _, ok := graph[target]; !ok && !slices.Contains(names, target) {
				names = append(names, target)
			}
		}
	}
	slices.Sort(names)
	id := make(map[string]int, len(names))
	nodes := make([]int, len(names))
	for i, name := range names {
		id[name], nodes[i] = i, i
	}
	edges := map[int][]int{}
	for from, targets := range graph {
		for _, to := range targets {
			edges[id[from]] = append(edges[id[from]], id[to])
		}
	}
	var out [][]string
	for _, group := range stronglyConnected(nodes, edges) {
		if len(group) == 1 && !slices.Contains(edges[group[0]], group[0]) {
			continue
		}
		members := make([]string, len(group))
		for i, n := range group {
			members[i] = names[n]
		}
		out = append(out, members)
	}
	return out
}
