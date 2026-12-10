package program_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"quill/internal/checker"
	"quill/internal/modulepath"
)

// TestScopedReads holds the scoped-reads program to the status its first line
// declares. Each case models one failure from tavern's scoped-reads review,
// under the same mechanism:
//
//	-- scoped-reads: rejects <diagnostic substring>   the bad form fails to check
//	-- scoped-reads: compiles                         the scoped form checks
//	-- scoped-reads: not-caught <finding>            the bug checks, so types miss it
//
// A read handler carries no row annotation of its own: the closed row lives at
// the one registration boundary, web.quill, and a handler with more
// requirements is refused at the registration call. An unregistered handler is
// held to no row at all, which is the read-unregistered-repo finding.
//
// The declaration is the source of truth in both directions: a bad form that
// stops failing is a regression, a scoped form that stops checking is a
// regression, and a not-caught case that starts failing means the types caught
// something and the finding must change with it.
func TestScopedReads(t *testing.T) {
	cases := []scopedReadsCase{
		{file: "read-message-events-repo.quill", kind: "rejects", diagnostic: "row labels differ", count: 6},
		{file: "read-message-events-scoped.quill", kind: "compiles"},
		{file: "read-settings-channels-repo.quill", kind: "rejects", diagnostic: "row labels differ", count: 2},
		{file: "read-settings-channels-scoped.quill", kind: "compiles"},
		{file: "read-bare-id.quill", kind: "rejects", diagnostic: "missing argument", count: 1},
		{file: "read-repo-direct.quill", kind: "rejects", diagnostic: "row labels differ", count: 3},
		{file: "read-inventory-scoped.quill", kind: "compiles"},
		{file: "read-unregistered-repo.quill", kind: "not-caught"},
		{file: "edit-no-view-check.quill", kind: "rejects", diagnostic: "requires canView(scope, id)", count: 1},
		{file: "edit-scoped.quill", kind: "compiles"},
		{file: "grant-no-authority.quill", kind: "rejects", diagnostic: "requires mayGrant(scope, role)", count: 1},
		{file: "grant-ignores-overwrites.quill", kind: "not-caught"},
		{file: "grant-scoped.quill", kind: "compiles"},
	}
	for _, c := range cases {
		t.Run(c.file, func(t *testing.T) {
			declared := scopedReadsStatus(t, c.file)
			if declared != c.kind {
				t.Fatalf("first line declares %q, table expects %q", declared, c.kind)
			}
			diagnostics := buildScopedReads(t, c.file)
			switch c.kind {
			case "compiles", "not-caught":
				if len(diagnostics) != 0 {
					t.Fatalf("%s declared %s but stopped building: %s", c.file, c.kind, strings.Join(diagnostics, "; "))
				}
			case "rejects":
				if len(diagnostics) != c.count {
					t.Fatalf("%s produced %d diagnostics, want %d:\n%s", c.file, len(diagnostics), c.count, strings.Join(diagnostics, "\n"))
				}
				for _, diagnostic := range diagnostics {
					if !strings.Contains(diagnostic, c.diagnostic) {
						t.Fatalf("%s diagnostic does not contain %q: %s", c.file, c.diagnostic, diagnostic)
					}
				}
			}
		})
	}
}

type scopedReadsCase struct {
	file       string
	kind       string // "rejects", "compiles", or "not-caught"
	diagnostic string // the substring a rejects case must produce
	count      int    // the number of diagnostics a rejects case must produce
}

// scopedReadsStatus reads the status a case file's first line declares.
func scopedReadsStatus(t *testing.T, name string) string {
	t.Helper()
	source, err := os.ReadFile(filepath.Join("scoped_reads", name))
	if err != nil {
		t.Fatal(err)
	}
	first, _, _ := strings.Cut(string(source), "\n")
	first = strings.TrimSpace(first)
	const prefix = "-- scoped-reads:"
	if !strings.HasPrefix(first, prefix) {
		t.Fatalf("%s: first line %q does not declare a scoped-reads status", name, first)
	}
	status := strings.TrimSpace(strings.TrimPrefix(first, prefix))
	for _, kind := range []string{"rejects", "compiles", "not-caught"} {
		if status == kind || strings.HasPrefix(status, kind+" ") {
			return kind
		}
	}
	t.Fatalf("%s: first line %q has an unknown scoped-reads status", name, first)
	return ""
}

// buildScopedReads checks one case file and the modules it imports, and returns
// the diagnostics that stopped it, or nil when it checked.
func buildScopedReads(t *testing.T, name string) []string {
	t.Helper()
	entry, err := filepath.Abs(filepath.Join("scoped_reads", name))
	if err != nil {
		t.Fatal(err)
	}
	files, err := modulepath.Load(entry)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	_, diagnostics := checker.CheckAll(files)
	messages := make([]string, 0, len(diagnostics))
	for _, diagnostic := range diagnostics {
		messages = append(messages, diagnostic.Error())
	}
	return messages
}
