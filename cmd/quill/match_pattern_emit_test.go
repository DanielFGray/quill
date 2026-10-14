package main

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestBuildRefusesUnsupportedMatchPatterns(t *testing.T) {
	for _, test := range []struct{ source, diagnostic string }{
		{"value = match 1 { 1 -> 1, _ -> 0 }\nmain = ok(value)\n", "literal match patterns"},
		{"value = match true { true if true -> 1, _ -> 0 }\nmain = ok(value)\n", "guarded match arms"},
	} {
		entry := filepath.Join(t.TempDir(), "main.quill")
		writeFixture(t, entry, test.source)
		err := build(entry, "./runtime.js", t.TempDir(), false, false)
		if err == nil || !strings.Contains(err.Error(), test.diagnostic) {
			t.Errorf("build should name %s, got %v", test.diagnostic, err)
		}
	}
}

func TestBuildAcceptsNestedConstructorPatterns(t *testing.T) {
	entry := filepath.Join(t.TempDir(), "main.quill")
	source := `type MatchToken = | TokenValue {value: int}
type MatchWrapper = | WrapItem {item: MatchToken}
value = match WrapItem {item: TokenValue {value: 1}} {
  WrapItem {item: TokenValue {value: item}} -> item
}
main = ok(value)
`
	writeFixture(t, entry, source)
	if err := build(entry, "./runtime.js", t.TempDir(), false, false); err != nil {
		t.Fatalf("build should lower nested constructor patterns, got %v", err)
	}
}
