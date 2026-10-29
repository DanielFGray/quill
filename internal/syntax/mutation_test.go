package syntax_test

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"quill/internal/syntax"
)

// TestProductionMutations exposes the current seam in this corpus: the grammar
// document is checked for production IDs, but Parse does not read that document.
// Replacing a rule in an in-memory copy therefore cannot change any parser case.
// The unchanged cases are reported as vacuous rather than presented as a
// successful grammar mutation test. A grammar interpreter would be needed to
// claim that a source no longer derives from the mutated rule; the task excludes
// building that reference parser.
func TestProductionMutations(t *testing.T) {
	document, err := os.ReadFile("../../doc/grammar.md")
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(string(document), "\n")
	definitions := make(map[string]int)
	var order []string
	for i, line := range lines {
		id, ok := productionID(line)
		if !ok {
			continue
		}
		definitions[id] = i
		order = append(order, id)
	}

	cases := make(map[string]productionCase, len(productionCases))
	for _, c := range productionCases {
		cases[c.production] = c
	}
	for _, id := range order {
		c, covered := cases[id]
		if !covered {
			t.Logf("UNCased %s: add a source whose derivation requires this production", id)
			continue
		}
		index := definitions[id]
		lhs, _, ok := strings.Cut(lines[index], "::=")
		if !ok {
			t.Fatalf("%s definition has no ::= marker", id)
		}
		end := index + 1
		for end < len(lines) && strings.TrimSpace(lines[end]) != "" && strings.HasPrefix(lines[end], " ") {
			if _, nextProduction := productionID(lines[end]); nextProduction {
				break
			}
			end++
		}
		mutated := make([]string, 0, len(lines)-(end-index)+1)
		mutated = append(mutated, lines[:index]...)
		mutated = append(mutated, lhs+"::= \"__impossible_mutation_terminal__\"")
		mutated = append(mutated, lines[end:]...)
		if strings.Join(mutated, "\n") == string(document) {
			t.Fatalf("%s mutation did not change the in-memory grammar", id)
		}

		file, diagnostics := syntax.Parse("snippet.quill", c.source)
		if len(diagnostics) != 0 || describeFile(file) != c.want {
			t.Fatalf("baseline %s case no longer passes: diagnostics=%v AST=%s", id, diagnostics, describeFile(file))
		}
		// Parse receives source only, so it cannot observe `mutated`. This
		// unchanged result is evidence of a corpus limitation, not a caught
		// production mutation.
		t.Logf("VACUOUS %s: case %q still has its baseline AST after in-memory rule replacement", id, c.source)
	}
}

type mutationSource struct {
	name   string
	source string
}

type stringMutant struct {
	name       string
	source     string
	derivation string
}

func TestDeterministicStringMutations(t *testing.T) {
	sources := make([]mutationSource, 0, len(productionCases)+11)
	for _, c := range productionCases {
		sources = append(sources, mutationSource{name: c.production, source: c.source})
	}
	paths, err := filepath.Glob("../../testdata/*.quill")
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range paths {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		sources = append(sources, mutationSource{name: filepath.Base(path), source: string(data)})
	}

	generated, rejected, parsed := 0, 0, 0
	for _, original := range sources {
		mutants, err := mutateSource(original.source)
		if err != nil {
			t.Fatalf("%s: %v", original.name, err)
		}
		for _, mutant := range mutants {
			generated++
			_, diagnostics := syntax.Parse(original.name, mutant.source)
			derivation := mutant.derivation
			if len(diagnostics) != 0 {
				rejected++
				if derivation != "" {
					t.Errorf("%s/%s: expected the documented valid mutation to parse, got %v", original.name, mutant.name, diagnostics)
				}
				continue
			}
			parsed++
			if derivation == "" {
				t.Errorf("%s/%s parsed unexpectedly: %q", original.name, mutant.name, mutant.source)
				continue
			}
			t.Logf("PARSED %s/%s (legitimate): %s", original.name, mutant.name, derivation)
		}
	}
	t.Logf("string mutants: generated=%d rejected=%d parsed=%d", generated, rejected, parsed)
}

func mutateSource(source string) ([]stringMutant, error) {
	tokens, diagnostics := syntax.Lex("mutation.quill", source)
	if len(diagnostics) != 0 {
		return nil, fmt.Errorf("source is not lexically valid: %v", diagnostics)
	}
	var first *syntax.Token
	for i := range tokens {
		if tokens[i].Kind != syntax.EOF {
			first = &tokens[i]
			break
		}
	}
	if first == nil {
		return nil, fmt.Errorf("source has no token to mutate")
	}
	start, end := first.Span.Start.Offset, first.Span.End.Offset
	if start < 0 || end > len(source) || start >= end {
		return nil, fmt.Errorf("invalid first-token span [%d,%d) for %d bytes", start, end, len(source))
	}
	lineEnd := strings.IndexByte(source, '\n')
	if lineEnd < 0 {
		lineEnd = len(source)
	}
	firstLine := source[:lineEnd]
	duplicateLine := firstLine + "\n" + source
	duplicateDerivation := "the repeated complete top-level declaration is another P11 File member"
	if strings.HasPrefix(strings.TrimSpace(firstLine), "--") {
		duplicateDerivation = "the repeated line is P1 Comment trivia; the original source keeps its P11 File derivation"
	} else if first.Kind == syntax.LowerName && len(tokens) > 1 && tokens[1].Kind == syntax.Colon {
		// The parser rejects a second annotation for the same binding name.
		duplicateDerivation = ""
	} else if assumedSignature(tokens) {
		// `assume name : T` repeated is a second annotation for the same binding name.
		duplicateDerivation = ""
	}
	insertDerivation := ""
	if first.Kind == syntax.LowerName && len(tokens) > 1 && tokens[1].Kind == syntax.Colon {
		constrained := false
		for _, token := range tokens[2:] {
			if token.Kind == syntax.FatArrow {
				constrained = true
				break
			}
		}
		if !constrained {
			insertDerivation = "the inserted service plus the existing name and annotation form P13 ServiceDecl"
		}
	}
	deleteDerivation := ""
	deleteSource := source[:start] + source[end:]
	if first.Kind == syntax.Pub {
		deleteDerivation = "removing optional pub leaves the same declaration production"
	} else if assumedSignature(tokens) {
		deleteDerivation = "removing the assume word leaves P17a TypeSig"
	} else if first.Kind == syntax.Service && len(tokens) > 2 && tokens[1].Kind == syntax.LowerName && tokens[2].Kind == syntax.Colon {
		deleteDerivation = "removing the service keyword and optional supply clause leaves P17a TypeSig"
		for i, token := range tokens {
			if i <= 2 || token.Kind != syntax.Default {
				continue
			}
			clauseEnd := tokens[i+1].Span.End.Offset
			deleteSource = source[:start] + source[end:token.Span.Start.Offset] + source[clauseEnd:]
			break
		}
	}
	return []stringMutant{
		{name: "insert-reserved", source: source[:start] + "service " + source[start:], derivation: insertDerivation},
		{name: "delete-token", source: deleteSource, derivation: deleteDerivation},
		{name: "duplicate-first-line", source: duplicateLine, derivation: duplicateDerivation},
		{name: "truncate-mid-token", source: source[:start+1]},
	}, nil
}

// assumedSignature reports whether the tokens begin `assume name :` (P17h).
func assumedSignature(tokens []syntax.Token) bool {
	return len(tokens) > 2 && tokens[0].Kind == syntax.LowerName && tokens[0].Text == "assume" && tokens[1].Kind == syntax.LowerName && tokens[2].Kind == syntax.Colon
}
