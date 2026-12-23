package syntax_test

import (
	"fmt"
	"strings"
	"testing"

	"quill/internal/testutil"
)

func TestMutantsAreWellFormed(t *testing.T) {
	doc := loadGrammar(t)
	hosts := hostContexts(doc)
	mutants := buildMutants(doc, hosts)
	if len(mutants) < 100 {
		t.Fatalf("only %d mutants", len(mutants))
	}
	names := map[string]bool{}
	for _, m := range mutants {
		if names[m.name] {
			t.Errorf("two mutants share the name %q", m.name)
		}
		names[m.name] = true
		if m.rationale == "" {
			t.Errorf("%s has no rationale", m.name)
		}
	}
	t.Logf("%d mutants over %d productions with a host context", len(mutants), len(hosts))
}

func TestHostContextsCompleteAFragment(t *testing.T) {
	doc := loadGrammar(t)
	short := newShortestTable(doc)
	for name, list := range hostContexts(doc) {
		for _, host := range list {
			tokens := append(append(append([]string(nil), host.prefix...), short.tokens(doc.rules[name], 0)...), host.suffix...)
			if !doc.derives(tokens) {
				t.Errorf("the shortest %s in a host context is not a File: %v", name, tokens)
			}
		}
	}
}

// knownAcceptInvalid holds the inputs the parser accepts and the grammar does not
// derive, keyed by the mutant that produced them, each with the hand derivation
// that shows the original grammar rejects it. A flag with no entry here fails the
// run. An entry is a defect report, not a pardon: fixing the parser removes the
// flag and the entry goes with it.
var knownAcceptInvalid = map[string]string{}

// TestAcceptInvalidAgainstMutants is the verification. Every mutant is run against
// the parser as shipped. scripts/nightly runs it; a change's gate skips it
// (testutil.RequireSweep).
func TestAcceptInvalidAgainstMutants(t *testing.T) {
	testutil.RequireSweep(t)
	doc := loadGrammar(t)
	hosts := hostContexts(doc)
	mutants := buildMutants(doc, hosts)

	// Each mutant runs as a parallel subtest and writes only its own slot; the
	// group returns when all have finished, and the tally below reads the slots
	// in mutant order.
	reports := make([]mutantReport, len(mutants))
	t.Run("mutants", func(t *testing.T) {
		for i, m := range mutants {
			t.Run(m.name, func(t *testing.T) {
				t.Parallel()
				reports[i] = runMutant(doc, hosts, m, parserAccepts)
			})
		}
	})

	inputs, cut, truncated, equivalent, rejectedAll, flagged, unreached := 0, 0, 0, 0, 0, 0, 0
	var survivors []string
	for i, m := range mutants {
		r := reports[i]
		inputs += r.candidates
		if r.reached < maxFragmentTokens {
			cut++
		}
		if r.truncated {
			truncated++
		}
		for _, source := range r.crashed {
			t.Errorf("%s: the parser panicked on %q", m.name, source)
		}
		switch {
		case r.generated == 0:
			// Not evidence of anything: the mutant's new material derives no string
			// the generator reached. Reported so it is not read as a pass.
			unreached++
			survivors = append(survivors, fmt.Sprintf("NOTHING GENERATED within %d tokens: %s", r.reached, m.name))
		case r.candidates == 0:
			// Every string the mutant derives through its new material, in every
			// host tried, the original derives too: the mutant is equivalent here.
			equivalent++
			survivors = append(survivors, fmt.Sprintf("EQUIVALENT %s (%d fragments, all derivable by the original)", m.name, r.generated))
		case len(r.flagged) == 0:
			rejectedAll++
		default:
			flagged++
			derivation, known := knownAcceptInvalid[m.name]
			if !known {
				t.Errorf("ACCEPT-INVALID %s\n  parser accepts %q (%d inputs accepted of %d)\n  the original grammar does not derive it", m.name, r.flagged[0], len(r.flagged), r.candidates)
			} else {
				t.Logf("known accept-invalid %s: %q: %s", m.name, r.flagged[0], derivation)
			}
		}
	}
	for _, s := range survivors {
		t.Log(s)
	}
	t.Logf("mutants=%d; inputs run=%d; parser rejected every input=%d; equivalent to the original in every host=%d; flagged=%d; "+
		"nothing generated=%d; enumeration shorter than %d tokens (budget)=%d; cut at %d inputs per host=%d",
		len(mutants), inputs, rejectedAll, equivalent, flagged, unreached, maxFragmentTokens, cut, maxCandidates, truncated)
}

// ---- the negative control --------------------------------------------------
//
// A harness that reports nothing proves nothing until it is shown to report
// something. Two halves, on two mutants:
//
//   - the planted half: a parser with a known over-permissiveness must be flagged
//     on a mutant that exposes it;
//   - the benign half: a mutant that adds nothing the original does not already
//     derive must flag nothing, even against a parser that accepts everything.

func mutantNamed(t *testing.T, mutants []mutant, fragment string) mutant {
	t.Helper()
	for _, m := range mutants {
		if strings.Contains(m.name, fragment) {
			return m
		}
	}
	t.Fatalf("no mutant named like %q", fragment)
	return mutant{}
}

func TestControlPlantedLeniencyIsFlagged(t *testing.T) {
	doc := loadGrammar(t)
	hosts := hostContexts(doc)
	m := mutantNamed(t, buildMutants(doc, hosts), `gains alternative "pub" "main"`)

	// The honest parser rejects `pub main`: it says main cannot be marked pub.
	honest := runMutant(doc, hosts, m, parserAccepts)
	if honest.candidates == 0 || len(honest.flagged) != 0 {
		t.Fatalf("the honest parser: %d inputs, %d flagged; want inputs and no flag", honest.candidates, len(honest.flagged))
	}

	// A parser that drops a `pub` before `main` has a planted over-permissiveness
	// of exactly the kind the mutant is.
	lenient := func(source string) bool {
		return parserAccepts(source) || parserAccepts(strings.Replace(source, "pub main", "main", 1))
	}
	planted := runMutant(doc, hosts, m, lenient)
	if len(planted.flagged) == 0 {
		t.Fatal("the harness did not flag a parser that accepts `pub main`")
	}
	for _, source := range planted.flagged {
		if !strings.Contains(source, "pub main") {
			t.Errorf("flagged %q, which is not the planted leniency", source)
		}
	}
	if len(planted.flagged) != planted.candidates {
		t.Errorf("the planted parser accepts every input of this mutant, and %d of %d were flagged", len(planted.flagged), planted.candidates)
	}
}

func TestControlBenignMutantFlagsNothing(t *testing.T) {
	doc := loadGrammar(t)
	hosts := hostContexts(doc)
	// Atom already has UnitLit. Adding it again changes the grammar's text and not
	// its language.
	benign := mutant{
		name: "P44 Atom: gains UnitLit again", production: "Atom", rationale: "control",
		body: &ebnf{kind: ebnfAlt, items: []*ebnf{doc.rules["Atom"], {kind: ebnfRef, text: "UnitLit", novel: true}}},
	}
	acceptEverything := func(string) bool { return true }
	for name, accepts := range map[string]acceptor{"parser": parserAccepts, "accept-everything": acceptEverything} {
		r := runMutant(doc, hosts, benign, accepts)
		if r.generated == 0 {
			t.Fatalf("%s: the benign mutant generated nothing, so nothing was tested", name)
		}
		if r.candidates != 0 || len(r.flagged) != 0 {
			t.Errorf("%s: the benign mutant produced %d inputs and %d flags, want none", name, r.candidates, len(r.flagged))
		}
	}
}
