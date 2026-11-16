package syntax

import (
	"unicode"
	"unicode/utf8"
)

// Lex scans tokens and reports every lexical error it can locate. Comments and
// whitespace separate tokens; unit literals remain two punctuation tokens so a
// parser can distinguish an empty argument list from a unit-valued argument.
func Lex(file, source string) ([]Token, []Diagnostic) {
	masked, fenceDiagnostics := literateSource(file, source)
	tokens, diagnostics := lex(file, masked)
	return tokens, append(fenceDiagnostics, diagnostics...)
}

func lex(file, source string) ([]Token, []Diagnostic) {
	l := lexer{file: file, source: source, position: Position{File: file, Line: 1, Column: 1}}
	for l.position.Offset < len(source) {
		l.scan()
	}
	l.tokens = append(l.tokens, Token{Kind: EOF, Span: Span{l.position, l.position}})
	return l.tokens, l.diagnostics
}

type lexer struct {
	file, source string
	position     Position
	tokens       []Token
	diagnostics  []Diagnostic
}

func (l *lexer) scan() {
	r := l.peek()
	if unicode.IsSpace(r) {
		l.advance()
		return
	}
	start := l.position
	if r == '-' && l.restHas("--") {
		for l.position.Offset < len(l.source) && l.peek() != '\n' {
			l.advance()
		}
		return
	}
	if unicode.IsLetter(r) {
		l.word(start)
		return
	}
	if r >= '0' && r <= '9' {
		l.number(start)
		return
	}
	if r == '"' {
		l.stringToken(start)
		return
	}
	if r == '_' {
		l.advance()
		l.emit(start, Discard)
		return
	}
	if l.punctuation(start) {
		return
	}
	l.advance()
	l.emit(start, Invalid)
	l.report(l.tokens[len(l.tokens)-1], "P1-P10 lexical token", "this character has no token in the grammar")
}

// word scans a name or keyword. Names are camelCase: an underscore joining two
// parts (`to_rna`) is reported with the camelCase spelling, and the whole word
// stays one name token, so the parser reads on as if the name were well formed.
func (l *lexer) word(start Position) {
	initial := l.peek()
	l.advance()
	joined := false
	for {
		r := l.peek()
		if r == '_' && isNamePart(l.runeAfterNext()) {
			joined = true
		} else if !isNamePart(r) {
			break
		}
		l.advance()
	}
	text := l.source[start.Offset:l.position.Offset]
	kind := LowerName
	if unicode.IsUpper(initial) {
		kind = UpperName
	}
	if keyword, ok := vocabulary[text]; ok && !joined {
		kind = keyword
	}
	l.emit(start, kind)
	if joined {
		l.report(l.tokens[len(l.tokens)-1], "P1-P10 lexical token", "a name holds letters and digits only; write "+camelCase(text)+", not "+text)
	}
}

func isNamePart(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }

// runeAfterNext is the rune after the one peek returns, or 0 at the end.
func (l *lexer) runeAfterNext() rune {
	_, width := utf8.DecodeRuneInString(l.source[l.position.Offset:])
	next := l.position.Offset + width
	if next >= len(l.source) {
		return 0
	}
	r, _ := utf8.DecodeRuneInString(l.source[next:])
	return r
}

// camelCase drops each joining underscore and capitalises the part after it.
func camelCase(name string) string {
	out := make([]rune, 0, len(name))
	upper := false
	for _, r := range name {
		switch {
		case r == '_':
			upper = true
		case upper:
			out = append(out, unicode.ToUpper(r))
			upper = false
		default:
			out = append(out, r)
		}
	}
	return string(out)
}

func (l *lexer) punctuation(start Position) bool {
	for _, width := range []int{3, 2, 1} {
		end := start.Offset + width
		if end > len(l.source) {
			continue
		}
		kind, ok := vocabulary[l.source[start.Offset:end]]
		if !ok {
			continue
		}
		for range width {
			l.advance()
		}
		l.emit(start, kind)
		return true
	}
	return false
}

func (l *lexer) number(start Position) {
	for l.peek() >= '0' && l.peek() <= '9' {
		l.advance()
	}
	kind := IntLit
	offset := l.position.Offset
	if l.peek() == '.' && offset+1 < len(l.source) && l.source[offset+1] >= '0' && l.source[offset+1] <= '9' {
		kind = FloatLit
		l.advance()
		for l.peek() >= '0' && l.peek() <= '9' {
			l.advance()
		}
	}
	l.emit(start, kind)
}

func (l *lexer) stringToken(start Position) {
	l.advance()
	valid := true
	for l.position.Offset < len(l.source) {
		r := l.peek()
		if r == '"' {
			l.advance()
			kind := StringLit
			if !valid {
				kind = Invalid
			}
			l.emit(start, kind)
			return
		}
		if r == '\\' {
			escape := l.position
			l.advance()
			switch l.peek() {
			case 'n', 't', 'r', '"', '\\':
				l.advance()
			default:
				if l.position.Offset < len(l.source) {
					l.advance()
				}
				l.report(Token{Text: l.source[escape.Offset:l.position.Offset], Kind: Invalid, Span: Span{escape, l.position}}, "P10 Escape", "use a defined string escape")
				valid = false
			}
			continue
		}
		l.advance()
	}
	l.emit(start, Invalid)
	l.report(l.tokens[len(l.tokens)-1], "P6 StringLit", "the closing quote is missing")
}

func (l *lexer) peek() rune {
	if l.position.Offset >= len(l.source) {
		return 0
	}
	r, _ := utf8.DecodeRuneInString(l.source[l.position.Offset:])
	return r
}

func (l *lexer) advance() {
	r, width := utf8.DecodeRuneInString(l.source[l.position.Offset:])
	l.position.Offset += width
	if r == '\n' {
		l.position.Line++
		l.position.Column = 1
	} else {
		l.position.Column++
	}
}

func (l *lexer) restHas(s string) bool {
	end := l.position.Offset + len(s)
	return end <= len(l.source) && l.source[l.position.Offset:end] == s
}

func (l *lexer) emit(start Position, kind Kind) {
	l.tokens = append(l.tokens, Token{Kind: kind, Text: l.source[start.Offset:l.position.Offset], Span: Span{start, l.position}})
}

func (l *lexer) report(token Token, production, message string) {
	l.diagnostics = append(l.diagnostics, *located(l.file, l.source, token, production, message))
}
