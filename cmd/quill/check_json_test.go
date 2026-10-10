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
	var diagnostics []json.RawMessage
	if err := json.Unmarshal(stdout.Bytes(), &diagnostics); err != nil {
		t.Fatalf("stdout is not a JSON array: %v\n%s", err, stdout.String())
	}
	if len(diagnostics) == 0 {
		t.Fatal("stdout array holds no diagnostics")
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
