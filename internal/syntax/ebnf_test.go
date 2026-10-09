package syntax_test

import (
	"fmt"
	"os"
	"sort"
	"strings"
	"testing"
)

// This file reads the production list in doc/grammar.md as EBNF. The generator,
// the recognizer and the mutation operators all work on this one tree, so a
// production changes in one place: the document.
//
// The lexical productions are not read. P1, P6 and P10 are prose over characters,
// and P2-P5 are character classes. The grammar is read at the token level, where
// those five name a class of token (see tokenClasses) and every other terminal is
// a literal token. P51 is prose about the initial environment, not syntax.

type ebnfKind int

const (
	ebnfSeq ebnfKind = iota
	ebnfAlt
	ebnfOpt
	ebnfRep
	ebnfLit // a literal token: "->", "match"
	ebnfRef // a nonterminal, or a token class
)

type ebnf struct {
	kind  ebnfKind
	text  string // the literal, or the name a ref points at
	items []*ebnf
	// contextual marks a literal written "word"~: the word is a keyword where the
	// grammar puts it, and also a LowerName everywhere a LowerName is allowed.
	contextual bool
	// novel marks a node a mutation added: every derivation through it is a
	// derivation the original grammar did not have.
	novel bool
	// skipNovel marks an opt a mutation introduced: its empty derivation is the
	// new one.
	skipNovel bool
}

// tokenClasses are the lexical productions, read as one token each.
var tokenClasses = map[string]bool{"UpperName": true, "LowerName": true, "IntLit": true, "FloatLit": true, "StringLit": true}

// proseProductions are written over characters or about the environment, so they
// are not grammar the token-level reader can take.
var proseProductions = map[string]bool{"P1": true, "P2": true, "P3": true, "P4": true, "P5": true, "P6": true, "P10": true, "P51": true}

type grammarDoc struct {
	rules map[string]*ebnf  // by nonterminal name
	ids   map[string]string // nonterminal name -> production ID
	order []string          // nonterminal names in document order
	// contextual holds every word written "word"~ anywhere in the grammar.
	contextual map[string]bool
}

func loadGrammar(t testing.TB) *grammarDoc {
	t.Helper()
	document, err := os.ReadFile("../../doc/grammar.md")
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(string(document), "\n")
	doc := &grammarDoc{rules: map[string]*ebnf{}, ids: map[string]string{}, contextual: map[string]bool{}}
	for i := 0; i < len(lines); i++ {
		id, ok := productionID(lines[i])
		if !ok || proseProductions[id] {
			continue
		}
		head, body, _ := strings.Cut(lines[i], "::=")
		name := strings.TrimSpace(strings.TrimPrefix(head, id))
		// A production continues on the indented lines below it.
		for i+1 < len(lines) && strings.HasPrefix(lines[i+1], " ") && strings.TrimSpace(lines[i+1]) != "" {
			i++
			body += " " + lines[i]
		}
		tree, err := parseEBNF(body)
		if err != nil {
			t.Fatalf("%s %s: %v", id, name, err)
		}
		doc.rules[name] = tree
		doc.ids[name] = id
		doc.order = append(doc.order, name)
	}
	for _, name := range doc.order {
		walkEBNF(doc.rules[name], func(n *ebnf) {
			if n.kind == ebnfRef && !tokenClasses[n.text] && doc.rules[n.text] == nil {
				t.Fatalf("%s refers to %s, which the grammar reader does not define", doc.ids[name], n.text)
			}
			if n.kind == ebnfLit && n.contextual {
				doc.contextual[n.text] = true
			}
		})
	}
	return doc
}

func walkEBNF(n *ebnf, visit func(*ebnf)) {
	visit(n)
	for _, c := range n.items {
		walkEBNF(c, visit)
	}
}

// cloneEBNF copies a tree and returns the old-to-new node map, so a mutation can
// be applied at the copy of a site found in the original.
func cloneEBNF(n *ebnf, mapping map[*ebnf]*ebnf) *ebnf {
	c := &ebnf{kind: n.kind, text: n.text, contextual: n.contextual, novel: n.novel, skipNovel: n.skipNovel}
	for _, item := range n.items {
		c.items = append(c.items, cloneEBNF(item, mapping))
	}
	mapping[n] = c
	return c
}

func (n *ebnf) String() string {
	switch n.kind {
	case ebnfLit:
		if n.contextual {
			return `"` + n.text + `"~`
		}
		return `"` + n.text + `"`
	case ebnfRef:
		return n.text
	case ebnfOpt:
		return "[ " + n.items[0].String() + " ]"
	case ebnfRep:
		return "{ " + n.items[0].String() + " }"
	}
	parts := make([]string, len(n.items))
	for i, c := range n.items {
		parts[i] = c.String()
	}
	if n.kind == ebnfAlt {
		return strings.Join(parts, " | ")
	}
	return strings.Join(parts, " ")
}

type ebnfToken struct {
	kind byte // 'q' quoted literal, 'i' identifier, 'p' punctuation
	text string
}

func parseEBNF(body string) (*ebnf, error) {
	var tokens []ebnfToken
	for i := 0; i < len(body); {
		c := body[i]
		switch {
		case c == ' ' || c == '\t':
			i++
		case c == '"':
			end := strings.IndexByte(body[i+1:], '"')
			if end < 0 {
				return nil, fmt.Errorf("unterminated literal in %q", body)
			}
			tokens = append(tokens, ebnfToken{'q', body[i+1 : i+1+end]})
			i += end + 2
		case strings.ContainsRune("|{}[]()~", rune(c)):
			tokens = append(tokens, ebnfToken{'p', string(c)})
			i++
		case c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z':
			j := i
			for j < len(body) && (body[j] >= 'A' && body[j] <= 'Z' || body[j] >= 'a' && body[j] <= 'z' || body[j] >= '0' && body[j] <= '9') {
				j++
			}
			tokens = append(tokens, ebnfToken{'i', body[i:j]})
			i = j
		default:
			return nil, fmt.Errorf("unexpected %q in %q", c, body)
		}
	}
	p := &ebnfParser{tokens: tokens}
	tree, err := p.alternation()
	if err != nil {
		return nil, err
	}
	if p.pos != len(tokens) {
		return nil, fmt.Errorf("trailing %q in %q", tokens[p.pos].text, body)
	}
	return tree, nil
}

type ebnfParser struct {
	tokens []ebnfToken
	pos    int
}

func (p *ebnfParser) peekPunct(s string) bool {
	return p.pos < len(p.tokens) && p.tokens[p.pos].kind == 'p' && p.tokens[p.pos].text == s
}

func (p *ebnfParser) alternation() (*ebnf, error) {
	var branches []*ebnf
	for {
		seq, err := p.sequence()
		if err != nil {
			return nil, err
		}
		branches = append(branches, seq)
		if !p.peekPunct("|") {
			break
		}
		p.pos++
	}
	if len(branches) == 1 {
		return branches[0], nil
	}
	return &ebnf{kind: ebnfAlt, items: branches}, nil
}

func (p *ebnfParser) sequence() (*ebnf, error) {
	var items []*ebnf
	for p.pos < len(p.tokens) {
		tok := p.tokens[p.pos]
		if tok.kind == 'p' && (tok.text == "|" || tok.text == "]" || tok.text == "}" || tok.text == ")") {
			break
		}
		p.pos++
		switch {
		case tok.kind == 'q':
			lit := &ebnf{kind: ebnfLit, text: tok.text}
			if p.peekPunct("~") {
				p.pos++
				lit.contextual = true
			}
			items = append(items, lit)
		case tok.kind == 'i':
			items = append(items, &ebnf{kind: ebnfRef, text: tok.text})
		default:
			closer := map[string]string{"[": "]", "{": "}", "(": ")"}[tok.text]
			inner, err := p.alternation()
			if err != nil {
				return nil, err
			}
			if !p.peekPunct(closer) {
				return nil, fmt.Errorf("missing %s", closer)
			}
			p.pos++
			switch tok.text {
			case "[":
				items = append(items, &ebnf{kind: ebnfOpt, items: []*ebnf{inner}})
			case "{":
				items = append(items, &ebnf{kind: ebnfRep, items: []*ebnf{inner}})
			default:
				items = append(items, inner)
			}
		}
	}
	if len(items) == 0 {
		return nil, fmt.Errorf("empty sequence")
	}
	if len(items) == 1 {
		return items[0], nil
	}
	return &ebnf{kind: ebnfSeq, items: items}, nil
}

// classToken is how a token class appears in a token string, so a class and a
// literal cannot be confused.
func classToken(name string) string { return "<" + name + ">" }

func sortedNames(m map[string]*ebnf) []string {
	names := make([]string, 0, len(m))
	for name := range m {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}
