package syntax_test

import (
	"sort"
	"strings"
	"testing"
)

// derives reports whether the grammar derives a token string from File. It is the
// oracle for "the original grammar rejects this": it is written over the same
// EBNF tree as the generator but shares no code with it, so a disagreement
// between the two is a defect in one of them (TestGeneratorAgreesWithRecognizer).
func (d *grammarDoc) derives(tokens []string) bool {
	if len(tokens) > 62 {
		return false
	}
	r := &recognizer{doc: d, tokens: tokens, memo: map[recKey]uint64{}}
	return r.ends(d.rules["File"], 0)&(1<<uint(len(tokens))) != 0
}

type recKey struct {
	name string
	pos  int
}

type recognizer struct {
	doc    *grammarDoc
	tokens []string
	memo   map[recKey]uint64
}

// ends returns the set of positions where n can stop having started at pos, as a
// bitmask. The grammar has no left recursion, so a nonterminal met again at the
// same position is a cycle and contributes nothing.
func (r *recognizer) ends(n *ebnf, pos int) uint64 {
	switch n.kind {
	case ebnfLit:
		if pos < len(r.tokens) && r.tokens[pos] == n.text {
			return 1 << uint(pos+1)
		}
		return 0
	case ebnfRef:
		if tokenClasses[n.text] {
			if pos < len(r.tokens) && r.matchesClass(n.text, r.tokens[pos]) {
				return 1 << uint(pos+1)
			}
			return 0
		}
		key := recKey{n.text, pos}
		if got, seen := r.memo[key]; seen {
			return got
		}
		r.memo[key] = 0
		got := r.ends(r.doc.rules[n.text], pos)
		r.memo[key] = got
		return got
	case ebnfAlt:
		var out uint64
		for _, c := range n.items {
			out |= r.ends(c, pos)
		}
		return out
	case ebnfOpt:
		return 1<<uint(pos) | r.ends(n.items[0], pos)
	case ebnfRep:
		reached := uint64(1) << uint(pos)
		frontier := reached
		for frontier != 0 {
			var next uint64
			for p := 0; p <= len(r.tokens); p++ {
				if frontier&(1<<uint(p)) != 0 {
					next |= r.ends(n.items[0], p)
				}
			}
			frontier = next &^ reached
			reached |= next
		}
		return reached
	default: // sequence
		cur := uint64(1) << uint(pos)
		for _, c := range n.items {
			var next uint64
			for p := 0; p <= len(r.tokens); p++ {
				if cur&(1<<uint(p)) != 0 {
					next |= r.ends(c, p)
				}
			}
			cur = next
		}
		return cur
	}
}

// matchesClass reports whether a token is an instance of a token class. A
// contextual word is a LowerName too: `test` names a value wherever a LowerName
// is allowed, and the grammar says so with "test"~ (doc/grammar.md, legend).
func (r *recognizer) matchesClass(class, token string) bool {
	if token == classToken(class) {
		return true
	}
	return class == "LowerName" && r.doc.contextual[token]
}

// shortest returns the shortest token string a node derives. It builds the host
// contexts a generated fragment is embedded in.
type shortestTable struct {
	doc *grammarDoc
	min map[string]int
}

func newShortestTable(d *grammarDoc) *shortestTable {
	s := &shortestTable{doc: d, min: map[string]int{}}
	const inf = 1 << 20
	for name := range d.rules {
		s.min[name] = inf
	}
	for changed := true; changed; {
		changed = false
		for _, name := range sortedNames(d.rules) {
			if l := s.minLen(d.rules[name]); l < s.min[name] {
				s.min[name] = l
				changed = true
			}
		}
	}
	return s
}

func (s *shortestTable) minLen(n *ebnf) int {
	const inf = 1 << 20
	switch n.kind {
	case ebnfLit:
		return 1
	case ebnfRef:
		if tokenClasses[n.text] {
			return 1
		}
		return s.min[n.text]
	case ebnfOpt, ebnfRep:
		return 0
	case ebnfAlt:
		best := inf
		for _, c := range n.items {
			if l := s.minLen(c); l < best {
				best = l
			}
		}
		return best
	default:
		total := 0
		for _, c := range n.items {
			total += s.minLen(c)
			if total > inf {
				return inf
			}
		}
		return total
	}
}

func (s *shortestTable) tokens(n *ebnf, depth int) []string {
	if depth > 200 {
		panic("shortest derivation does not terminate")
	}
	switch n.kind {
	case ebnfLit:
		return []string{n.text}
	case ebnfRef:
		if tokenClasses[n.text] {
			return []string{classToken(n.text)}
		}
		return s.tokens(s.doc.rules[n.text], depth+1)
	case ebnfOpt, ebnfRep:
		return nil
	case ebnfAlt:
		best := n.items[0]
		for _, c := range n.items[1:] {
			if s.minLen(c) < s.minLen(best) {
				best = c
			}
		}
		return s.tokens(best, depth+1)
	default:
		var out []string
		for _, c := range n.items {
			out = append(out, s.tokens(c, depth+1)...)
		}
		return out
	}
}

type hostContext struct{ prefix, suffix []string }

func (h hostContext) size() int { return len(h.prefix) + len(h.suffix) }

func (h hostContext) key() string {
	return strings.Join(h.prefix, " ") + "|" + strings.Join(h.suffix, " ")
}

// maxHostsPerProduction bounds how many surroundings a fragment is tried in.
const maxHostsPerProduction = 3

// hostContexts finds, for every nonterminal reachable from File, the prefix and
// suffix that complete a fragment of that nonterminal into a File: the shortest
// one, and the shortest one through each other production that uses it, up to
// maxHostsPerProduction. The contexts come from the original grammar, so a
// fragment a mutant derives is embedded in the original's own surroundings and
// the only new material in the result is the fragment.
func hostContexts(d *grammarDoc) map[string][]hostContext {
	short := newShortestTable(d)
	ctx := map[string]hostContext{"File": {}}

	// visit calls found for every nonterminal reference in n, with the shortest
	// tokens that complete the reference to a derivation of n's production.
	var visit func(n *ebnf, pre, suf []string, found func(name string, h hostContext))
	visit = func(n *ebnf, pre, suf []string, found func(string, hostContext)) {
		switch n.kind {
		case ebnfRef:
			if !tokenClasses[n.text] {
				found(n.text, hostContext{append([]string(nil), pre...), append([]string(nil), suf...)})
			}
		case ebnfAlt, ebnfOpt, ebnfRep:
			for _, c := range n.items {
				visit(c, pre, suf, found)
			}
		case ebnfSeq:
			for i, c := range n.items {
				p := append([]string(nil), pre...)
				for _, before := range n.items[:i] {
					p = append(p, short.tokens(before, 0)...)
				}
				var s []string
				for _, after := range n.items[i+1:] {
					s = append(s, short.tokens(after, 0)...)
				}
				visit(c, p, append(s, suf...), found)
			}
		}
	}

	for changed := true; changed; {
		changed = false
		for _, name := range sortedNames(d.rules) {
			here, known := ctx[name]
			if !known {
				continue
			}
			visit(d.rules[name], here.prefix, here.suffix, func(ref string, h hostContext) {
				if old, have := ctx[ref]; !have || h.size() < old.size() {
					ctx[ref] = h
					changed = true
				}
			})
		}
	}

	// With every production's shortest context settled, collect the best context
	// each parent production gives its children.
	byParent := map[string]map[string]hostContext{}
	for _, name := range sortedNames(d.rules) {
		here, known := ctx[name]
		if !known {
			continue
		}
		visit(d.rules[name], here.prefix, here.suffix, func(ref string, h hostContext) {
			if byParent[ref] == nil {
				byParent[ref] = map[string]hostContext{}
			}
			if old, have := byParent[ref][name]; !have || h.size() < old.size() {
				byParent[ref][name] = h
			}
		})
	}
	hosts := map[string][]hostContext{}
	for name, best := range ctx {
		list := []hostContext{best}
		seen := map[string]bool{best.key(): true}
		var rest []hostContext
		for _, parent := range sortedHostNames(byParent[name]) {
			if h := byParent[name][parent]; !seen[h.key()] {
				seen[h.key()] = true
				rest = append(rest, h)
			}
		}
		sort.SliceStable(rest, func(i, j int) bool { return rest[i].size() < rest[j].size() })
		if room := maxHostsPerProduction - 1; len(rest) > room {
			rest = rest[:room]
		}
		hosts[name] = append(list, rest...)
	}
	return hosts
}

func sortedHostNames(m map[string]hostContext) []string {
	names := make([]string, 0, len(m))
	for name := range m {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// A generator enumerates the token strings a grammar derives, up to a length.
// Enumeration is exhaustive and ordered, so it has no seed and a run reproduces.
//
// To keep the count finite and small, an alternation of single tokens stands for
// all its members with its first member plus any member a mutation added. That is
// a bound on the language explored, recorded here rather than hidden: the members
// of P29 ReservedType, P37d CmpOp and P48 PatternName past the first are not
// separately enumerated.
type generator struct {
	rules  map[string]*ebnf
	all    map[genKey][]string
	novel  map[genKey][]string
	stored int
	budget int
}

type genKey struct {
	node *ebnf
	n    int
}

type budgetExceeded struct{}

func newGenerator(rules map[string]*ebnf, budget int) *generator {
	return &generator{rules: rules, all: map[genKey][]string{}, novel: map[genKey][]string{}, budget: budget}
}

// upTo returns every string of a nonterminal's body up to n tokens, and the
// subset with a derivation through a node a mutation added. ok is false when the
// budget ran out, and the largest length that completed is returned in reached.
func (g *generator) upTo(name string, max int) (novel []string, reached int) {
	body := g.rules[name]
	for n := 0; n <= max; n++ {
		got, ok := g.try(body, n)
		if !ok {
			return novel, n - 1
		}
		novel = append(novel, got...)
		reached = n
	}
	return novel, reached
}

func (g *generator) try(body *ebnf, n int) (novel []string, ok bool) {
	defer func() {
		if r := recover(); r != nil {
			if _, over := r.(budgetExceeded); !over {
				panic(r)
			}
			ok = false
		}
	}()
	_, novel = g.gen(body, n)
	return novel, true
}

func (g *generator) gen(n *ebnf, length int) (all, novel []string) {
	key := genKey{n, length}
	if got, ok := g.all[key]; ok {
		return got, g.novel[key]
	}
	// A node met again while it is being computed at the same length is a cycle
	// through zero tokens. It contributes nothing.
	g.all[key], g.novel[key] = nil, nil
	all, novel = g.compute(n, length)
	if n.novel {
		novel = all
	}
	all, novel = dedupe(all), dedupe(novel)
	g.stored += len(all) + len(novel)
	if g.stored > g.budget {
		panic(budgetExceeded{})
	}
	g.all[key], g.novel[key] = all, novel
	return all, novel
}

func (g *generator) compute(n *ebnf, length int) (all, novel []string) {
	switch n.kind {
	case ebnfLit:
		if length == 1 {
			return []string{n.text}, nil
		}
		return nil, nil
	case ebnfRef:
		if tokenClasses[n.text] {
			if length == 1 {
				return []string{classToken(n.text)}, nil
			}
			return nil, nil
		}
		return g.gen(g.rules[n.text], length)
	case ebnfAlt:
		items := n.items
		if pureTokens(n) {
			items = items[:1:1]
			for _, c := range n.items[1:] {
				if c.novel {
					items = append(items, c)
				}
			}
		}
		for _, c := range items {
			a, nv := g.gen(c, length)
			all, novel = append(all, a...), append(novel, nv...)
		}
		return all, novel
	case ebnfOpt:
		if length == 0 {
			if n.skipNovel {
				return []string{""}, []string{""}
			}
			return []string{""}, nil
		}
		return g.gen(n.items[0], length)
	case ebnfRep:
		return g.rep(n.items[0], length)
	default:
		return g.seq(n.items, length)
	}
}

func (g *generator) rep(item *ebnf, length int) (all, novel []string) {
	if length == 0 {
		return []string{""}, nil
	}
	for first := 1; first <= length; first++ {
		headAll, headNov := g.gen(item, first)
		if len(headAll) == 0 {
			continue
		}
		tailAll, tailNov := g.rep(item, length-first)
		all, novel = combine(all, novel, headAll, headNov, tailAll, tailNov)
	}
	return all, novel
}

func (g *generator) seq(items []*ebnf, length int) (all, novel []string) {
	if len(items) == 0 {
		if length == 0 {
			return []string{""}, nil
		}
		return nil, nil
	}
	for first := 0; first <= length; first++ {
		headAll, headNov := g.gen(items[0], first)
		if len(headAll) == 0 {
			continue
		}
		tailAll, tailNov := g.seq(items[1:], length-first)
		all, novel = combine(all, novel, headAll, headNov, tailAll, tailNov)
	}
	return all, novel
}

// combine appends the concatenations of two sets. A concatenation is novel when
// either half is.
func combine(all, novel, headAll, headNov, tailAll, tailNov []string) ([]string, []string) {
	for _, h := range headAll {
		for _, t := range tailAll {
			all = append(all, join(h, t))
		}
	}
	for _, h := range headNov {
		for _, t := range tailAll {
			novel = append(novel, join(h, t))
		}
	}
	for _, h := range headAll {
		for _, t := range tailNov {
			novel = append(novel, join(h, t))
		}
	}
	return all, novel
}

func join(a, b string) string {
	switch {
	case a == "":
		return b
	case b == "":
		return a
	}
	return a + " " + b
}

func pureTokens(n *ebnf) bool {
	for _, c := range n.items {
		if c.kind != ebnfLit && !(c.kind == ebnfRef && tokenClasses[c.text]) {
			return false
		}
	}
	return true
}

func dedupe(in []string) []string {
	if len(in) < 2 {
		return in
	}
	seen := make(map[string]bool, len(in))
	out := in[:0:0]
	for _, s := range in {
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}

func tokenCount(s string) int {
	if s == "" {
		return 0
	}
	return strings.Count(s, " ") + 1
}

func orderFragments(in []string) {
	sort.Slice(in, func(i, j int) bool {
		if a, b := tokenCount(in[i]), tokenCount(in[j]); a != b {
			return a < b
		}
		return in[i] < in[j]
	})
}

// render turns a token string into source text. Each name class takes the next
// name from a fixed pool, so one fragment never repeats a name by accident: a
// repeated binding is rejected by the parser for a reason the grammar does not
// give, and would hide what the fragment is testing.
func render(tokens []string) string {
	lower, upper := 0, 0
	out := make([]string, len(tokens))
	for i, t := range tokens {
		switch t {
		case classToken("LowerName"):
			out[i] = "abcdefghijklmnopqrstuvwxyz"[lower%26 : lower%26+1]
			if lower >= 26 {
				out[i] += "1"
			}
			lower++
		case classToken("UpperName"):
			out[i] = "ABCDEFGHIJKLMNOPQRSTUVWXYZ"[upper%26 : upper%26+1]
			if upper >= 26 {
				out[i] += "1"
			}
			upper++
		case classToken("IntLit"):
			out[i] = "1"
		case classToken("FloatLit"):
			out[i] = "2.5"
		case classToken("StringLit"):
			out[i] = `"s"`
		default:
			out[i] = t
		}
	}
	return strings.Join(out, " ")
}

func tokensOf(fragment string) []string {
	if fragment == "" {
		return nil
	}
	return strings.Split(fragment, " ")
}

func TestGrammarReaderReadsEveryProduction(t *testing.T) {
	doc := loadGrammar(t)
	if got := doc.rules["MainDecl"].String(); got != `"main" [ Annotation ] "=" Expr` {
		t.Fatalf("MainDecl read as %s", got)
	}
	// Every production with a case is read, except the prose ones.
	covered := map[string]bool{}
	for _, id := range doc.ids {
		covered[id] = true
	}
	for _, c := range productionCases {
		if !covered[c.production] && !proseProductions[c.production] {
			t.Errorf("%s has a case and the grammar reader did not read it", c.production)
		}
	}
}

// The generator and the recognizer are independent implementations of one
// grammar. Every string the generator derives from the original grammar must be
// recognized, and a recognizer that accepts everything is caught by the strings
// below it that must not be.
func TestGeneratorAgreesWithRecognizer(t *testing.T) {
	doc := loadGrammar(t)
	whole := cloneRules(doc)
	for _, name := range doc.order {
		whole[name].novel = false
	}
	whole["File"] = &ebnf{kind: ebnfSeq, novel: true, items: []*ebnf{whole["File"]}}
	g := newGenerator(whole, 400000)
	fragments, reached := g.upTo("File", 6)
	if reached < 5 || len(fragments) < 500 {
		t.Fatalf("generator reached %d tokens with %d strings, too little to mean anything", reached, len(fragments))
	}
	for _, f := range fragments {
		if !doc.derives(tokensOf(f)) {
			t.Fatalf("the generator derived %q and the recognizer rejects it", f)
		}
	}
	t.Logf("File strings up to %d tokens: %d, all recognized", reached, len(fragments))

	for _, bad := range []string{
		"<LowerName> =",
		"<LowerName> = <IntLit> +",
		"type <UpperName> = <UpperName>",
		"pub main = <IntLit>",
		"<LowerName> = <UpperName> { <UpperName> : <IntLit> }",
		"<LowerName> = match <LowerName> { <UpperName> -> <IntLit> } . <LowerName>",
	} {
		if doc.derives(tokensOf(bad)) {
			t.Errorf("the recognizer accepts %q", bad)
		}
	}
	if !doc.derives(tokensOf("<LowerName> = <UpperName> { <LowerName> : <FloatLit> }")) {
		t.Error("the recognizer rejects Rect { width: 2.0 }")
	}
	call := tokensOf("<LowerName> = <LowerName> ( <IntLit> , <IntLit> )")
	if !doc.derives(call) || !parserAccepts(render(call)) {
		t.Error("a generated multi-argument call must derive and parse with either spacing")
	}
}

func cloneRules(d *grammarDoc) map[string]*ebnf {
	out := make(map[string]*ebnf, len(d.rules))
	mapping := map[*ebnf]*ebnf{}
	for name, body := range d.rules {
		out[name] = cloneEBNF(body, mapping)
	}
	return out
}
