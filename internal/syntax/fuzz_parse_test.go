package syntax_test

import (
	"fmt"
	"hash/fnv"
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
// diagnostic near the edit. A diagnostic is near when its primary token or its
// Related token is within two lines of the edit; one with neither in range is a
// localization finding. Known findings are pinned in
// testdata/parse_fuzz_allow.txt by construct: file, operation, edited token
// text and diagnostic production, plus an occurrence index among identical
// pins in that file in token order. A finding not in that file fails the test,
// and so does a pinned key that no sampled edit produces, so a parser fix
// cannot leave its key behind. The keys hold no line numbers, so a corpus edit
// that only moves lines (a blank line, a comment, an import) leaves them
// current: the lexer skips whitespace and comments, so such an edit adds no
// tokens and the sampled token positions still name the same constructs.
//
// Each file has its own seed, derived from its cleaned path, so one run reproduces
// and a file's edits depend only on that file: adding, removing or editing another
// corpus file leaves them as they were. The allowlist keys are per-file stable for
// the same reason, and each one names a construct rather than a line. An edit that
// stays valid is not a failure: the parser may accept a mutation because a
// single-token change legitimately rewrites one program into another.
//
// The random edits are scaled to each file's size. A targeted pass follows them,
// because a random edit rarely picks a delimiter: it deletes the first closing
// delimiters of each file and inserts opening ones at seeded positions.

const (
	// editTokens is the token count per random edit: a file gets one random edit
	// per editTokens tokens, between editsMin and editsMax, so a large file is
	// sampled more than a small one, and no file's count depends on another file.
	editTokens = 12
	editsMin   = 4
	editsMax   = 40
	// targetedCap caps each targeted pass per file: closing delimiters deleted,
	// and opening delimiters inserted at seeded positions.
	targetedCap = 6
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

// openers are the opening delimiters the targeted pass inserts. An opener with no
// closer is the edit that leaves a delimiter unbalanced until a later token.
var openers = []string{"(", "{", "["}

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

// spanInside reports whether a diagnostic's primary and related token spans are
// valid half-open intervals inside [0, len]. A span whose End precedes its Start
// fails, which is what the vacuity experiment below plants.
func spanInside(d syntax.Diagnostic, sourceLen int) bool {
	spans := []syntax.Span{d.Token.Span}
	if d.Related != nil {
		spans = append(spans, d.Related.Token.Span)
	}
	for _, s := range spans {
		if s.Start.Offset < 0 || s.Start.Offset > sourceLen ||
			s.End.Offset < 0 || s.End.Offset > sourceLen ||
			s.Start.Offset > s.End.Offset {
			return false
		}
	}
	return true
}

// nearEdit reports whether a diagnostic's primary token or its Related token is
// within two lines of an edit that touches lines [lo, hi].
func nearEdit(d syntax.Diagnostic, lo, hi int) bool {
	inWindow := func(t syntax.Token) bool {
		line := t.Span.Start.Line
		return line >= lo-2 && line <= hi+2
	}
	return inWindow(d.Token) || (d.Related != nil && inWindow(d.Related.Token))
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

// fileSeed is the sampler's seed for one corpus file. It hashes the cleaned path,
// so the seed names the file and not its place in the corpus walk.
func fileSeed(name string) uint64 {
	h := fnv.New64a()
	h.Write([]byte(filepath.Clean(name)))
	return h.Sum64()
}

// insertAt returns f's source with text inserted before token i, and the line of
// token i, which is the line the edit touches.
func insertAt(f corpusFile, i int, text string) (source string, lo, hi int) {
	at := f.tokens[i].Span.Start.Offset
	line := f.tokens[i].Span.Start.Line
	return f.source[:at] + " " + text + " " + f.source[at:], line, line
}

// editCount is the number of random edits a file of n tokens gets.
func editCount(n int) int {
	return min(max((n-1)/editTokens, editsMin), editsMax)
}

// isCloser reports whether a token closes a delimiter pair.
func isCloser(k syntax.Kind) bool {
	return k == syntax.RParen || k == syntax.RBrace || k == syntax.RBracket
}

// applyEdit builds the source of one one-token edit, reports the line range
// it touched, and names the edited token for the allowlist key: the deleted
// token's text, the inserted text, or both swapped texts. delete removes a
// token; insert adds one; swap exchanges two adjacent tokens. A swap touches
// two lines, so its range is [lo, hi]; the single-token edits return lo == hi.
func applyEdit(f corpusFile, i, op int, rng *rand.Rand) (source string, lo, hi int, edit string, ok bool) {
	toks := f.tokens
	real := len(toks) - 1 // exclude EOF
	if real == 0 || i >= real {
		return "", 0, 0, "", false
	}
	switch op {
	case 0: // delete token i
		t := toks[i]
		source = f.source[:t.Span.Start.Offset] + f.source[t.Span.End.Offset:]
		return source, t.Span.Start.Line, t.Span.Start.Line, quoteToken(t.Text), true
	case 1: // insert a token before token i
		ins := insertables[rng.IntN(len(insertables))]
		source, lo, hi = insertAt(f, i, ins)
		return source, lo, hi, quoteToken(ins), true
	case 2: // swap token i with token i+1
		if i+1 >= real {
			return "", 0, 0, "", false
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
		return source, lo, hi, quoteToken(a.Text) + "<->" + quoteToken(b.Text), true
	default:
		return "", 0, 0, "", false
	}
}

// quoteToken renders one token's text unambiguously inside an allowlist key.
func quoteToken(s string) string {
	return fmt.Sprintf("%q", s)
}

// farCase is one edit whose parse produced a diagnostic more than two lines from
// the edit. key is the stable identifier the allowlist pins: the file, the
// operation, the edited token's text and the diagnostic's production, plus the
// occurrence index among identical pins in that file in token order. at is the
// edited token's index and occ its rank in its group; both count tokens, never
// lines, so a corpus edit that only moves lines leaves every key unchanged.
type farCase struct {
	file string
	op   string
	edit string
	prod string
	at   int
	occ  int
}

func (c farCase) key() string {
	return fmt.Sprintf("%s %s %s -> (%s) #%d", c.file, c.op, c.edit, c.prod, c.occ)
}

// group is the key without its occurrence index: the identity a pin shares with
// every other finding of the same shape in the same file, before its index
// tells them apart.
func (c farCase) group() string {
	return fmt.Sprintf("%s %s %s -> (%s)", c.file, c.op, c.edit, c.prod)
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

// editStats counts the sampled edits by outcome. An edit whose parse stays
// valid is not a failure, so it is counted separately from a finding.
type editStats struct {
	sampled, stillValid, near, far int
}

// sampleEdits applies the seeded edit loop to corpus and returns every far
// finding in key order, with its occurrence index assigned. Both the corpus
// keys and their indices hold no line numbers, so the caller can compare one
// run against another across a corpus edit that only moves lines.
func sampleEdits(tb testing.TB, corpus []corpusFile) ([]farCase, editStats) {
	var stats editStats
	var farCases []farCase
	// check parses one edited source and records where its diagnostics land: a
	// diagnostic near the edit (see nearEdit) is near, any other is a finding.
	check := func(f corpusFile, op string, i int, source string, lo, hi int, edit string) {
		stats.sampled++
		diags, panicked, hung := parseGuarded(f.name, source)
		if panicked {
			tb.Fatalf("%s: %s of token %d panicked the parser", f.name, op, i)
		}
		if hung {
			tb.Fatalf("%s: %s of token %d did not terminate", f.name, op, i)
		}
		for _, d := range diags {
			if !spanInside(d, len(source)) {
				tb.Fatalf("%s: %s of token %d: span outside the file: %s", f.name, op, i, d.Error())
			}
		}
		if len(diags) == 0 {
			stats.stillValid++
			return
		}
		for _, d := range diags {
			if nearEdit(d, lo, hi) {
				stats.near++
				continue
			}
			stats.far++
			farCases = append(farCases, farCase{
				file: f.name, op: op, edit: edit, prod: d.Production, at: i,
			})
		}
	}
	for _, f := range corpus {
		if len(f.tokens) < 2 {
			continue
		}
		real := len(f.tokens) - 1
		rng := rand.New(rand.NewPCG(1, fileSeed(f.name)))
		for n := 0; n < editCount(len(f.tokens)); n++ {
			i := rng.IntN(real)
			op := rng.IntN(3)
			if source, lo, hi, edit, ok := applyEdit(f, i, op, rng); ok {
				check(f, opNames[op], i, source, lo, hi, edit)
			}
		}
		// The targeted pass: the first closing delimiters are deleted, and opening
		// delimiters are inserted at seeded positions. These are the edits that
		// unbalance a delimiter, the class the random pass reaches least often.
		deleted := 0
		for i := 0; i < real && deleted < targetedCap; i++ {
			if !isCloser(f.tokens[i].Kind) {
				continue
			}
			deleted++
			if source, lo, hi, edit, ok := applyEdit(f, i, 0, nil); ok {
				check(f, opNames[0], i, source, lo, hi, edit)
			}
		}
		targeted := rand.New(rand.NewPCG(2, fileSeed(f.name)))
		for n := 0; n < targetedCap; n++ {
			i := targeted.IntN(real)
			ins := openers[targeted.IntN(len(openers))]
			source, lo, hi := insertAt(f, i, ins)
			check(f, opNames[1], i, source, lo, hi, quoteToken(ins))
		}
	}
	// Occurrence index within a group. One group is one (file, op, edit, prod)
	// tuple, and each distinct edited token index in it counts once, in token
	// order, so the index is the position of the construct in the file's token
	// stream rather than a line: an added blank line or comment shifts no token
	// index. Two diagnostics reported for one edit share an index, so one edit
	// is one pin.
	sort.Slice(farCases, func(a, b int) bool {
		if farCases[a].group() != farCases[b].group() {
			return farCases[a].group() < farCases[b].group()
		}
		return farCases[a].at < farCases[b].at
	})
	occ := 0
	for i := range farCases {
		switch {
		case i == 0, farCases[i].group() != farCases[i-1].group():
			occ = 0
		case farCases[i].at != farCases[i-1].at:
			occ++
		}
		farCases[i].occ = occ
	}
	sort.Slice(farCases, func(a, b int) bool { return farCases[a].key() < farCases[b].key() })
	return farCases, stats
}

// farKeys returns the allowlist keys of farCases in order.
func farKeys(cases []farCase) []string {
	out := make([]string, len(cases))
	for i, c := range cases {
		out[i] = c.key()
	}
	return out
}

func TestParserEditLocalization(t *testing.T) {
	farCases, stats := sampleEdits(t, loadCorpus(t))
	allowed := loadAllowlist(t)
	produced := make(map[string]bool, len(farCases))
	for _, c := range farCases {
		produced[c.key()] = true
		if !allowed[c.key()] {
			t.Errorf("new localization finding: %s", c.key())
		}
	}
	// A key no sampled edit produces is stale: the fix that removed its finding
	// must remove the key too, or the list keeps a finding that no longer exists.
	var stale []string
	for key := range allowed {
		if !produced[key] {
			stale = append(stale, key)
		}
	}
	sort.Strings(stale)
	for _, key := range stale {
		t.Errorf("stale allowlist key, no sampled edit produces it: %s", key)
	}
	t.Logf("edits=%d stillValid=%d near=%d far=%d", stats.sampled, stats.stillValid, stats.near, stats.far)
	for _, c := range farCases {
		t.Logf("far: %s", c.key())
	}
}

// linePair is the line-only edit applied by
// TestParserEditLocalizationKeysSurviveLineMoves: a blank line and a comment
// line. The lexer skips both, so neither enters the token stream, and both sit
// before every token, so the shift is uniform: an edit and its diagnostic move
// together and the line distance between them is unchanged.
const linePair = "\n-- line moved\n"

// shiftLines returns the corpus with every file's lines shifted by one blank
// line and one comment line at the top. This is the scratch copy: the corpus on
// disk is not edited. It is the edit the allowlist must survive, because the
// import line a prelude slice adds to a corpus file moves every line of that
// file the same way.
func shiftLines(tb testing.TB, corpus []corpusFile) []corpusFile {
	out := make([]corpusFile, 0, len(corpus))
	for _, f := range corpus {
		source := linePair + f.source
		name := f.name
		if _, diags := syntax.Parse(name, source); len(diags) != 0 {
			tb.Fatalf("%s: a line-only edit left the file unparseable: %s", name, diags[0].Error())
		}
		tokens, diags := syntax.Lex(name, source)
		if len(diags) != 0 {
			tb.Fatalf("%s: a line-only edit left the file unlexable", name)
		}
		out = append(out, corpusFile{name: name, source: source, tokens: tokens})
	}
	return out
}

// TestParserEditLocalizationKeysSurviveLineMoves pins the other half of the
// allowlist's contract: the keys name constructs, not places. Shifting every
// corpus file's lines by a blank line and a comment line leaves the sampled
// edits, their findings and their keys unchanged. Adding imports must not
// change which constructs the allowlist identifies.
func TestParserEditLocalizationKeysSurviveLineMoves(t *testing.T) {
	corpus := loadCorpus(t)
	want, wantStats := sampleEdits(t, corpus)
	got, gotStats := sampleEdits(t, shiftLines(t, corpus))
	if wantStats != gotStats {
		t.Errorf("line moves changed the edit statistics: before %+v, after %+v", wantStats, gotStats)
	}
	before, after := strings.Join(farKeys(want), "\n"), strings.Join(farKeys(got), "\n")
	if before != after {
		t.Fatalf("a line move changed the pinned findings, so the keys still name a place:\nbefore:\n%s\nafter:\n%s",
			before, after)
	}
	t.Logf("edits=%d far=%d stable across line moves", gotStats.sampled, gotStats.far)
}

// A match nested in the arm body of a match, with one closing brace deleted,
// makes every enclosing match run to the end of the file before it fails. The
// retry that resolves the scrutinee's payload-versus-arm-block ambiguity once
// scanned every brace of that failed read, including the braces inside the
// arms, so each enclosing match re-read the arms once per brace and the nested
// matches re-read them in turn. One deleted brace then multiplied the cost by
// the braces of every enclosing match: the corpus file catalog.quill hung in
// readMatch this way, and this shape reproduces it at the smallest size that
// still exceeds parseTimeout.
func TestNestedMatchSurvivesADeletedClosingBrace(t *testing.T) {
	const depth = 10
	var b strings.Builder
	b.WriteString("v = match a {\n")
	for level := 1; level <= depth; level++ {
		b.WriteString(strings.Repeat("  ", level) + "A { f: g } -> match a {\n")
	}
	b.WriteString(strings.Repeat("  ", depth+1) + "A { f: g } -> 1,\n")
	b.WriteString(strings.Repeat("  ", depth+1) + "B { f: g } -> C { f: g }\n")
	for level := depth; level >= 1; level-- {
		b.WriteString(strings.Repeat("  ", level) + "},\n")
		b.WriteString(strings.Repeat("  ", level) + "B { f: g } -> C { f: g }\n")
	}
	b.WriteString("}\n")
	source := b.String()

	closer := strings.Index(source, "\n"+strings.Repeat("  ", depth)+"},")
	brace := closer + 1 + len(strings.Repeat("  ", depth))
	edited := source[:brace] + source[brace+1:]

	diags, panicked, hung := parseGuarded("nested-match.quill", edited)
	if panicked {
		t.Fatal("the parser panicked on a nested match with one brace deleted")
	}
	if hung {
		t.Fatal("a nested match with one closing brace deleted did not terminate")
	}
	if len(diags) != 1 {
		for _, d := range diags {
			t.Errorf("diagnostic at line %d [%s]: %s", d.Token.Span.Start.Line, d.Production, d.Message)
		}
		t.Fatalf("want one diagnostic for the unclosed arm block, got %d", len(diags))
	}
	diag := diags[0]
	if diag.Production != "P33 Match" {
		t.Fatalf("diagnostic production = %q, want P33 Match", diag.Production)
	}
	if !spanInside(diag, len(edited)) {
		t.Fatalf("diagnostic span outside the file: %s", diag.Error())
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
