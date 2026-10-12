package checker

import (
	"testing"

	"quill/internal/syntax"
)

func TestDistinctImportedProtocolRequirementsRemainDistinct(t *testing.T) {
	left := parseModule(t, "left.quill", `
pub protocol Read<a> { read: a -> int }
pub left : Read<a> => a -> int = x -> Read.read(x)
`)
	right := parseModule(t, "right.quill", `
pub protocol Read<a> { read: a -> int }
pub right : Read<a> => a -> int = x -> Read.read(x)
`)
	app := parseModule(t, "app.quill", `
import "left.quill" { left }
import "right.quill" { right }
pub combined = x -> left(x) + right(x)
`)
	programs, diagnostics := CheckAll([]*syntax.File{left, right, app})
	if len(diagnostics) != 0 {
		t.Fatal(diagnostics)
	}
	for _, binding := range programs["app.quill"].Bindings {
		if binding.Name == "combined" {
			if len(binding.Dictionaries) != 2 {
				t.Fatalf("distinct declaring modules require two dictionaries, got %d: %#v", len(binding.Dictionaries), binding.Dictionaries)
			}
			modules := map[string]bool{}
			for _, predicate := range binding.Dictionaries {
				if predicate.Protocol != "Read" {
					t.Fatalf("unexpected protocol: %#v", predicate)
				}
				modules[predicate.Module] = true
			}
			if !modules["left.quill"] || !modules["right.quill"] {
				t.Fatalf("protocol declaration modules were lost: %#v", binding.Dictionaries)
			}
			return
		}
	}
	t.Fatal("combined binding missing")
}
