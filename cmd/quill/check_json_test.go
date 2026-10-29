package main

import (
	"bytes"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
)

// TestCheckJSONWritesDiagnosticsToStdout checks a rejected file with -json. The
// diagnostics array is the stdout a tool reads, and stderr stays empty.
func TestCheckJSONWritesDiagnosticsToStdout(t *testing.T) {
	src := t.TempDir()
	entry := filepath.Join(src, "a.quill")
	writeFixture(t, entry, "pub bad : int\nbad = \"x\"\n")
	results, err := check([]string{entry})
	if err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	if err := writeCheck(results, true, &stdout, &stderr); err != nil {
		t.Fatal(err)
	}
	if stderr.Len() != 0 {
		t.Fatalf("stderr = %q, want empty", stderr.String())
	}
	var report struct {
		Diagnostics []json.RawMessage `json:"diagnostics"`
		Obligations []json.RawMessage `json:"obligations"`
	}
	if err := json.Unmarshal(stdout.Bytes(), &report); err != nil {
		t.Fatalf("stdout is not a JSON object: %v\n%s", err, stdout.String())
	}
	if len(report.Diagnostics) == 0 {
		t.Fatal("stdout holds no diagnostics")
	}
}

// TestCheckTextWritesDiagnosticsToStderr checks the same file without -json. The
// text goes to stderr and nothing to stdout.
func TestCheckTextWritesDiagnosticsToStderr(t *testing.T) {
	src := t.TempDir()
	entry := filepath.Join(src, "a.quill")
	writeFixture(t, entry, "pub bad : int\nbad = \"x\"\n")
	results, err := check([]string{entry})
	if err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	if err := writeCheck(results, false, &stdout, &stderr); err != nil {
		t.Fatal(err)
	}
	if stdout.Len() != 0 {
		t.Fatalf("stdout = %q, want empty", stdout.String())
	}
	if !strings.Contains(stderr.String(), "a.quill:") {
		t.Fatalf("stderr does not locate the diagnostic:\n%s", stderr.String())
	}
}

// TestCheckCleanFileWritesNothing checks that a program with no diagnostics writes
// neither stream, so the command's only output on success is its exit status.
func TestCheckCleanFileWritesNothing(t *testing.T) {
	src := t.TempDir()
	entry := filepath.Join(src, "a.quill")
	writeFixture(t, entry, "main = ok(1)\n")
	results, err := check([]string{entry})
	if err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	if err := writeCheck(results, true, &stdout, &stderr); err != nil {
		t.Fatal(err)
	}
	if len(allDiagnostics(results)) != 0 || stdout.Len() != 0 || stderr.Len() != 0 {
		t.Fatalf("clean check: diagnostics %d, stdout %q, stderr %q", len(allDiagnostics(results)), stdout.String(), stderr.String())
	}
}

// TestCheckListsAssumedObligations checks that a clean file with an assume prints one line
// per unproved result, with its location, on stdout (design.md#assume).
func TestCheckListsAssumedObligations(t *testing.T) {
	src := t.TempDir()
	entry := filepath.Join(src, "a.quill")
	writeFixture(t, entry, "fact owns(who)\nassume f : (who: int) -> int where r -> owns(who)\nf = who -> who\nmain = ok(())\n")
	results, err := check([]string{entry})
	if err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	if err := writeCheck(results, false, &stdout, &stderr); err != nil {
		t.Fatal(err)
	}
	want := entry + ":3:12: assumed: f states owns(who)\n"
	if stdout.String() != want || stderr.Len() != 0 {
		t.Fatalf("stdout = %q, stderr = %q, want stdout %q", stdout.String(), stderr.String(), want)
	}
}

// TestCheckJSONCarriesObligations checks that -json lists the obligations of a clean file
// beside an empty diagnostics array.
func TestCheckJSONCarriesObligations(t *testing.T) {
	entry := filepath.Join(t.TempDir(), "a.quill")
	writeFixture(t, entry, "fact owns(who)\nassume f : (who: int) -> int where r -> owns(who)\nf = who -> who\nmain = ok(())\n")
	results, err := check([]string{entry})
	if err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	if err := writeCheck(results, true, &stdout, &stderr); err != nil {
		t.Fatal(err)
	}
	var report struct {
		Diagnostics []json.RawMessage
		Obligations []struct {
			Binding, Fact string
			Span          struct{ Start struct{ Line, Col int } }
		}
	}
	if err := json.Unmarshal(stdout.Bytes(), &report); err != nil {
		t.Fatalf("stdout is not a JSON object: %v\n%s", err, stdout.String())
	}
	if len(report.Diagnostics) != 0 || len(report.Obligations) != 1 {
		t.Fatalf("report = %s", stdout.String())
	}
	if o := report.Obligations[0]; o.Binding != "f" || o.Fact != "owns(who)" || o.Span.Start.Line != 3 {
		t.Fatalf("obligation = %+v", o)
	}
}
