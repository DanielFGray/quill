package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"quill/internal/gaps"
	"quill/internal/inspect"
)

// TestLedgerIsCurrent counts the corpus afresh and fails on any difference from
// doc/gaps.md, a rise or a fall, naming the program and the kind. A checker that stops
// checking must not quietly turn a rejected program into a gap (design.md#proof-gap-ledger).
func TestLedgerIsCurrent(t *testing.T) {
	root := filepath.Join("..", "..")
	entries, err := gaps.Corpus(root)
	if err != nil {
		t.Fatal(err)
	}
	text, err := os.ReadFile(filepath.Join(root, "doc", "gaps.md"))
	if err != nil {
		t.Fatalf("doc/gaps.md is missing; run %s: %v", gaps.Command, err)
	}
	recorded, err := gaps.Parse(string(text))
	if err != nil {
		t.Fatal(err)
	}
	if differences := gaps.Differences(recorded, entries); len(differences) > 0 {
		t.Fatalf("doc/gaps.md differs from the corpus; run %s and say in the commit body why each count changed:\n%s",
			gaps.Command, strings.Join(differences, "\n"))
	}
	if string(text) != gaps.Render(entries) {
		t.Fatalf("doc/gaps.md has the right counts but is not the generated text; run %s", gaps.Command)
	}
}

func TestDifferencesNameProgramAndKind(t *testing.T) {
	entries := []gaps.Entry{
		{Path: "regress/a.quill", Gaps: inspect.Gaps{Assume: 2}},
		{Path: "regress/b.quill", Gaps: inspect.Gaps{CheckedRefused: 1}},
		{Path: "regress/new.quill", Gaps: inspect.Gaps{OpaqueApplication: 1}},
		{Path: "regress/fell.quill"},
		{Path: "regress/clean.quill"},
	}
	recorded := map[string]inspect.Gaps{
		"regress/a.quill":    {Assume: 3},
		"regress/b.quill":    {CheckedRefused: 1},
		"regress/gone.quill": {},
		"regress/fell.quill": {},
	}
	want := []string{
		"regress/a.quill: assume was 3, now 2",
		"regress/fell.quill: has a ledger line with all counts zero",
		"regress/gone.quill: has a ledger line, but the program is not in the corpus",
		"regress/new.quill: opaque-application was 0, now 1",
	}
	got := gaps.Differences(recorded, entries)
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("differences:\ngot  %q\nwant %q", got, want)
	}
}

func TestRenderParseRoundTrip(t *testing.T) {
	entries := []gaps.Entry{
		{Path: "program/x/y.quill", Gaps: inspect.Gaps{Assume: 1, OpaqueApplication: 4, CheckedRefused: 2}},
		{Path: "regress/clean.quill"},
	}
	text := gaps.Render(entries) // clean.quill has no gaps and no line
	if !strings.Contains(text, "program/x/y.quill assume=1 opaque-application=4 checked-refused=2\n") ||
		strings.Contains(text, "regress/clean.quill") {
		t.Fatalf("ledger text:\n%s", text)
	}
	recorded, err := gaps.Parse(text)
	if err != nil {
		t.Fatal(err)
	}
	if differences := gaps.Differences(recorded, entries); len(differences) > 0 {
		t.Fatalf("round trip differs: %v", differences)
	}
}
