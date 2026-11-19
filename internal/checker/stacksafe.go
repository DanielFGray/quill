package checker

import (
	"maps"
	"slices"
	"strings"

	"quill/internal/syntax"
)

// auditStacksafe checks the promise `let stacksafe` makes and records which
// bindings carry it (design.md#stacksafe-rules). A marked function takes the depth
// argument, so a call from marked code to an unmarked function drops it and the
// callee restarts the count at 0. Three rules keep the count whole:
//
//   - group rule: every member of a recursion cycle that holds a marked function
//     is marked;
//   - path rule: every top-level function on a call path from a marked function to
//     a marked function is marked;
//   - value rule: a top-level value cannot carry the mark, so a call path from a
//     marked function to a marked function through a value is rejected, and the
//     fix is to route the path through a function.
//
// The checker does not mark on the author's behalf, because the mark is a promise
// about cost the author should see. Each rule reports every missing name in one
// diagnostic, and the diagnostics come in source order. A marking one rule demands
// can put a function on a path for the other, so the group and path rules run
// together on the required set until it stops growing, and the diagnostics name
// the whole closure at once.
//
// The compiler's own bindings (a generated `$linearN` worker, a `$dict…`
// dictionary) do not exist before emission, so no checked name can be one. The
// emitter gives a worker its source binding's mark and keeps dictionaries out of
// user groups (design.md#stacksafe-rules).
//
// The call-site rules (callback, value, Host) and the instance rule run once these hold,
// in stacksafe_values.go and stacksafe_instances.go.
func (c *Checker) auditStacksafe(file *syntax.File, program *Program) {
	for name, id := range c.scope.names() {
		if o := c.objects[id]; o != nil && o.importedMarked {
			if program.ImportedMarked == nil {
				program.ImportedMarked = map[string]bool{}
			}
			program.ImportedMarked[name] = true
		}
	}
	marked := map[string]bool{}
	markable := map[string]bool{}
	spans := map[string]syntax.Span{}
	var names []string
	for _, decl := range file.Declarations {
		name, _, ok := valueDeclName(decl)
		if !ok || name == "main" {
			continue
		}
		names = append(names, name)
		markable[name] = isFunctionDecl(decl)
		switch d := decl.(type) {
		case *syntax.RecDecl:
			spans[name] = d.Span
			marked[name] = markable[name] && d.Promise == syntax.PromiseStacksafe
		case *syntax.ValueDecl:
			spans[name] = d.Span
		}
	}
	if len(markedNames(names, marked)) == 0 {
		return
	}
	calls := callGraph(file, names)
	cyclic := cyclicGroups(program.Order, calls)

	declared := maps.Clone(marked)
	groupMissing, pathMissing := map[string]bool{}, map[string]bool{}
	for {
		grew := false
		for _, group := range cyclic {
			if !slices.ContainsFunc(group, func(n string) bool { return marked[n] }) {
				continue
			}
			for _, name := range group {
				if markable[name] && !marked[name] {
					marked[name], groupMissing[name], grew = true, true, true
				}
			}
		}
		from := reach(calls, markedNames(names, marked))
		to := reach(reverse(calls), markedNames(names, marked))
		for _, name := range names {
			if markable[name] && !marked[name] && from[name] && to[name] {
				marked[name], pathMissing[name], grew = true, true, true
			}
		}
		if !grew {
			break
		}
	}
	// The closure is stable, so the marked set is the final root set. A value on a
	// path between marked functions, or on a cycle with one, is reached from and
	// reaches that set.
	valueMissing := map[string]bool{}
	from := reach(calls, markedNames(names, marked))
	to := reach(reverse(calls), markedNames(names, marked))
	for _, name := range names {
		if !markable[name] && from[name] && to[name] {
			valueMissing[name] = true
		}
	}
	// A path member that marked code hands to the host cannot be fixed by marking it.
	callbacks := c.hostCallbackPaths(program, marked, pathMissing)
	for name := range callbacks {
		delete(pathMissing, name)
	}
	found := []missingNames{
		{groupMissing, "let stacksafe promises its whole recursive group, so group member", "must be let stacksafe too"},
		{pathMissing, "a function on a call path between let stacksafe functions restarts the depth count, so path member", "must be let stacksafe too"},
		{valueMissing, "a value cannot be let stacksafe, and a call path between let stacksafe functions through a value restarts the depth count, so path value", "must be a function"},
	}
	var diagnostics []missingDiagnostic
	for _, name := range names {
		if host, ok := callbacks[name]; ok {
			diagnostics = append(diagnostics, missingDiagnostic{spans[name], "`" + name + "` is on a call path between let stacksafe functions because let stacksafe code passes it to " + host + ", which runs host code and would call it back; marking it would not help, so" + escapeHatch[1:]})
		}
	}
	for _, f := range found {
		if d, ok := f.diagnose(names, spans); ok {
			diagnostics = append(diagnostics, d)
		}
	}
	slices.SortFunc(diagnostics, func(a, b missingDiagnostic) int { return a.span.Start.Offset - b.span.Start.Offset })
	for _, d := range diagnostics {
		c.report(d.span, "stacksafe", d.message, nil, nil)
	}
	if len(diagnostics) > 0 {
		return
	}
	before := len(c.diagnostics)
	c.auditStacksafeCalls(program, marked, to)
	if len(c.diagnostics) > before {
		return
	}
	program.Marked = declared
}

// missingNames is one rule's result: the names it found and the sentence around
// them.
type missingNames struct {
	missing    map[string]bool
	lead, tail string
}

type missingDiagnostic struct {
	span    syntax.Span
	message string
}

// diagnose names every missing binding, in source order, at the first of them.
func (m missingNames) diagnose(names []string, spans map[string]syntax.Span) (missingDiagnostic, bool) {
	var found []string
	for _, name := range names {
		if m.missing[name] {
			found = append(found, name)
		}
	}
	if len(found) == 0 {
		return missingDiagnostic{}, false
	}
	noun := "s " + strings.Join(found, ", ")
	if len(found) == 1 {
		noun = " " + found[0]
	}
	return missingDiagnostic{spans[found[0]], m.lead + noun + " " + m.tail}, true
}

// callGraph maps each top-level binding to the top-level bindings its body refers
// to. A reference counts as well as a call, because a function passed on is called
// later at the same stack depth the count must cover.
func callGraph(file *syntax.File, names []string) map[string][]string {
	known := make(map[string]bool, len(names))
	for _, name := range names {
		known[name] = true
	}
	graph := map[string][]string{}
	for _, decl := range file.Declarations {
		name, body, ok := valueDeclName(decl)
		if !ok || !known[name] {
			continue
		}
		seen := map[string]bool{}
		for _, ref := range references(body, nil) {
			if known[ref.name] && !seen[ref.name] {
				seen[ref.name] = true
				graph[name] = append(graph[name], ref.name)
			}
		}
	}
	return graph
}

// cyclicGroups keeps the groups of the checker's order that recurse: more than
// one member, or one member that refers to itself.
func cyclicGroups(order [][]string, calls map[string][]string) [][]string {
	var out [][]string
	for _, group := range order {
		if len(group) > 1 || (len(group) == 1 && slices.Contains(calls[group[0]], group[0])) {
			out = append(out, group)
		}
	}
	return out
}

// reach returns every binding reachable from the roots by one or more edges.
func reach(graph map[string][]string, roots []string) map[string]bool {
	seen := map[string]bool{}
	stack := slices.Clone(roots)
	for len(stack) > 0 {
		n := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		for _, next := range graph[n] {
			if !seen[next] {
				seen[next] = true
				stack = append(stack, next)
			}
		}
	}
	return seen
}

func reverse(graph map[string][]string) map[string][]string {
	out := map[string][]string{}
	for from, targets := range graph {
		for _, to := range targets {
			out[to] = append(out[to], from)
		}
	}
	return out
}

func markedNames(names []string, marked map[string]bool) []string {
	var out []string
	for _, name := range names {
		if marked[name] {
			out = append(out, name)
		}
	}
	return out
}
