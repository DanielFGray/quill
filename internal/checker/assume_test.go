package checker

import (
	"slices"
	"strings"
	"testing"

	"quill/internal/syntax"
)

// assumeLayer is a layer whose body proves none of the three result facts its type states.
const assumeLayer = `
type Privacy = Public | Private
type Pst = MkPst { owner: int, privacy: Privacy }
type Og = MkOg { id: int }
fact canSee(who, post) = post.privacy == Public or post.owner == who
fact canEdit(who, post) = post.owner == who
fact isOwnerOf(who, org)

assume stores : Effect<never, never, { postStore: { select: (who: int) -> Array<Pst where p -> canSee(who, p)>, insert: (who: int) -> Pst where p -> canEdit(who, p) }, orgStore: { isOwner: (who: int, org: Og) -> bool where b -> b => isOwnerOf(who, org) } }>
stores = ok({
  postStore: {
    select: who -> [MkPst { owner: 0, privacy: Private }],
    insert: who -> MkPst { owner: who, privacy: Public }
  },
  orgStore: { isOwner: (who, org) -> true }
})
`

func checkAssumed(t *testing.T, name, source string, imports ...*syntax.File) (*Program, []Diagnostic) {
	t.Helper()
	files := append(imports, parseModule(t, name, source))
	programs, diagnostics := CheckAll(files)
	return programs[name], diagnostics
}

func TestAssumedLayerListsOneObligationPerStatedMember(t *testing.T) {
	program, diagnostics := checkAssumed(t, "schema.quill", assumeLayer)
	if len(diagnostics) != 0 {
		t.Fatal(diagnostics)
	}
	var listed []string
	for _, o := range program.Obligations {
		listed = append(listed, o.Member+" "+o.Fact)
	}
	want := []string{"postStore.select(result) canSee(who, p)", "orgStore.isOwner(result) isOwnerOf(who, org)"}
	if !slices.Equal(listed, want) {
		t.Fatalf("obligations = %q, want %q", listed, want)
	}
	if line := program.Obligations[0].Span.Start.Line; line != 12 {
		t.Fatalf("select obligation at line %d, want the member's line 12", line)
	}
}

// A layer member whose body proves the fact its declared type states is not listed: the record
// literal passes each field the member type it is checked against.
func TestLayerMemberProvesItsOwnFact(t *testing.T) {
	program, diagnostics := checkAssumed(t, "schema.quill", assumeLayer)
	if len(diagnostics) != 0 {
		t.Fatal(diagnostics)
	}
	for _, o := range program.Obligations {
		if o.Member == "postStore.insert(result)" {
			t.Fatalf("insert proves canEdit(who, p) and must not be listed: %+v", o)
		}
	}
}

func TestLayerWithoutAssumeIsStillRefused(t *testing.T) {
	_, diagnostics := checkAssumed(t, "schema.quill", strings.Replace(assumeLayer, "assume stores", "stores", 1))
	if len(diagnostics) == 0 {
		t.Fatal("a layer that states a fact it does not prove needs assume")
	}
}

func TestAssumeOfUnprovedResultInsideACallStillNeedsProof(t *testing.T) {
	source := `
fact owns(who)
need : (n: int) -> int requires n > 0
need = n -> n
assume f : (who: int) -> int where r -> owns(who)
f = who -> need(0 - 1)
`
	_, diagnostics := checkAssumed(t, "a.quill", source)
	if !hasMessage(diagnostics, "need") {
		t.Fatalf("a refinement the body demands of a call is not stated by assume: %v", diagnostics)
	}
}

func TestAssumeOfAnotherModulesFactIsRefused(t *testing.T) {
	lib := parseModule(t, "lib.quill", "pub fact owns(who, org)\n")
	source := `
import "lib.quill" { owns }
assume f : (who: int, org: int) -> int where r -> owns(who, org)
f = (who, org) -> 0
g = (who, org) -> assume(who, owns(who, org))
`
	_, diagnostics := checkAssumed(t, "app.quill", source, lib)
	count := 0
	for _, d := range diagnostics {
		if strings.Contains(d.Message, "assume of owns is legal only in the module that owns it. lib declares it.") {
			count++
		}
	}
	if count != 2 {
		t.Fatalf("want the declaration and the expression refused, got %d: %v", count, diagnostics)
	}
}

func TestUnneededAssumeIsReported(t *testing.T) {
	_, diagnostics := checkAssumed(t, "a.quill", "assume f : (n: int) -> int\nf = n -> n\n")
	if !hasMessage(diagnostics, "assume f is unnecessary") {
		t.Fatalf("diagnostics = %v", diagnostics)
	}
}

func TestAssumedForeignMemberListsItsResult(t *testing.T) {
	source := `
fact owns(who)
import foreign js global {
  assume isOwner : (who: int) -> bool where b -> b => owns(who),
  assume port : (name: string) -> int where p -> p >= 0
}
`
	program, diagnostics := checkAssumed(t, "a.quill", source)
	if len(diagnostics) != 0 {
		t.Fatal(diagnostics)
	}
	if len(program.Obligations) != 2 || program.Obligations[0].Binding != "isOwner" || program.Obligations[1].Binding != "port" {
		t.Fatalf("obligations = %+v", program.Obligations)
	}
}

func TestForeignAssumeStatesNoCheckAtom(t *testing.T) {
	source := `
service policy : { isPublic: (path: string) -> bool }
alias mayRead(path) = policy.isPublic(path)
import foreign js global {
  assume canRead : (path: string) -> bool where b -> b => mayRead(path)
}
`
	_, diagnostics := checkAssumed(t, "a.quill", source)
	if !hasMessage(diagnostics, "assume of mayRead is legal only in the module that owns it.") {
		t.Fatalf("diagnostics = %v", diagnostics)
	}
}

func hasMessage(diagnostics []Diagnostic, part string) bool {
	return slices.ContainsFunc(diagnostics, func(d Diagnostic) bool { return strings.Contains(d.Message, part) })
}

func TestAssumedFieldListsTheFieldNotTheBody(t *testing.T) {
	source := `
fact canEdit(who, post) = post == who
assume f : { a: int, b: { v: int where p -> canEdit(1, p) } }
f = {
  a: 0,
  b: { v: 9 }
}
`
	program, diagnostics := checkAssumed(t, "a.quill", source)
	if len(diagnostics) != 0 {
		t.Fatal(diagnostics)
	}
	if len(program.Obligations) != 1 {
		t.Fatalf("obligations = %+v", program.Obligations)
	}
	if o := program.Obligations[0]; o.Member != "b.v" || o.Span.Start.Line != 6 {
		t.Fatalf("obligation = %+v, want b.v at line 6", o)
	}
}

func TestAssumeTakesNoRefinementDemandedOfACallArgument(t *testing.T) {
	source := `
fact canEdit(who, post) = post == who
keep : (r: { v: int where p -> canEdit(1, p) }) -> { v: int where p -> canEdit(1, p) }
keep = r -> r
assume f : { a: int, b: { v: int where p -> canEdit(1, p) } }
f = { a: 0, b: keep({ v: 9 }) }
`
	_, diagnostics := checkAssumed(t, "a.quill", source)
	if !hasMessage(diagnostics, "keep expects") {
		t.Fatalf("a callee's demand is not stated by assume: %v", diagnostics)
	}
}

func TestAssumedForeignMemberListsEveryStatedFact(t *testing.T) {
	source := `
fact owns(who)
fact sees(who)
import foreign js global {
  assume pair : (who: int) -> { a: int where n -> owns(who), b: int where n -> sees(who) }
}
`
	program, diagnostics := checkAssumed(t, "a.quill", source)
	if len(diagnostics) != 0 {
		t.Fatal(diagnostics)
	}
	var facts []string
	for _, o := range program.Obligations {
		facts = append(facts, o.Fact)
	}
	if !slices.Equal(facts, []string{"owns(who)", "sees(who)"}) {
		t.Fatalf("obligations = %q", facts)
	}
}

func TestForeignAssumeRefusesACheckAtomBesideAFact(t *testing.T) {
	source := `
service policy : { isPublic: (path: string) -> bool }
fact owns(who)
alias mayRead(path) = policy.isPublic(path)
import foreign js global {
  assume canRead : (path: string, who: int) -> bool where b -> b => owns(who) and mayRead(path)
}
`
	_, diagnostics := checkAssumed(t, "a.quill", source)
	if !hasMessage(diagnostics, "assume of mayRead is legal only in the module that owns it.") {
		t.Fatalf("diagnostics = %v", diagnostics)
	}
}

func TestAssumeUnnecessaryIsNotReportedBesideABodyError(t *testing.T) {
	source := `
fact owns(who)
assume f : (who: int) -> int where r -> owns(who)
f = who -> missing
`
	_, diagnostics := checkAssumed(t, "a.quill", source)
	if len(diagnostics) == 0 {
		t.Fatal("the unbound name must be reported")
	}
	for _, d := range diagnostics {
		if strings.Contains(d.Message, "is unnecessary") {
			t.Fatalf("a body that failed its check is not proved to need no assume: %s", d.Message)
		}
	}
}

// A declaration counts once however many result facts it states, and an expression counts once.
func TestAssumptionsCountDeclarationsAndExpressions(t *testing.T) {
	program, diagnostics := checkAssumed(t, "schema.quill", assumeLayer)
	if len(diagnostics) != 0 {
		t.Fatal(diagnostics)
	}
	if len(program.Obligations) < 2 {
		t.Fatalf("want a declaration with several obligations, got %d", len(program.Obligations))
	}
	if got := program.Assumptions(); got != 1 {
		t.Fatalf("Assumptions = %d, want 1 for one declaration of %d obligations", got, len(program.Obligations))
	}
	const expression = `fact positive(n) = n > 0
pub f : (n: int) -> int
f = n -> assume(n, positive(n))
pub g : (n: int) -> int
g = n -> assume(n, positive(n))
`
	program, diagnostics = checkSource(t, expression)
	if len(diagnostics) != 0 {
		t.Fatal(diagnostics)
	}
	if got := program.Assumptions(); got != 2 {
		t.Fatalf("Assumptions = %d, want 2 for two assume expressions", got)
	}
}

// An array element is a returned value at its array's member, so a declared refinement
// it does not carry is listed as an obligation, and one it proves is not
// (design.md#assume, design.md#refined-types-are-nominal).
func TestAssumedArrayElementListsOnlyWhatItDoesNotProve(t *testing.T) {
	unprovable := assumeLayer
	provable := strings.Replace(assumeLayer, "select: who -> [MkPst { owner: 0, privacy: Private }]", "select: who -> [MkPst { owner: who, privacy: Public }]", 1)
	if provable == unprovable {
		t.Fatal("the fixture no longer holds the select line this test replaces")
	}
	for _, c := range []struct {
		name, source string
		want         []string
	}{
		{"unprovable", unprovable, []string{"postStore.select(result) canSee(who, p)", "orgStore.isOwner(result) isOwnerOf(who, org)"}},
		{"provable", provable, []string{"orgStore.isOwner(result) isOwnerOf(who, org)"}},
	} {
		program, diagnostics := checkAssumed(t, "schema.quill", c.source)
		if len(diagnostics) != 0 {
			t.Fatalf("%s: %v", c.name, diagnostics)
		}
		var listed []string
		for _, o := range program.Obligations {
			listed = append(listed, o.Member+" "+o.Fact)
		}
		if !slices.Equal(listed, c.want) {
			t.Fatalf("%s: obligations = %q, want %q", c.name, listed, c.want)
		}
	}
}
