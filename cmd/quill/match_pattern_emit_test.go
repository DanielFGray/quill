package main

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestBuildRefusesUnloweredMatchPatterns(t *testing.T) {
	for _, test := range []struct{ source, diagnostic string }{
		{"value = match 1 { 1 -> 1, _ -> 0 }\nmain = ok(value)\n", "literal match patterns"},
		{"value = match true { true if true -> 1, _ -> 0 }\nmain = ok(value)\n", "guarded match arms"},
		{"type MatchToken = | TokenValue {value: int}\ntype MatchWrapper = | WrapItem {item: MatchToken}\nvalue = match WrapItem {item: TokenValue {value: 1}} {\n  WrapItem {item: TokenValue {value: item}} -> item\n}\nmain = ok(value)\n", "nested constructor field patterns"},
	} {
		entry := filepath.Join(t.TempDir(), "main.quill")
		writeFixture(t, entry, test.source)
		err := build(entry, "./runtime.js", t.TempDir(), false, false)
		if err == nil || !strings.Contains(err.Error(), test.diagnostic) {
			t.Errorf("build should name %s, got %v", test.diagnostic, err)
		}
		if strings.Contains(test.diagnostic, "nested constructor") && !strings.Contains(err.Error(), entry+":4:3:") {
			t.Errorf("build refusal location = %v, want %s:4:3", err, entry)
		}
	}
}
