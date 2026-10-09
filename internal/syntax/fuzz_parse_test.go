package syntax_test

import (
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"quill/internal/syntax"
)

// This file fuzzes the parser the way layer 2 of the fuzzing epic asks for, in
// two parts.
//
// FuzzParse is a Go native fuzz target (testing.F) seeded with every valid
// corpus file and with short valid programs the grammar generator emits. Its
// invariants are the hard ones: the parser never panics, and every diagnostic's
// span is a valid half-open interval inside the input. Termination is bounded by
// the parser's own nesting limit (maxNesting in parse.go) plus a cap on the
// input size, so a single input cannot loop or recurse without bound.
//
// TestParserEditLocalization is the bounded seeded loop the normal test runs. It
// applies one-token edits (delete, insert, swap) to valid files and asserts the
// fourth invariant: the parse either stays valid (no diagnostics) or yields a
// diagnostic within two lines of the edit. A diagnostic farther away is a
// localization finding. Known findings are pinned in
// testdata/parse_fuzz_allow.txt; a finding not in that file fails the test.
//
// The loop uses a fixed seed, so one run reproduces. The set of edits it samples
// depends on the corpus, so the allowlist is a snapshot of the corpus at the
// time it was written (the same property as internal/checker's
// enumerate-allow.txt). An edit that stays valid is not a failure: the parser
// may accept a mutation because a single-token change legitimately rewrites one
// program into another.

const (
	// editCount is the number of sampled edits per run, well above the 200 the
	// brief asks for.
	editCount = 2000
	// parseTimeout bounds one Parse call so a hang is reported, not waited on.
	parseTimeout = 5 * time.Second
	// maxFuzzBytes caps a fuzz input so the fuzz target stays bounded.
	maxFuzzBytes = 1 << 18
	// allowPath lists the known localization findings, one key per line.
	allowPath = "testdata/parse_fuzz_allow.txt"
)

// insertables are the tokens the insert operation chooses from. They are the
// tokens whose insertion most often breaks a construct: delimiters, keywords,
// operators and a literal.
var insertables = []string{
	"(", ")", "{", "}", "[", "]",
	"if", "then", "else", "match", "do", "let", "service", "type", "import",
	"=", "->", "=>", ",", ":", ".", "|>", "..",
	"x", "Foo", "1", "\"s\"", "true",
}

type corpusFile struct {
	name   string
	source string
	tokens []syntax.Token
}

// loadCorpus walks the regress and program trees and keeps the files that parse
// cleanly today. Those are the valid programs a one-token edit starts from.
func loadCorpus(tb testing.TB) []corpusFile {
	var out []corpusFile
	walk := func(root string) {
		err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
			if err != nil || d.IsDir() || filepath.Ext(path) != ".quill" {
				return nil
			}
			data, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			source := string(data)
			if _, diags := syntax.Parse(path, source); len(diags) != 0 {
				return nil // a REJECTED-parse file is not a valid starting point
			}
			tokens, diags := syntax.Lex(path, source)
			if len(diags) != 0 {
				return nil
			}
			out = append(out, corpusFile{name: path, source: source, tokens: tokens})
			return nil
		})
		if err != nil {
			tb.Fatal(err)
		}
	}
	walk("../../regress")
	walk("../../program")
	if len(out) == 0 {
		tb.Fatal("corpus has no valid .quill file")
	}
	return out
}

// spanInside reports whether a diagnostic's token span is a valid half-open
// interval inside [0, len]. A span whose End precedes its Start fails, which is
// what the vacuity experiment below plants.
func spanInside(d syntax.Diagnostic, sourceLen int) bool {
	s := d.Token.Span
	return s.Start.Offset >= 0 && s.Start.Offset <= sourceLen &&
		s.End.Offset >= 0 && s.End.Offset <= sourceLen &&
		s.Start.Offset <= s.End.Offset
}

// parseGuarded runs Parse in a goroutine so a panic or a hang is caught rather
// than killing the test. A hung Parse leaks its goroutine, which is acceptable
// here: the test is about to fail and report the hang.
func parseGuarded(name, source string) (diags []syntax.Diagnostic, panicked, hung bool) {
	ch := make(chan parseOutcome, 1)
	go func() {
		out := parseOutcome{}
		defer func() {
			if r := recover(); r != nil {
				out.panicked = true
			}
			ch <- out
		}()
		_, out.diags = syntax.Parse(name, source)
	}()
	select {
	case out := <-ch:
		return out.diags, out.panicked, false
	case <-time.After(parseTimeout):
		return nil, false, true
	}
}

type parseOutcome struct {
	diags    []syntax.Diagnostic
	panicked bool
}

// applyEdit builds the source of one one-token edit and reports the line range
// it touched. delete removes a token; insert adds one; swap exchanges two
// adjacent tokens. A swap touches two lines, so its range is [lo, hi]; the
// single-token edits return lo == hi.
func applyEdit(f corpusFile, i, op int, rng *rand.Rand) (source string, lo, hi int, ok bool) {
	toks := f.tokens
	real := len(toks) - 1 // exclude EOF
	if real == 0 || i >= real {
		return "", 0, 0, false
	}
	switch op {
	case 0: // delete token i
		t := toks[i]
		source = f.source[:t.Span.Start.Offset] + f.source[t.Span.End.Offset:]
		return source, t.Span.Start.Line, t.Span.Start.Line, true
	case 1: // insert a token before token i
		ins := insertables[rng.IntN(len(insertables))]
		at := toks[i].Span.Start.Offset
		source = f.source[:at] + " " + ins + " " + f.source[at:]
		return source, toks[i].Span.Start.Line, toks[i].Span.Start.Line, true
	case 2: // swap token i with token i+1
		if i+1 >= real {
			return "", 0, 0, false
		}
		a, b := toks[i], toks[i+1]
		source = f.source[:a.Span.Start.Offset] +
			f.source[b.Span.Start.Offset:b.Span.End.Offset] +
			f.source[a.Span.End.Offset:b.Span.Start.Offset] +
			f.source[a.Span.Start.Offset:a.Span.End.Offset] +
			f.source[b.Span.End.Offset:]
		lo, hi = a.Span.Start.Line, b.Span.Start.Line
		if lo > hi {
			lo, hi = hi, lo
		}
		return source, lo, hi, true
	default:
		return "", 0, 0, false
	}
}

// farCase is one edit whose parse produced a diagnostic more than two lines from
// the edit. key is the stable identifier the allowlist pins.
type farCase struct {
	file     string
	editLine int
	op       string
	diagLine int
	prod     string
}

func (c farCase) key() string {
	return fmt.Sprintf("%s:%d %s -> line %d (%s)", c.file, c.editLine, c.op, c.diagLine, c.prod)
}

var opNames = [...]string{"delete", "insert", "swap"}

func FuzzParse(f *testing.F) {
	for _, c := range loadCorpus(f) {
		f.Add([]byte(c.source))
	}
	for _, seed := range generatedSeeds(f) {
		f.Add([]byte(seed))
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) > maxFuzzBytes {
			return
		}
		diags, panicked := func() (d []syntax.Diagnostic, p bool) {
			defer func() {
				if r := recover(); r != nil {
					p = true
				}
			}()
			_, d = syntax.Parse("fuzz.quill", string(data))
			return d, p
		}()
		if panicked {
			t.Fatalf("parser panicked on %d bytes", len(data))
		}
		for _, d := range diags {
			if !spanInside(d, len(data)) {
				t.Fatalf("diagnostic span outside the file: %s", d.Error())
			}
		}
	})
}

// generatedSeeds reuses the grammar generator (grammar_oracle_test.go) to emit
// short valid programs, so the fuzzer is seeded with more than the checked-in
// files. It keeps only fragments the real parser accepts.
func generatedSeeds(tb testing.TB) []string {
	doc := loadGrammar(tb)
	rules := cloneRules(doc)
	// The generator reports derivations through a novel node; mark the top so
	// every File derivation up to the bound is returned (see
	// TestGeneratorAgreesWithRecognizer).
	rules["File"] = &ebnf{kind: ebnfSeq, novel: true, items: []*ebnf{rules["File"]}}
	g := newGenerator(rules, 400000)
	fragments, _ := g.upTo("File", 6)
	var out []string
	for _, frag := range fragments {
		src := render(tokensOf(frag))
		if _, diags := syntax.Parse("generated.quill", src); len(diags) == 0 {
			out = append(out, src)
		}
	}
	return out
}

func TestParserEditLocalization(t *testing.T) {
	corpus := loadCorpus(t)
	rng := rand.New(rand.NewPCG(1, 2))
	stillValid, near, far := 0, 0, 0
	var farCases []farCase
	for n := 0; n < editCount; n++ {
		var f corpusFile
		for {
			f = corpus[rng.IntN(len(corpus))]
			if len(f.tokens) >= 2 {
				break
			}
		}
		real := len(f.tokens) - 1
		i := rng.IntN(real)
		op := rng.IntN(3)
		source, lo, hi, ok := applyEdit(f, i, op, rng)
		if !ok {
			continue
		}
		diags, panicked, hung := parseGuarded(f.name, source)
		if panicked {
			t.Fatalf("%s: %s of token %d panicked the parser", f.name, opNames[op], i)
		}
		if hung {
			t.Fatalf("%s: %s of token %d did not terminate", f.name, opNames[op], i)
		}
		for _, d := range diags {
			if !spanInside(d, len(source)) {
				t.Fatalf("%s: %s of token %d: span outside the file: %s", f.name, opNames[op], i, d.Error())
			}
		}
		if len(diags) == 0 {
			stillValid++
			continue
		}
		for _, d := range diags {
			line := d.Token.Span.Start.Line
			if line >= lo-2 && line <= hi+2 {
				near++
				continue
			}
			far++
			farCases = append(farCases, farCase{
				file: f.name, editLine: lo, op: opNames[op],
				diagLine: line, prod: d.Production,
			})
		}
	}
	sort.Slice(farCases, func(a, b int) bool { return farCases[a].key() < farCases[b].key() })
	allowed := loadAllowlist(t)
	for _, c := range farCases {
		if !allowed[c.key()] {
			t.Errorf("new localization finding: %s", c.key())
		}
	}
	t.Logf("edits=%d stillValid=%d near=%d far=%d", editCount, stillValid, near, far)
	for _, c := range farCases {
		t.Logf("far: %s", c.key())
	}
}

func loadAllowlist(t *testing.T) map[string]bool {
	data, err := os.ReadFile(allowPath)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	set := map[string]bool{}
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		set[line] = true
	}
	return set
}
