package checker

import (
	"cmp"
	"slices"
	"strconv"
	"strings"

	"quill/internal/syntax"
)

// rejectsProbe is the name the braced code of a rejects form is checked under. A
// Quill name cannot start with `$`, so the name cannot collide with a binding of
// the module.
const rejectsProbe = "$reject"

// rejectsTests decides every rejects form of the module at path, in source order.
// Each form is checked on a probe copy of the whole file set, not inside the
// module's own check, so a binding or fact the braced code creates never reaches
// the module. The checker keeps its inference state in a unifier and about forty
// fields, and none of it is built to be rolled back, so a fresh check of a copy is
// the way to keep the module's state clean. Probes cost one check of the program
// per form, and a probe holds no test or rejects form, so the probes do not nest.
// moduleDiagnostics are the diagnostics of the module set without any probe.
func rejectsTests(cfg Config, files []*syntax.File, path string, moduleDiagnostics []Diagnostic) []Test {
	var tests []Test
	for _, file := range files {
		if normalizePath(file.Name) != path {
			continue
		}
		for _, d := range file.Declarations {
			form, ok := d.(*syntax.RejectsDecl)
			if !ok {
				continue
			}
			tests = append(tests, Test{
				Name:    "rejects " + strconv.Quote(form.Diagnostic),
				Span:    form.Span,
				Failure: rejectsFailure(cfg, files, path, form, moduleDiagnostics),
			})
		}
	}
	return tests
}

// rejectsFailure is the verdict on one rejects form: "" when one of the form's
// diagnostics contains the form's diagnostic string, otherwise the message the test
// fails with.
func rejectsFailure(cfg Config, files []*syntax.File, path string, form *syntax.RejectsDecl, moduleDiagnostics []Diagnostic) string {
	_, probe := cfg.CheckAll(rejectsProbeFiles(files, path, form))
	var inside []string
	for _, d := range formDiagnostics(probe, moduleDiagnostics) {
		if strings.Contains(d.Message, form.Diagnostic) {
			return ""
		}
		inside = append(inside, d.Message)
	}
	if len(inside) == 0 {
		return "the code was accepted"
	}
	return "got " + strings.Join(inside, "; ")
}

// formDiagnostics returns the probe's diagnostics that the module does not have.
// A diagnostic is matched by its file, span, rule and message, and each module
// diagnostic cancels one probe diagnostic, so a repeated diagnostic counts once
// for each time the probe adds it. The span is not tested for containment: a
// constraint the braces break can be reported at another declaration's span, and
// that diagnostic still belongs to the form.
func formDiagnostics(probe, module []Diagnostic) []Diagnostic {
	own := map[diagnosticKey]int{}
	for _, d := range module {
		own[keyOf(d)]++
	}
	var added []Diagnostic
	for _, d := range probe {
		if own[keyOf(d)] > 0 {
			own[keyOf(d)]--
			continue
		}
		added = append(added, d)
	}
	return added
}

// diagnosticKey is the part of a diagnostic that identifies it across two checks
// of the same module.
type diagnosticKey struct {
	file    string
	span    syntax.Span
	name    string
	message string
}

func keyOf(d Diagnostic) diagnosticKey {
	return diagnosticKey{file: d.File, span: d.Span, name: d.Name, message: d.Message}
}

// rejectsProbeFiles is the file set with the braced code of one form checked as a
// value at the form's span. Tests and rejects forms are dropped from every file:
// they bind no name, so no other declaration depends on them, and dropping them
// keeps each probe free of forms to probe.
func rejectsProbeFiles(files []*syntax.File, path string, form *syntax.RejectsDecl) []*syntax.File {
	probe := make([]*syntax.File, 0, len(files))
	for _, file := range files {
		copied := *file
		copied.Declarations = slices.DeleteFunc(slices.Clone(file.Declarations), isCheckOnlyForm)
		if normalizePath(file.Name) == path {
			copied.Declarations = append(copied.Declarations, &syntax.ValueDecl{Span: form.Span, Name: rejectsProbe, Body: form.Body})
		}
		probe = append(probe, &copied)
	}
	return probe
}

// isCheckOnlyForm reports whether a declaration is a test or rejects form, which
// a probe leaves out.
func isCheckOnlyForm(d syntax.Decl) bool {
	switch d.(type) {
	case *syntax.TestDecl, *syntax.RejectsDecl:
		return true
	}
	return false
}

// sortTestsBySource puts a module's tests and rejects forms back in source order,
// because the rejects forms are decided after the test declarations are checked.
func sortTestsBySource(tests []Test) {
	slices.SortStableFunc(tests, func(a, b Test) int {
		return cmp.Compare(a.Span.Start.Offset, b.Span.Start.Offset)
	})
}
