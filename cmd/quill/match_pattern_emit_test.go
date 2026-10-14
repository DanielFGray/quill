package main

import (
	"path/filepath"
	"testing"
)

func TestBuildAcceptsGuardedMatchPatterns(t *testing.T) {
	entry := filepath.Join(t.TempDir(), "main.quill")
	writeFixture(t, entry, "value = match true { true if true -> 1, _ -> 0 }\nmain = ok(value)\n")
	if err := build(entry, "./runtime.js", t.TempDir(), false, false); err != nil {
		t.Fatalf("build should lower guarded match arms, got %v", err)
	}
}

func TestBuildAcceptsLiteralPatterns(t *testing.T) {
	entry := filepath.Join(t.TempDir(), "main.quill")
	source := `imageType = value -> match value {
  "jpg" -> 1,
  "png" -> 2,
  _ -> 3
}
integer = value -> match value { 7 -> 70, other -> other }
floatZero = value -> match value { -0.0 -> 1, _ -> 2 }
main = ok(imageType("jpg") + integer(9) + floatZero(0.0))
`
	writeFixture(t, entry, source)
	if err := build(entry, "./runtime.js", t.TempDir(), false, false); err != nil {
		t.Fatalf("build should lower literal patterns, got %v", err)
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
