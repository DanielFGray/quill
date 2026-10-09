package main

import (
	"bytes"
	"strings"
	"testing"

	"quill/internal/inspect"
)

// The rejects demonstration files run through quill test: the file whose forms
// hold passes with exit 0, and the file with a wrong diagnostic fails with exit 1 and
// prints the message the form gives.
func TestRunTestsRejectsFilePasses(t *testing.T) {
	requireNode(t)
	var out bytes.Buffer
	status, err := runTests([]string{"../../program/tests/rejects.quill"}, runtimePath, &out)
	if err != nil {
		t.Fatal(err)
	}
	if status != 0 {
		t.Fatalf("status %d, want 0; output:\n%s", status, out.String())
	}
	for _, want := range []string{
		"ok rejects.quill: rejects \"missing argument right\"\n",
		"ok rejects.quill: accepted code runs\n",
	} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("output lacks %q; output:\n%s", want, out.String())
		}
	}
}

func TestRunTestsBrokenRejectsFileFails(t *testing.T) {
	requireNode(t)
	var out bytes.Buffer
	status, err := runTests([]string{"../../program/tests/broken-rejects.quill"}, runtimePath, &out)
	if err != nil {
		t.Fatal(err)
	}
	if status != 1 {
		t.Fatalf("status %d, want 1; output:\n%s", status, out.String())
	}
	want := "FAIL broken-rejects.quill: rejects \"too few arguments\": got missing argument right\n"
	if out.String() != want {
		t.Fatalf("output is %q, want %q", out.String(), want)
	}
}

// A production build holds no trace of a rejects form: the emitted module with
// the form is byte-identical to the same module without it.
func TestRejectsFormLeavesProductionBuildUnchanged(t *testing.T) {
	const module = `add : (left: int, right: int) -> int = (a, b) -> a + b
double = (n) -> add(n, n)
`
	const withForm = module + `rejects "missing argument right" { add(1) }
test "double doubles" = expect(double(2) == 4)
`
	without := inspect.Compile(inspect.Input{Files: []inspect.SourceFile{{Name: "m.quill", Source: module}}, Runtime: runtimePath})
	with := inspect.Compile(inspect.Input{Files: []inspect.SourceFile{{Name: "m.quill", Source: withForm}}, Runtime: runtimePath})
	if len(without.Diagnostics) > 0 || len(with.Diagnostics) > 0 {
		t.Fatalf("diagnostics: without %v, with %v", without.Diagnostics, with.Diagnostics)
	}
	if len(with.Files) != 1 || len(without.Files) != 1 {
		t.Fatalf("got %d and %d emitted files, want 1 each", len(with.Files), len(without.Files))
	}
	if with.Files[0].Emitted != without.Files[0].Emitted {
		t.Fatalf("the production build changed with a rejects form present:\nwith:\n%s\nwithout:\n%s", with.Files[0].Emitted, without.Files[0].Emitted)
	}
}
