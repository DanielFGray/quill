package main

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// logLines renders literal log lines: file, hash, outcome and the first diagnostic's
// kind and message ("" for none).
func logLines(rows ...[5]string) string {
	var b strings.Builder
	for _, r := range rows {
		e := logEntry{At: "2026-11-16T00:00:00Z", Command: "check", File: r[0], Hash: r[1], Outcome: r[2], Diagnostics: []logDiagnostic{}}
		if r[3] != "" {
			e.Diagnostics = append(e.Diagnostics, logDiagnostic{Phase: "check", Kind: r[3], Line: 1, Message: r[4]})
		}
		data, _ := json.Marshal(e)
		b.Write(data)
		b.WriteByte('\n')
	}
	return b.String()
}

func TestLogStatsSummarisesAttemptSeries(t *testing.T) {
	log := logLines(
		[5]string{"/a.quill", "h1", "compiled", "", ""}, // first attempt compiled
		[5]string{"/b.quill", "h1", "rejected", "S11", "S11: type Option is undeclared"},
		[5]string{"/b.quill", "h1", "rejected", "S11", "S11: type Option is undeclared"}, // rerun, unchanged: skipped
		[5]string{"/b.quill", "h2", "rejected", "P17", "expected P17 ValueDecl: use = here"},
		[5]string{"/b.quill", "h3", "tests-failed", "", ""}, // compiled after two rejections
		[5]string{"/c.quill", "h1", "rejected", "S11", "S11: type Result is undeclared"},
		[5]string{"/c.quill", "h2", "rejected", "S8", "S8: record has no such field"}, // never compiled
	)
	path := filepath.Join(t.TempDir(), "log.jsonl")
	if err := os.WriteFile(path, []byte(log), 0o644); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := logStats(path, &out); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"files: 3\n",
		"compiled at the first attempt: 1 of 3 (33%)\n",
		"median retries to compile: 1 (over 2 files that compiled)\n", // retries 0 and 2
		"never compiled: 1\n  /c.quill\n",
		"    2  S11  S11: type Option is undeclared\n", // b's first, c's first; b's rerun not counted
		"    1  P17  ",
		"    1  S8  ",
	} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("stats lack %q; output:\n%s", want, out.String())
		}
	}
}

func TestDiagnosticKindIsTheLeadingCodeElseThePhase(t *testing.T) {
	for _, c := range []struct{ phase, message, want string }{
		{"check", "S11: type Option is undeclared", "S11"},
		{"parse", "expected P17 ValueDecl: use = here", "P17"},
		{"check", "S13a: something", "S13a"},
		{"check", "extra argument 2", "check"},
	} {
		if got := diagnosticKind(c.phase, c.message); got != c.want {
			t.Errorf("kind of %q = %q, want %q", c.message, got, c.want)
		}
	}
}

// buildQuill compiles the command once so a test can run it as a user does, with
// environment variables.
func buildQuill(t *testing.T) string {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "quill")
	if out, err := exec.Command("go", "build", "-o", bin, ".").CombinedOutput(); err != nil {
		t.Fatalf("go build: %v\n%s", err, out)
	}
	return bin
}

func TestCheckWithQuillLogAppendsOneLinePerRun(t *testing.T) {
	bin := buildQuill(t)
	dir := t.TempDir()
	rejected := filepath.Join(dir, "rejected.quill")
	accepted := filepath.Join(dir, "accepted.quill")
	if err := os.WriteFile(rejected, []byte("f : Option<int> -> int = o -> 1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(accepted, []byte("x : int = 1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	logPath := filepath.Join(dir, "log.jsonl")
	for _, f := range []string{rejected, accepted} {
		cmd := exec.Command(bin, "check", f)
		cmd.Env = append(os.Environ(), "QUILL_LOG="+logPath)
		_ = cmd.Run() // the rejected file exits 1; the log is what is under test
	}
	entries, err := readLog(logPath)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 2 {
		t.Fatalf("%d lines, want 2: %+v", len(entries), entries)
	}
	if e := entries[0]; e.Command != "check" || e.File != rejected || e.Outcome != "rejected" || len(e.Diagnostics) != 1 || e.Diagnostics[0].Kind != "S11" || e.Diagnostics[0].Line != 1 || len(e.Hash) != 64 {
		t.Errorf("rejected line: %+v", e)
	}
	if e := entries[1]; e.File != accepted || e.Outcome != "compiled" || len(e.Diagnostics) != 0 {
		t.Errorf("accepted line: %+v", e)
	}
}

func TestCheckWithoutQuillLogWritesNoFile(t *testing.T) {
	bin := buildQuill(t)
	dir := t.TempDir()
	entry := filepath.Join(dir, "a.quill")
	if err := os.WriteFile(entry, []byte("x : int = 1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(bin, "check", entry)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "QUILL_LOG=")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("check: %v\n%s", err, out)
	}
	names, _ := filepath.Glob(filepath.Join(dir, "*"))
	if len(names) != 1 {
		t.Errorf("files after a check with QUILL_LOG unset: %v", names)
	}
}

func TestLogWriteFailureOnlyWarns(t *testing.T) {
	bin := buildQuill(t)
	dir := t.TempDir()
	entry := filepath.Join(dir, "a.quill")
	if err := os.WriteFile(entry, []byte("x : int = 1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(bin, "check", entry)
	cmd.Env = append(os.Environ(), "QUILL_LOG="+filepath.Join(dir, "no-such-dir", "log"))
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("check failed on a log write error: %v", err)
	}
	if !strings.Contains(stderr.String(), "QUILL_LOG") {
		t.Errorf("no warning; stderr: %q", stderr.String())
	}
}
