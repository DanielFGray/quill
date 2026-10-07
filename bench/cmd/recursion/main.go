// Command recursion measures, in the EMITTED JavaScript, which recursive groups
// still call themselves. A group is recursive when a member calls another member
// (checker.Program.RecursiveGroups); a group whose calls all became loops (self
// tail calls, the mutual driver, and the linear rest rewrites in linear.go)
// leaves no call to a member in its own emitted bodies. A group that still does
// is the work left for stack safety. Counting the calls in the emitted text
// rather than the tree is the point: the linear rewrite is invisible in the tree.
//
// This is a diagnostic, not a gate: it prints counts and compares nothing. Run:
//
//	go run ./bench/cmd/recursion            # every corpus source
//	go run ./bench/cmd/recursion -v         # and list the groups still on the stack
//	go run ./bench/cmd/recursion path.qill  # one source
package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"quill/internal/checker"
	"quill/internal/emit"
	"quill/internal/syntax"
)

func main() {
	verbose := flag.Bool("v", false, "list every group still on the stack")
	flag.Parse()

	paths := flag.Args()
	if len(paths) == 0 {
		var err error
		if paths, err = corpusPaths(); err != nil {
			fail(err)
		}
	}
	sort.Strings(paths)

	runtime, err := filepath.Abs("runtime/js/index.js")
	if err != nil {
		fail(err)
	}

	groups, onStack, sites := 0, 0, 0
	byModule := map[string][2]int{}
	for _, path := range paths {
		js, program, ok := compile(path, runtime)
		if !ok {
			continue
		}
		// A group is recursive only if a member calls another member, which is a
		// fact about the source. Counting every top-level group would score the
		// program's constants and plain functions as groups saved from the stack.
		recursive := program.RecursiveGroups()
		bodies := emittedBodies(js)
		for _, group := range program.Order {
			if len(group) == 0 || !recursive[group[0]] {
				continue
			}
			member := map[string]bool{}
			for _, name := range group {
				member[name] = true
			}
			calls := 0
			for _, name := range group {
				for other := range member {
					calls += strings.Count(bodies[name], other+"(")
				}
			}
			groups++
			sites += calls
			name := filepath.ToSlash(strings.TrimPrefix(path, "./"))
			counts := byModule[name]
			if calls > 0 {
				onStack++
				counts[0]++
				if *verbose {
					fmt.Printf("%-44s %2d members  %2d self-call(s)  %s\n",
						name, len(group), calls, strings.Join(group, ","))
				}
			} else {
				counts[1]++
			}
			byModule[name] = counts
		}
	}

	fmt.Printf("\nRECURSIVE GROUPS %d  OFF THE STACK %d  STILL RECURSIVE %d  SELF-CALLS %d\n",
		groups, groups-onStack, onStack, sites)
	names := make([]string, 0, len(byModule))
	for name := range byModule {
		names = append(names, name)
	}
	sort.Slice(names, func(i, j int) bool {
		if byModule[names[i]][0] != byModule[names[j]][0] {
			return byModule[names[i]][0] > byModule[names[j]][0]
		}
		return names[i] < names[j]
	})
	fmt.Printf("\nMODULES WITH A GROUP STILL ON THE STACK\n")
	for _, name := range names {
		if byModule[name][0] == 0 {
			continue
		}
		fmt.Printf("  %-44s on=%d off=%d\n", name, byModule[name][0], byModule[name][1])
	}
}

// corpusPaths lists every source the emitter is measured on: the two flat
// directories plus the whole program/ tree.
func corpusPaths() ([]string, error) {
	paths := []string{}
	for _, dir := range []string{"testdata", "regress"} {
		matches, err := filepath.Glob(filepath.Join(dir, "*.quill"))
		if err != nil {
			return nil, err
		}
		paths = append(paths, matches...)
	}
	err := filepath.WalkDir("program", func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !entry.IsDir() && filepath.Ext(path) == ".quill" {
			paths = append(paths, path)
		}
		return nil
	})
	return paths, err
}

// compile emits one source, or reports why it cannot be measured. A source that
// does not parse, does not typecheck, or the emitter refuses on is not counted:
// this is a sweep over what compiles today, not a gate on it. A defect in the
// emitter still panics, so the sweep cannot pass by swallowing a bug.
func compile(path, runtime string) (js string, program *checker.Program, ok bool) {
	defer func() {
		if r := recover(); r != nil {
			if _, isRefusal := r.(emit.Unlowerable); isRefusal {
				ok = false
				return
			}
			panic(r)
		}
	}()
	source, err := os.ReadFile(path)
	if err != nil {
		fail(err)
	}
	file, parseDiagnostics := syntax.Parse(path, string(source))
	if len(parseDiagnostics) != 0 {
		return "", nil, false
	}
	program, checkDiagnostics := checker.Check(file)
	if len(checkDiagnostics) != 0 {
		return "", nil, false
	}
	return emit.Emit(program, runtime), program, true
}

// emittedBodies maps each top-level `const NAME = ` to the text up to the next
// top-level declaration, which is close enough to a function body to count calls
// inside it. The rest of the declaration line is included: an arrow whose body is
// a one-line ternary (splitMember, constrainMember) holds its recursive call
// there, and dropping the line would miss it.
func emittedBodies(js string) map[string]string {
	bodies := map[string]string{}
	current := ""
	for _, line := range strings.Split(js, "\n") {
		if strings.HasPrefix(line, "export const ") || strings.HasPrefix(line, "const ") {
			rest := strings.TrimPrefix(strings.TrimPrefix(line, "export "), "const ")
			name, after, found := strings.Cut(rest, " =")
			if !found {
				continue
			}
			current = name
			bodies[current] = after + "\n"
			continue
		}
		if current != "" {
			bodies[current] += line + "\n"
		}
	}
	return bodies
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, err)
	os.Exit(1)
}
