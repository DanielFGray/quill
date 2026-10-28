package checker

import (
	"os"
	"path/filepath"
	"quill/internal/modulepath"
	"quill/internal/types"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestGatherClosedHeterogeneousRecordTypes(t *testing.T) {
	program, diagnostics := checkSource(t, `
service clock : { now: unit -> int }
error Boom { why: string }
gathered = Gather.gather({ a: clock.now(()), b: err(Boom { why: "x" }) })
`)
	if len(diagnostics) != 0 {
		t.Fatalf("diagnostics: %v", diagnostics)
	}
	for _, binding := range program.Bindings {
		if binding.Name != "gathered" {
			continue
		}
		got := types.Print(binding.Type)
		if !strings.Contains(got, "clock:") || !strings.Contains(got, "Boom") || !strings.Contains(got, "a:") || !strings.Contains(got, "b:") {
			t.Fatalf("gathered type = %s", got)
		}
		return
	}
	t.Fatal("gathered binding missing")
}

func TestGatherInfersUnresolvedFieldEffects(t *testing.T) {
	// Pre-fix: field left must be an Effect (generic pair helper).
	// Post-fix: unresolved record fields constrain to Effect and discharge.
	_, diagnostics := checkSource(t, `
pair = (left, right) -> Gather.gather({ left: left, right: right })
used : Effect<{}, never, { left: int, right: string }> = pair(ok(1), ok("text"))
`)
	if len(diagnostics) != 0 {
		t.Fatalf("inferred fields: %v", diagnostics)
	}
}

func TestGatherRejectsNonEffectArrayAndOpenRecord(t *testing.T) {
	_, diagnostics := checkSource(t, `bad = Gather.gather({ a: 1 })`)
	if !hasDiagnostic(diagnostics, "Gather", "Gather field a must be an Effect") {
		t.Fatalf("non-Effect field: %v", diagnostics)
	}
	for _, diagnostic := range diagnostics {
		if diagnostic.Span.Start.Line == 0 && diagnostic.Span.Start.Column == 0 {
			t.Fatalf("zero-span diagnostic: %v", diagnostic)
		}
	}
	_, diagnostics = checkSource(t, `bad = Gather.gather([ok(1)])`)
	if !hasDiagnostic(diagnostics, "Gather", "Gather requires a closed record of Effects") {
		t.Fatalf("array input: %v", diagnostics)
	}
	_, diagnostics = checkSource(t, `
bad : { a: Effect<{}, never, int> | r } -> Effect<{}, never, { a: int }> = row -> Gather.gather(row)
`)
	if !hasDiagnostic(diagnostics, "Gather", "Gather rejects an open record") {
		t.Fatalf("open record: %v", diagnostics)
	}
}

func TestGatherMergesDuplicateRequirementLabels(t *testing.T) {
	_, diagnostics := checkSource(t, `
service clock : { now: unit -> int }
gathered = Gather.gather({ a: clock.now(()), b: clock.now(()) })
`)
	if len(diagnostics) != 0 {
		t.Fatalf("compatible duplicate labels: %v", diagnostics)
	}
}

func TestGatherIncompatibleSharedCapabilityFails(t *testing.T) {
	_, diagnostics := checkSource(t, `
import foreign js global {
  effect left : unit -> Effect<{ shared: unit -> int }, never, int> as "left",
  effect right : unit -> Effect<{ shared: unit -> string }, never, string> as "right"
}
gathered = Gather.gather({ a: left(()), b: right(()) })
`)
	if !diagnosticContains(diagnostics, "unit -> int and unit -> string do not unify") {
		t.Fatalf("want payload conflict, got %v", diagnostics)
	}
	for _, diagnostic := range diagnostics {
		if diagnostic.Span.Start.Line == 0 && diagnostic.Span.Start.Column == 0 {
			t.Fatalf("zero-span diagnostic: %v", diagnostic)
		}
	}
}

func TestGatherEmptyAndDeferredLocal(t *testing.T) {
	program, diagnostics := checkSource(t, `
empty = Gather.gather({})
local = effects -> Gather.gather(effects)
`)
	if len(diagnostics) != 0 {
		t.Fatalf("diagnostics: %v", diagnostics)
	}
	for _, binding := range program.Bindings {
		if binding.Name == "local" {
			if len(binding.Dictionaries) != 1 || binding.Dictionaries[0].Protocol != "Gather" {
				t.Fatalf("local constraints = %#v", binding.Dictionaries)
			}
			return
		}
	}
	t.Fatal("local binding missing Gather constraint")
}

// A failed reduction leaves every variable it read as it found it, whichever
// step fails. Here the int field fails the field check after field a was read.
func TestGatherFailureLeavesUnresolvedFieldUnbound(t *testing.T) {
	c := newChecker("gather.quill")
	field := c.freshType()
	row := types.Member("a", field, types.Member("b", types.Int, types.RowEmpty{}))
	_, failed, fault := c.reduceGather(types.Predicate{Args: []types.Type{types.Record(row), c.freshType()}})
	if failed == nil || fault != "Gather field b must be an Effect" {
		t.Fatalf("failed = %v, fault = %q", failed, fault)
	}
	assertUnresolved(t, c, "field a", field)
}

// composeRows merges the requirement rows before it finds the clashing Boom
// error types. The requirement tails are already bound by then, and the failed
// reduction must take them back.
func TestGatherComposeRowsFailureLeavesRowsUnbound(t *testing.T) {
	c := newChecker("gather.quill")
	r, s, e1, e2 := c.freshRow(), c.freshRow(), c.freshRow(), c.freshRow()
	a := types.EffectOf(types.Record(r), types.Case("Boom", types.Int, e1), types.Unit)
	b := types.EffectOf(types.Record(s), types.Case("Boom", types.String, e2), types.Unit)
	input := types.Record(types.Member("a", a, types.Member("b", b, types.RowEmpty{})))
	_, failed, fault := c.reduceGather(types.Predicate{Args: []types.Type{input, c.freshType()}})
	if failed == nil || fault == "" {
		t.Fatalf("failed = %v, fault = %q, want a fault", failed, fault)
	}
	for name, v := range map[string]types.RowVar{"r": r, "s": s, "e1": e1, "e2": e2} {
		assertUnresolved(t, c, name, v)
	}
}

func assertUnresolved(t *testing.T, c *Checker, name string, v types.Type) {
	t.Helper()
	// A variable bound to another variable still resolves to a variable, so
	// compare the printed name: unbound resolves to itself.
	if got := types.Print(c.u.Resolve(v)); got != types.Print(v) {
		t.Errorf("%s = %s resolved to %s after a failed reduction, want unresolved", name, types.Print(v), got)
	}
}

func diagnosticContains(diagnostics []Diagnostic, fragment string) bool {
	for _, diagnostic := range diagnostics {
		if strings.Contains(diagnostic.Message, fragment) {
			return true
		}
	}
	return false
}

func TestImportedAllOkOnlyMain(t *testing.T) {
	stdlib, err := filepath.Abs("../../stdlib/concurrency.quill")
	if err != nil {
		t.Fatal(err)
	}
	entry := filepath.Join(t.TempDir(), "probe.quill")
	source := `
import ` + strconv.Quote(stdlib) + ` { all, Unbounded }
main = all({ a: ok(1) }, { concurrency: Unbounded })
`
	if err := os.WriteFile(entry, []byte(source), 0o644); err != nil {
		t.Fatal(err)
	}
	files, err := modulepath.Load(entry)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	programs, diagnostics := CheckAll(files)
	if len(diagnostics) != 0 {
		t.Fatalf("diagnostics: %v", diagnostics)
	}
	program := programs[entry]
	if program == nil || program.Main == nil {
		t.Fatal("missing main")
	}
	if got := types.Print(program.Main.Type); got != "Effect<{}, never, { a: int }>" {
		t.Fatalf("main type = %s", got)
	}
}

// A Gather over fields whose error rows are one open and one closed reduces once.
// Reducing it again built a new row tail each pass, and the fixpoint test on
// printed constraints read that renaming as a change without end.
func TestGatherOpenAndClosedErrorRowsTerminates(t *testing.T) {
	done := make(chan []Diagnostic, 1)
	go func() {
		_, diagnostics := checkSource(t, `
error Boom { why: string }
both : Effect<{}, (Boom), string> -> Effect<{}, (Boom), { count: int, sample: string }>
both = p -> Gather.gather({ count: ok(1), sample: p })
`)
		done <- diagnostics
	}()
	select {
	case diagnostics := <-done:
		if len(diagnostics) != 0 {
			t.Fatalf("diagnostics: %v", diagnostics)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("checker did not finish: Gather reduction never reaches a fixed point")
	}
}
