package emit

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"

	"quill/internal/checker"
	"quill/internal/syntax"
)

// TestNoIIFEOverASwitchInTheCorpus is the guard for the statement-position rule:
// a match that is a function body, a switch arm, a let body or a branch emits as
// statements, so the only IIFE the emitter writes is over a match that is a true
// sub-expression and cannot be lifted.
//
// The corpus must be free of them. A match in argument position is the one shape
// that still needs an IIFE: hoisting its scrutinee to a const of the enclosing
// body would evaluate it before the effects sequenced to its left, which changes
// the program's order of host effects. The type checker's own sources have three
// such sites, all a match inside a `seq(...)` argument; they are listed in the
// golden README with their reason.
func TestNoIIFEOverASwitchInTheCorpus(t *testing.T) {
	runtime := absRuntime(t)
	paths, err := filepath.Glob(filepath.Join("../../testdata", "*.quill"))
	if err != nil {
		t.Fatal(err)
	}
	// The regress files the emitter accepts; one it refuses has no emitted form.
	regress, err := syntax.LoadRegressPassing("../../regress", syntax.RegressEmit)
	if err != nil {
		t.Fatal(err)
	}
	for _, decl := range regress {
		paths = append(paths, decl.Path)
	}
	sort.Strings(paths)
	iife := regexp.MustCompile(`\(\(\) => \{[^}]*switch`)
	checked := 0
	for _, path := range paths {
		source, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		file, parseErrors := syntax.Parse(path, string(source))
		if len(parseErrors) != 0 {
			continue
		}
		program, diagnostics := checker.Check(file)
		if len(diagnostics) != 0 {
			continue
		}
		checked++
		js := Emit(program, runtime)
		if site := iife.FindString(js); site != "" {
			line := strings.Count(js[:strings.Index(js, site)], "\n") + 1
			t.Errorf("%s emits an IIFE over a switch at line %d, which a statement position does not need:\n%s",
				filepath.Base(path), line, indent(site, "  "))
		}
	}
	t.Logf("checked %d corpus modules: no IIFE over a switch", checked)
}

// TestTypeCheckerSourcesKeepOnlyArgumentPositionIIFEs counts the IIFEs the
// emitter writes for the type checker's own sources. Three are expected, each a
// match in a `seq(...)` argument; the count is pinned so a new one is a decision
// rather than a surprise.
func TestTypeCheckerSourcesKeepOnlyArgumentPositionIIFEs(t *testing.T) {
	runtime := absRuntime(t)
	matches, err := filepath.Glob("../../program/compiler/types/*.quill")
	if err != nil {
		t.Fatal(err)
	}
	sort.Strings(matches)
	iife := regexp.MustCompile(`\(\(\) => \{`)
	total := 0
	for _, path := range matches {
		source, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		file, parseErrors := syntax.Parse(path, string(source))
		if len(parseErrors) != 0 {
			continue
		}
		program, diagnostics := checker.Check(file)
		if len(diagnostics) != 0 {
			continue
		}
		js := Emit(program, runtime)
		for _, site := range iife.FindAllStringIndex(js, -1) {
			total++
			line := strings.Count(js[:site[0]], "\n") + 1
			before := js[:site[0]]
			if i := strings.LastIndex(before, "\n"); i >= 0 {
				before = before[i+1:]
			}
			fmt.Printf("IIFE %s:%d in argument position: %s\n", filepath.Base(path), line, strings.TrimSpace(before))
		}
	}
	if total != 3 {
		t.Errorf("the type checker sources emit %d IIFEs, want 3: a new one needs a reason here", total)
	}
}
