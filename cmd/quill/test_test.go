package main

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// The runner's output is one line per test, and the exit status is 1 exactly when
// a test fails. These run the real runtime under node, so they skip without node,
// as the other node tests do.
const runtimePath = "../../runtime/js/index.js"

func requireNode(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("node is not on the PATH; quill test runs the tests under node")
	}
}

func TestRunTestsPassingFile(t *testing.T) {
	requireNode(t)
	var out bytes.Buffer
	status, err := runTests([]string{"../../program/tests/arithmetic.quill"}, runtimePath, &out)
	if err != nil {
		t.Fatal(err)
	}
	if status != 0 {
		t.Fatalf("status %d, want 0; output:\n%s", status, out.String())
	}
	for _, want := range []string{
		"ok arithmetic.quill: double doubles\n",
		"ok arithmetic.quill: double of zero is zero\n",
	} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("output lacks %q; output:\n%s", want, out.String())
		}
	}
	// One entry prints no path header: its output is the test lines alone.
	if strings.HasPrefix(out.String(), "== ") {
		t.Errorf("a single entry printed a path header; output:\n%s", out.String())
	}
}

func TestRunTestsMixedValueAndEffectBlock(t *testing.T) {
	requireNode(t)
	entry := "../../program/showcase/mixed-blocks.quill"
	var out bytes.Buffer
	status, err := runTests([]string{entry}, runtimePath, &out)
	if err != nil {
		t.Fatal(err)
	}
	if status != 0 || !strings.Contains(out.String(), "ok mixed-blocks.quill: blocks in nested expressions\n") {
		t.Fatalf("status %d; output:\n%s", status, out.String())
	}
}

func TestRunTestsFailingFilePrintsItsMessage(t *testing.T) {
	requireNode(t)
	var out bytes.Buffer
	status, err := runTests([]string{"../../program/tests/broken.quill"}, runtimePath, &out)
	if err != nil {
		t.Fatal(err)
	}
	if status != 1 {
		t.Fatalf("status %d, want 1; output:\n%s", status, out.String())
	}
	want := "FAIL broken.quill: double triples by mistake: expect(double(3) == 8) failed\n"
	if !strings.Contains(out.String(), want) {
		t.Errorf("output lacks %q; output:\n%s", want, out.String())
	}
	if !strings.Contains(out.String(), "ok broken.quill: double doubles\n") {
		t.Errorf("the passing test in the same file did not print ok; output:\n%s", out.String())
	}
}

func TestRunTestsChecksIntArithmetic(t *testing.T) {
	requireNode(t)
	entry := filepath.Join(t.TempDir(), "overflow.quill")
	source := "test \"int overflow\" = expect(9007199254740991 + 1 == 0)\n"
	if err := os.WriteFile(entry, []byte(source), 0o600); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	status, err := runTests([]string{entry}, runtimePath, &out)
	if err != nil {
		t.Fatal(err)
	}
	if status != 1 {
		t.Fatalf("status %d, want 1; output:\n%s", status, out.String())
	}
	want := "FAIL overflow.quill: int overflow: defect: Error: int + out of range: 9007199254740991 + 1"
	if !strings.Contains(out.String(), want) {
		t.Fatalf("output lacks %q; output:\n%s", want, out.String())
	}
}

// The sign-up program's tests supply its modules with fakes in a provide, and show
// the build strategies at run time: one build for each layer value, fresh, lazy, and a
// cached load in a build step (design.md#build-strategies, design.md#build-failure).
func TestSignupProgramTests(t *testing.T) {
	requireNode(t)
	var out bytes.Buffer
	status, err := runTests([]string{"../../program/signup/signup_test.quill"}, runtimePath, &out)
	if err != nil {
		t.Fatal(err)
	}
	if status != 0 {
		t.Fatalf("status %d; output:\n%s", status, out.String())
	}
	for _, name := range []string{
		"a new name gets a welcome mail, which the fake outbox keeps",
		"a name the directory knows is taken",
		"the directory loads its names once for every lookup",
		"lookups that start while the names load wait for that one load",
		"a directory that cannot load fails each lookup and tries once",
		"fresh gives the mail label an outbox of its own",
		"a lazy report that the run does not read is never built",
		"a lazy report is built at its first read, once",
	} {
		if !strings.Contains(out.String(), "ok signup_test.quill: "+name+"\n") {
			t.Errorf("no ok line for %q; output:\n%s", name, out.String())
		}
	}
}

// A call of a module's member reads Clock when the call runs, so a provide of the test
// clock around any caller reaches it: a member and a value over the label in the
// module's own tests, the same calls from an importer, and a module that reads Clock
// in a build step and that the provide names beside the clock, eagerly or lazily
// (design.md#build-captures, design.md#provide-a-module). An expect fails on the real
// clock, whose time is not the one the test set.
func TestModuleCallReadsTheClockWhenItRuns(t *testing.T) {
	requireNode(t)
	var out bytes.Buffer
	status, err := runTests([]string{
		"../../regress/module-call-reads-clock-accepted.quill",
		"../../regress/module-call-reads-clock-importer-accepted.quill",
		"../../regress/module-build-step-accepted.quill",
	}, runtimePath, &out)
	if err != nil {
		t.Fatal(err)
	}
	if status != 0 {
		t.Fatalf("status %d; output:\n%s", status, out.String())
	}
	for _, line := range []string{
		"module-call-reads-clock-accepted.quill: a member call reads the provided clock",
		"module-call-reads-clock-accepted.quill: a value over the label reads the provided clock",
		"module-call-reads-clock-importer-accepted.quill: an importer's call reads the provided clock",
		"module-call-reads-clock-importer-accepted.quill: an importer's value over the label reads the provided clock",
		"module-call-reads-clock-importer-accepted.quill: a provide that also names the module builds it there",
		"module-build-step-accepted.quill: a provide builds the module it names on its other keys",
		"module-build-step-accepted.quill: a lazy key is built on its other keys too",
	} {
		if !strings.Contains(out.String(), "ok "+line+"\n") {
			t.Errorf("no ok line for %q; output:\n%s", line, out.String())
		}
	}
}

// A module that reads Clock in a build step tests that read in its own file: a test
// reads its module as an importer does, so a provide of Self.layer beside the test
// clock builds the module on the test clock. A member and a value over the label read
// that one build, a test that reads nothing of the module needs no clock, and each
// test builds the module again (design.md#test-is-an-effect).
func TestOwnTestProvidesItsModule(t *testing.T) {
	requireNode(t)
	var out bytes.Buffer
	status, err := runTests([]string{"../../regress/own-test-provides-self-accepted.quill"}, runtimePath, &out)
	if err != nil {
		t.Fatal(err)
	}
	if status != 0 {
		t.Fatalf("status %d; output:\n%s", status, out.String())
	}
	for _, name := range []string{
		"a test that reads nothing of the module needs no clock",
		"a provide builds the module on the test clock",
		"a member and a value over the label read one build",
		"each test builds the module again",
	} {
		if !strings.Contains(out.String(), "ok own-test-provides-self-accepted.quill: "+name+"\n") {
			t.Errorf("no ok line for %q; output:\n%s", name, out.String())
		}
	}
}

// A layer made by effect from quill/layer runs its setup when a provide builds it: two
// reads in one provide share what the setup made, a second provide builds it again, and
// a build that needs another module reads the provide's other key (design.md#layer-type).
func TestLayerEffectRunsItsSetupOncePerProvide(t *testing.T) {
	requireNode(t)
	var out bytes.Buffer
	status, err := runTests([]string{"../../regress/layer-effect-accepted.quill", "../../regress/layer-needs-accepted.quill"}, runtimePath, &out)
	if err != nil {
		t.Fatal(err)
	}
	if status != 0 {
		t.Fatalf("status %d; output:\n%s", status, out.String())
	}
	for _, line := range []string{
		"layer-effect-accepted.quill: an effectful layer is built once for its provide",
		"layer-effect-accepted.quill: each provide builds the layer again",
		"layer-needs-accepted.quill: a layer's build reads the provide's other key",
	} {
		if !strings.Contains(out.String(), "ok "+line+"\n") {
			t.Errorf("no ok line for %q; output:\n%s", line, out.String())
		}
	}
}

// Two entries with one file name in different directories are two programs: both
// run, and the output names each path before its lines. Before entries were
// loaded separately, the second one's output replaced the first's.
func TestRunTestsKeepsSameNamedEntriesApart(t *testing.T) {
	requireNode(t)
	dir := t.TempDir()
	first := filepath.Join(dir, "a", "t.quill")
	second := filepath.Join(dir, "b", "t.quill")
	for path, source := range map[string]string{
		first:  "test \"from a\" = expect(1 == 1)\n",
		second: "test \"from b\" = expect(1 == 2)\n",
	} {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(source), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	var out bytes.Buffer
	status, err := runTests([]string{first, second}, runtimePath, &out)
	if err != nil {
		t.Fatal(err)
	}
	if status != 1 {
		t.Fatalf("status %d, want 1; output:\n%s", status, out.String())
	}
	for _, want := range []string{
		"== " + first + "\nok t.quill: from a\n",
		"== " + second + "\nFAIL t.quill: from b: expect(1 == 2) failed\n",
	} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("output lacks %q; output:\n%s", want, out.String())
		}
	}
}

// An entry given twice runs once.
func TestRunTestsRunsARepeatedEntryOnce(t *testing.T) {
	requireNode(t)
	entry := "../../program/tests/arithmetic.quill"
	var out bytes.Buffer
	if _, err := runTests([]string{entry, entry}, runtimePath, &out); err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(out.String(), "ok arithmetic.quill: double doubles\n"); n != 1 {
		t.Fatalf("the first test ran %d times, want 1; output:\n%s", n, out.String())
	}
}

// check prints a path header only when it is given several entries, so one
// file's diagnostics read as they did before entries were checked separately.
func TestCheckHeaderAppearsOnlyForSeveralEntries(t *testing.T) {
	dir := t.TempDir()
	one := filepath.Join(dir, "a", "bad.quill")
	two := filepath.Join(dir, "b", "bad.quill")
	for _, path := range []string{one, two} {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("main = ok(missing)\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	single, err := check([]string{one})
	if err != nil || len(allDiagnostics(single)) == 0 {
		t.Fatalf("one entry: want diagnostics, got %v", err)
	}
	if text := checkText(single); strings.HasPrefix(text, "== ") {
		t.Fatalf("one entry: want diagnostics without a header, got:\n%s", text)
	}
	both, err := check([]string{one, two})
	if err != nil {
		t.Fatal(err)
	}
	text := checkText(both)
	for _, want := range []string{"== " + one + "\n", "== " + two + "\n"} {
		if !strings.Contains(text, want) {
			t.Errorf("two entries: output lacks header %q; got:\n%s", want, text)
		}
	}
}

// A file that does not check runs no test: the compile error is returned.
func TestRunTestsRefusesMissingEntry(t *testing.T) {
	var out bytes.Buffer
	if _, err := runTests([]string{"../../program/tests/does-not-exist.quill"}, runtimePath, &out); err == nil {
		t.Fatal("a missing entry ran")
	}
	if out.Len() != 0 {
		t.Fatalf("a missing entry printed output: %s", out.String())
	}
}
