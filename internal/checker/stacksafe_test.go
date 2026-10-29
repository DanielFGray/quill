package checker

import (
	"strings"
	"testing"

	"quill/internal/syntax"
)

// TestStacksafeNamesEveryMissingMember covers what the regress programs cannot:
// each rule reports all its names in one message, and the marks a rule demands
// feed the other rule until the set stops growing.
func TestStacksafeNamesEveryMissingMember(t *testing.T) {
	tests := []struct {
		name   string
		source string
		want   string
	}{
		{"every path member", `
let stacksafe leaf = n -> if n <= 0 then 0 else leaf(n - 1)
h1 = n -> h2(n)
h2 = n -> leaf(n)
let stacksafe top = n -> if n <= 0 then 0 else h1(n - 1) + top(n - 1)
`, "path members h1, h2 must"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			_, diagnostics := checkSource(t, test.source)
			if !hasDiagnostic(diagnostics, "stacksafe", test.want) {
				t.Errorf("want %q in a stacksafe diagnostic: %v", test.want, diagnostics)
			}
		})
	}
}

// TestStacksafeGroupNamesBothMissing pins the plural form and the order.
func TestStacksafeGroupNamesBothMissing(t *testing.T) {
	_, diagnostics := checkSource(t, `
let stacksafe a = n -> if n <= 0 then 0 else b(n - 1)
let rec b = n -> if n <= 0 then 0 else c(n - 1)
let rec c = n -> if n <= 0 then 0 else a(n - 1)
`)
	if !hasDiagnostic(diagnostics, "stacksafe", "group members b, c must be let stacksafe too") {
		t.Errorf("group diagnostic did not list both members: %v", diagnostics)
	}
}

// TestStacksafeAcceptsMarkedClosure: a path from a marked function that never
// returns to one needs no mark, and a fully marked path is accepted.
func TestStacksafeAcceptsMarkedClosure(t *testing.T) {
	program, diagnostics := checkSource(t, `
let stacksafe leaf = n -> if n <= 0 then 0 else leaf(n - 1)
tail = n -> n + 1
let stacksafe top = n -> if n <= 0 then 0 else leaf(n - 1) + tail(n) + top(n - 1)
`)
	assertNoDiagnostics(t, diagnostics)
	if !program.Marked["leaf"] || !program.Marked["top"] || program.Marked["tail"] {
		t.Errorf("Marked = %v, want leaf and top only", program.Marked)
	}
}

// TestStacksafeMarkTravelsInTheInterface: the importer reads the exporter's bit.
func TestStacksafeMarkTravelsInTheInterface(t *testing.T) {
	lib := parseModule(t, "lib.quill", `
pub let stacksafe down = n -> if n <= 0 then 0 else down(n - 1)
pub plain = n -> n + 1
`)
	app := parseModule(t, "app.quill", `
import "lib.quill" { down, plain }
r : int = down(3) + plain(1)
`)
	programs, diagnostics := CheckAll([]*syntax.File{lib, app})
	if len(diagnostics) != 0 {
		t.Fatalf("diagnostics: %v", diagnostics)
	}
	imported := programs["app.quill"].ImportedMarked
	if !imported["down"] || imported["plain"] {
		t.Errorf("ImportedMarked = %v, want down only", imported)
	}
}

// TestStacksafeRejectsAPathThroughAValue: a top-level value cannot be marked, so a
// path through one is its own diagnostic, naming the value.
func TestStacksafeRejectsAPathThroughAValue(t *testing.T) {
	_, diagnostics := checkSource(t, `
let stacksafe leaf = n -> if n <= 0 then 0 else leaf(n - 1)
tbl = { go: leaf }
let stacksafe top = n -> if n <= 0 then 0 else tbl.go(n - 1) + top(n - 1)
`)
	if !hasDiagnostic(diagnostics, "stacksafe", "path value tbl must be a function") {
		t.Errorf("a path through a value was accepted: %v", diagnostics)
	}
}

// TestStacksafeDiagnosticsFollowSourceOrder: the path diagnostic sits above the
// group one in the source, so it comes first.
func TestStacksafeDiagnosticsFollowSourceOrder(t *testing.T) {
	_, diagnostics := checkSource(t, `
let stacksafe leaf = n -> if n <= 0 then 0 else leaf(n - 1)
helper = n -> leaf(n)
let stacksafe a = n -> if n <= 0 then 0 else helper(n) + b(n - 1)
let rec b = n -> if n <= 0 then 0 else a(n - 1)
`)
	var got []string
	for _, d := range diagnostics {
		if d.Name == "stacksafe" {
			got = append(got, d.Message)
		}
	}
	if len(got) != 2 || !strings.Contains(got[0], "path member helper") || !strings.Contains(got[1], "group member b") {
		t.Errorf("diagnostics = %q, want the path one then the group one", got)
	}
}

// TestStacksafeInstanceRule: a recursion cycle that holds a marked function and runs
// through a protocol instance is rejected and names the instance, whether the
// instance is named at the call or only passed to a polymorphic function. The
// escape, a marked function that does not use the instance, is accepted.
func TestStacksafeInstanceRule(t *testing.T) {
	const header = `
type Tree = Leaf | Node { left: Tree, right: Tree }
protocol Size<a> { size: a -> int }
`
	tests := []struct {
		name   string
		source string
		want   string // empty means accepted
	}{
		{"mono", header + `
implement Size<Tree> {
  size = t -> match t { Leaf -> 0, Node { left, right } -> 1 + total(left) + total(right) }
}
let stacksafe total = t -> Size.size(t)
`, "the instance Size Tree is in a recursion cycle with let stacksafe total"},
		{"polymorphic", header + `
implement Size<Tree> {
  size = t -> match t { Leaf -> 0, Node { left, right } -> 1 + total(left) + total(right) }
}
sized = t -> Size.size(t)
let stacksafe total = t -> sized(t)
`, "the instance Size Tree is in a recursion cycle with let stacksafe total"},
		{"escape", header + `
implement Size<Tree> {
  size = t -> total(t)
}
let stacksafe total = t -> match t { Leaf -> 0, Node { left, right } -> 1 + total(left) + total(right) }
`, ""},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			_, diagnostics := checkSource(t, test.source)
			if test.want == "" {
				assertNoDiagnostics(t, diagnostics)
			} else if !hasDiagnosticContaining(diagnostics, test.want) {
				t.Errorf("want %q: %v", test.want, diagnostics)
			}
		})
	}
}

// TestStacksafeHostSurvivesBranchOrder: the mark rides the join of branches whichever
// branch holds the Host value.
func TestStacksafeHostSurvivesBranchOrder(t *testing.T) {
	for name, cond := range map[string]string{
		"host first": `if n > 3 then makeParse(()) else (s -> 1)`,
		"host last":  `if n > 3 then (s -> 1) else makeParse(())`,
	} {
		t.Run(name, func(t *testing.T) {
			_, diagnostics := checkSource(t, `
import foreign js "m" { makeParse : unit -> (string -> int) }
let stacksafe a = n -> if n <= 0 then 0 else (`+cond+`)("1") + a(n - 1)
`)
			if !hasDiagnosticContaining(diagnostics, "a Host value") {
				t.Errorf("want a Host value rejection: %v", diagnostics)
			}
		})
	}
}

// TestStacksafeHostKeepsItsMarkInAGenericType: a type parameter takes the Host type,
// so a generic constructor needs no escape, unlike a declared plain function field.
func TestStacksafeHostKeepsItsMarkInAGenericType(t *testing.T) {
	_, diagnostics := checkSource(t, `
type Holder<a> = Hold { value: a } | Nothing
import foreign js "m" { makeParse : unit -> (string -> int) }
let stacksafe a = n -> if n <= 0 then 0 else (match Hold { value: makeParse(()) } { Hold { value: f } -> f("1"), Nothing -> 0 }) + a(n - 1)
`)
	if !hasDiagnosticContaining(diagnostics, "a Host value") || hasDiagnosticContaining(diagnostics, "plain function type") {
		t.Errorf("want only the Host call rejection: %v", diagnostics)
	}
}
