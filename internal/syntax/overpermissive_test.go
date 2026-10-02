package syntax_test

import (
	"fmt"

	"quill/internal/syntax"
)

// Accept-invalid verification, after Bendrissou, Cadar and Donaldson, "Grammar
// Mutation for Testing Input Parsers" (ACM TOSEM 34(4), 2025).
//
// Generating from the grammar finds no accept-invalid input, because it emits
// only what the grammar already derives. So a mutant grammar is made that is
// over-permissive in a way a person could have written, strings are generated
// from the mutant, and the parser under test is asked about each one. A string
// the parser accepts and the ORIGINAL grammar does not derive is a place where
// the parser is more permissive than its specification.
//
// The check is one-directional on purpose. It cannot find a grammar that is too
// narrow: a form the grammar cannot derive is never generated.
//
// The mutant's strings are fragments of one production, embedded in the shortest
// context the original grammar gives that production (hostContexts), because a
// whole File of any size is out of reach for exhaustive enumeration. A fragment
// is therefore tested in one surrounding, not in every one.

const (
	// maxFragmentTokens is the longest fragment enumerated. A mutant whose
	// enumeration would exceed generatorBudget stops at the longest length that
	// fit, and the report says which.
	maxFragmentTokens = 7
	// longFragmentTokens is the bound for a mutant that derives nothing new within
	// maxFragmentTokens.
	longFragmentTokens = 11
	generatorBudget    = 600000
	// maxCandidates caps the inputs run per mutant and host, shortest first.
	maxCandidates = 1500
)

type mutant struct {
	name       string // production ID, nonterminal and the edit
	production string // the nonterminal whose rule is replaced
	rationale  string // why a person could have written it
	body       *ebnf
}

type mutantReport struct {
	name       string
	reached    int // longest fragment length fully enumerated
	generated  int // fragments the mutant derives through its new material
	candidates int // inputs run: generated fragments in a host that the original grammar rejects
	truncated  bool
	flagged    []string // accepted by the parser, not derived by the original grammar
	crashed    []string
}

type acceptor func(source string) bool

func parserAccepts(source string) bool {
	_, diagnostics := syntax.Parse("generated.quill", source)
	return len(diagnostics) == 0
}

// runMutant generates from the mutant and asks the parser about each input.
func runMutant(doc *grammarDoc, hosts map[string][]hostContext, m mutant, accepts acceptor) mutantReport {
	rules := cloneRules(doc)
	rules[m.production] = m.body
	g := newGenerator(rules, generatorBudget)
	fragments, reached := g.upTo(m.production, maxFragmentTokens)
	if len(fragments) == 0 {
		// The new material needs more tokens than the usual bound, as a second
		// list element does. Look further, under the same budget.
		g = newGenerator(rules, generatorBudget)
		fragments, reached = g.upTo(m.production, longFragmentTokens)
	}
	orderFragments(fragments)

	report := mutantReport{name: m.name, reached: reached, generated: len(fragments)}
	for _, host := range hosts[m.production] {
		run := 0
		for _, fragment := range fragments {
			tokens := append(append(append([]string(nil), host.prefix...), tokensOf(fragment)...), host.suffix...)
			if doc.derives(tokens) {
				continue // not new: the original grammar derives it by another route
			}
			if run == maxCandidates {
				report.truncated = true
				break
			}
			run++
			report.candidates++
			source := render(tokens)
			accepted, crashed := tryAccept(accepts, source)
			switch {
			case crashed:
				report.crashed = append(report.crashed, source)
			case accepted:
				report.flagged = append(report.flagged, source)
			}
		}
	}
	return report
}

func tryAccept(accepts acceptor, source string) (accepted, crashed bool) {
	defer func() {
		if recover() != nil {
			crashed = true
		}
	}()
	return accepts(source), false
}

// ---- the mutants ----------------------------------------------------------

type site struct {
	parent *ebnf
	index  int
}

type operator struct {
	name     string
	variants int
	// apply edits the child at the site and describes the edit. It reports false
	// when the operator does not apply there.
	apply func(s site, variant int) (string, bool)
	why   string
}

var operators = []operator{
	{
		name: "optional symbol", variants: 1,
		why: "a required token or operand written as optional: the author forgot it must be there",
		apply: func(s site, _ int) (string, bool) {
			child := s.parent.items[s.index]
			if s.parent.kind != ebnfSeq || len(s.parent.items) < 2 || (child.kind != ebnfLit && child.kind != ebnfRef) {
				return "", false
			}
			s.parent.items[s.index] = &ebnf{kind: ebnfOpt, skipNovel: true, items: []*ebnf{child}}
			return fmt.Sprintf("%s becomes optional", child), true
		},
	},
	{
		name: "optional run", variants: 2,
		why: "a required group of two or three symbols written as optional, as `[ \"{\" ... \"}\" ]` would be",
		apply: func(s site, variant int) (string, bool) {
			width := variant + 2
			if s.parent.kind != ebnfSeq || s.index+width > len(s.parent.items) || width >= len(s.parent.items) {
				return "", false
			}
			run := append([]*ebnf(nil), s.parent.items[s.index:s.index+width]...)
			wrapped := &ebnf{kind: ebnfOpt, skipNovel: true, items: []*ebnf{{kind: ebnfSeq, items: run}}}
			rest := append([]*ebnf{wrapped}, s.parent.items[s.index+width:]...)
			s.parent.items = append(s.parent.items[:s.index], rest...)
			return fmt.Sprintf("%s becomes optional", wrapped.items[0]), true
		},
	},
	{
		name: "widen name", variants: 3,
		why: "the first-letter rule of section 1 forgotten, or a reserved word allowed as a name",
		apply: func(s site, variant int) (string, bool) {
			child := s.parent.items[s.index]
			if child.kind != ebnfRef || (child.text != "LowerName" && child.text != "UpperName") {
				return "", false
			}
			var extra *ebnf
			switch {
			case variant == 0 && child.text == "LowerName":
				extra = &ebnf{kind: ebnfRef, text: "UpperName", novel: true}
			case variant == 0:
				extra = &ebnf{kind: ebnfRef, text: "LowerName", novel: true}
			case variant == 1 && child.text == "LowerName":
				extra = &ebnf{kind: ebnfLit, text: "match", novel: true}
			case variant == 2 && child.text == "LowerName":
				extra = &ebnf{kind: ebnfLit, text: "main", novel: true}
			default:
				return "", false
			}
			s.parent.items[s.index] = &ebnf{kind: ebnfAlt, items: []*ebnf{child, extra}}
			return fmt.Sprintf("%s also accepts %s", child, extra), true
		},
	},
	{
		name: "optional repeats", variants: 1,
		why: "an optional separator written as a repetition, so `a,, b` and `a b` read as the same kind of list",
		apply: func(s site, _ int) (string, bool) {
			child := s.parent.items[s.index]
			if child.kind != ebnfOpt || child.items[0].kind != ebnfLit {
				return "", false
			}
			s.parent.items[s.index] = &ebnf{kind: ebnfRep, novel: true, items: child.items}
			return fmt.Sprintf("%s repeats", child), true
		},
	},
	{
		name: "swap neighbours", variants: 1,
		why: "two adjacent symbols written in the wrong order",
		apply: func(s site, _ int) (string, bool) {
			p := s.parent
			if p.kind != ebnfSeq || s.index+1 >= len(p.items) || p.items[s.index].String() == p.items[s.index+1].String() {
				return "", false
			}
			a, b := p.items[s.index], p.items[s.index+1]
			p.items[s.index], p.items[s.index+1] = b, a
			p.novel = true
			return fmt.Sprintf("%s and %s swap", a, b), true
		},
	},
}

// alternativeAdditions are mutants that give a production an alternative the
// document says it does not have. Each is a mistake section 5 or section 2 warns
// about by name, or a form a reader of the neighbouring productions would expect.
var alternativeAdditions = []struct {
	production string
	add        func() *ebnf
	why        string
}{
	{"Atom", func() *ebnf { return &ebnf{kind: ebnfRef, text: "Match", novel: true} }, "section 5: a suffix applies to a match only inside parentheses"},
	{"Atom", func() *ebnf { return &ebnf{kind: ebnfRef, text: "DoBlock", novel: true} }, "section 5: a suffix applies to a do block only inside parentheses"},
	{"Atom", func() *ebnf { return &ebnf{kind: ebnfRef, text: "Lambda", novel: true} }, "section 5: a lambda needs parentheses before a suffix"},
	{"SimpleType", func() *ebnf { return &ebnf{kind: ebnfRef, text: "ArrowType", novel: true} }, "section 2: an arrow in an arrow's domain needs parentheses"},
	{"SimpleType", func() *ebnf { return &ebnf{kind: ebnfRef, text: "LabelType", novel: true} }, "section 2: a labelled type is not a simple type"},
	{"PatternName", func() *ebnf { return &ebnf{kind: ebnfRef, text: "LowerName", novel: true} }, "section 7: there is no variable or wildcard pattern"},
	{"Pattern", func() *ebnf { return &ebnf{kind: ebnfRef, text: "Atom", novel: true} }, "section 7: a pattern is a constructor pattern and nothing else"},
	{"Step", func() *ebnf {
		return &ebnf{kind: ebnfSeq, novel: true, items: []*ebnf{{kind: ebnfRef, text: "Pattern"}, {kind: ebnfLit, text: "<-"}, {kind: ebnfRef, text: "Expr"}}}
	}, "section 6: a bind takes a name, not a pattern"},
	{"Decl", func() *ebnf { return &ebnf{kind: ebnfRef, text: "Expr", novel: true} }, "section 5: Expr has no declaration alternative, and a declaration has no expression one"},
	{"Expr", func() *ebnf { return &ebnf{kind: ebnfRef, text: "RecDecl", novel: true} }, "section 3: let rec cannot appear inside an expression"},
	{"MainDecl", func() *ebnf {
		return &ebnf{kind: ebnfSeq, novel: true, items: []*ebnf{{kind: ebnfLit, text: "pub"}, {kind: ebnfLit, text: "main"}, {kind: ebnfOpt, items: []*ebnf{{kind: ebnfSeq, items: []*ebnf{{kind: ebnfLit, text: ":"}, {kind: ebnfRef, text: "Type"}}}}}, {kind: ebnfLit, text: "="}, {kind: ebnfRef, text: "Expr"}}}
	}, "section 3: main is never pub, and every other declaration may be"},
}

// buildMutants enumerates every mutant the operators make of every production
// that has a host context.
func buildMutants(doc *grammarDoc, hosts map[string][]hostContext) []mutant {
	var out []mutant
	seen := map[string]bool{}
	named := map[string]int{}
	add := func(m mutant) {
		key := m.production + "\x00" + m.body.String()
		if seen[key] || m.body.String() == doc.rules[m.production].String() {
			return
		}
		seen[key] = true
		// The same edit made at two places in one production is two mutants.
		named[m.name]++
		if n := named[m.name]; n > 1 {
			m.name = fmt.Sprintf("%s (place %d)", m.name, n)
		}
		out = append(out, m)
	}
	for _, name := range doc.order {
		if _, reachable := hosts[name]; !reachable {
			continue
		}
		holder := &ebnf{kind: ebnfSeq, items: []*ebnf{doc.rules[name]}}
		var sites []site
		walkEBNF(holder, func(n *ebnf) {
			for i := range n.items {
				sites = append(sites, site{n, i})
			}
		})
		for _, s := range sites {
			for _, op := range operators {
				for variant := 0; variant < op.variants; variant++ {
					mapping := map[*ebnf]*ebnf{}
					clone := cloneEBNF(holder, mapping)
					desc, ok := op.apply(site{mapping[s.parent], s.index}, variant)
					if !ok {
						continue
					}
					add(mutant{
						name:       fmt.Sprintf("%s %s: %s", doc.ids[name], name, desc),
						production: name,
						rationale:  op.why,
						body:       clone.items[0],
					})
				}
			}
		}
	}
	for _, a := range alternativeAdditions {
		body := doc.rules[a.production]
		mapping := map[*ebnf]*ebnf{}
		base := cloneEBNF(body, mapping)
		var alt *ebnf
		if base.kind == ebnfAlt {
			alt = &ebnf{kind: ebnfAlt, items: append(append([]*ebnf(nil), base.items...), a.add())}
		} else {
			alt = &ebnf{kind: ebnfAlt, items: []*ebnf{base, a.add()}}
		}
		added := alt.items[len(alt.items)-1]
		add(mutant{
			name:       fmt.Sprintf("%s %s: gains alternative %s", doc.ids[a.production], a.production, added),
			production: a.production,
			rationale:  a.why,
			body:       alt,
		})
	}
	return out
}
