package syntax

import (
	"slices"
	"strconv"
	"strings"

	"quill/internal/types"
)

// Parse returns complete declarations and located diagnostics. Programs with
// semantic errors still parse: exhaustiveness, the main boundary and S13 belong
// to the checker. A declaration with a syntax error is not returned as valid.
func Parse(name, source string) (*File, []Diagnostic) {
	masked, fenceDiagnostics := literateSource(name, source)
	file, diagnostics := parse(name, masked, reservedConstructors())
	diagnostics = append(diagnostics, fenceDiagnostics...)
	slices.SortStableFunc(diagnostics, func(a, b Diagnostic) int { return a.Token.Span.Start.Offset - b.Token.Span.Start.Offset })
	return file, diagnostics
}

// parse reads a file given the constructors already in scope before it.
func parse(name, source string, reserved map[string][]types.Param) (*File, []Diagnostic) {
	tokens, diagnostics := lex(name, source)
	constructors := declaredConstructors(tokens)
	for name, params := range reserved {
		if _, declared := constructors[name]; !declared {
			constructors[name] = params
		}
	}
	p := parser{name: name, source: source, tokens: tokens, diagnostics: diagnostics,
		stops: map[int]bool{}, constructors: constructors, namespaces: importedNamespaces(tokens)}
	file := &File{Name: name, Source: source}
	// anchor is the first token of the declaration that recovery belongs to. An
	// attempt that does not start a line at or left of the anchor's column continues
	// that declaration, so a failure in it recovers from the anchor, not from the
	// attempt.
	anchor := -1
	for p.token().Kind != EOF {
		start := p.mark()
		if anchor < 0 || (startsLine(p.tokens, start.pos) && p.tokens[start.pos].Span.Start.Column <= p.tokens[anchor].Span.Start.Column) {
			anchor = start.pos
		}
		p.scope++
		decl, err := p.readDecl()
		if err != nil {
			if err.Token.Kind != Invalid {
				p.diagnostics = append(p.diagnostics, *err)
			}
			p.unions = p.unions[:start.unions]
			p.recover(anchor, start.pos)
			anchor = p.pos
			continue
		}
		anchor = start.pos
		file.Declarations = append(file.Declarations, decl)
		if declared, ok := decl.(*TypeDecl); ok {
			for _, derived := range declared.Derives {
				file.Declarations = append(file.Declarations, derived)
			}
		}
	}
	p.checkAnnotations()
	file.Unions = p.unions
	slices.SortStableFunc(p.diagnostics, func(a, b Diagnostic) int { return a.Token.Span.Start.Offset - b.Token.Span.Start.Offset })
	return file, p.diagnostics
}

// Go's stack grows, but untrusted input must not grow it without a bound. The
// limit admits the 5000-level corpus contract and reports excess nesting normally.
const maxNesting = 8192

type parser struct {
	name, source            string
	tokens                  []Token
	pos, next, scope, depth int
	angleDepth              int
	captures                int
	stops                   map[int]bool
	unions                  []Union
	annotations             []annotation
	splits                  []split
	constructors            map[string][]types.Param
	// namespaces are the names this file's P19b imports bind with `as`. A namespace
	// followed by `.` and a lower-case name is a qualified value, not a field access.
	namespaces  map[string]bool
	diagnostics []Diagnostic
}

type annotation struct {
	name   string
	token  Token
	inline bool
}
type checkpoint struct{ pos, next, unions, splits int }

// split remembers a `>=` token that closeAngle rewrote, so a restore can put it back.
type split struct {
	pos   int
	token Token
}

func (p *parser) readDecl() (Decl, *Diagnostic) {
	pubTok := p.token()
	public := false
	if pubTok.Kind == Pub {
		public = true
		p.pos++
	}
	start := p.token()
	if start.Kind == LowerName && start.Text == opaqueKeyword && p.peek(1).Kind == Type {
		return p.readOpaqueTypeDecl(public, pubTok)
	}
	if start.Kind == LowerName && start.Text == factKeyword && p.peek(1).Kind == LowerName && p.peek(2).Kind == LParen {
		return p.readFactDecl(public, pubTok)
	}
	switch start.Kind {
	case Import:
		if p.peek(1).Kind == LowerName && p.peek(1).Text == foreignKeyword {
			return p.readForeignDecl(public, pubTok)
		}
		if p.peek(1).Kind == LowerName && p.peek(1).Text == runtimeKeyword && p.peek(2).Kind == LBrace {
			return p.readRuntimeDecl(public, pubTok)
		}
		if public {
			return nil, p.fail("P19b ImportDecl", "import cannot be marked pub")
		}
		return p.readImportDecl()
	case Protocol:
		return p.readProtocolDecl(public, pubTok)
	case Implement:
		if public {
			return nil, p.fail("P14c ImplementDecl", "implement cannot be marked pub")
		}
		return p.readImplementDecl()
	case Service:
		p.pos++
		name, err := p.expect(LowerName, "P13 ServiceDecl")
		if err != nil {
			return nil, err
		}
		if _, err := p.expect(Colon, "P13 ServiceDecl"); err != nil {
			return nil, err
		}
		typ, err := p.readType(false)
		if err != nil {
			return nil, err
		}
		span := p.span(start)
		if public {
			span.Start = pubTok.Span.Start
		}
		decl := &ServiceDecl{Span: span, Public: public, Name: name.Text, Type: typ}
		if p.token().Kind == Default {
			p.pos++
			defaultName, defaultErr := p.expect(LowerName, "P13 ServiceDecl")
			if defaultErr != nil {
				return nil, defaultErr
			}
			decl.Default = defaultName.Text
		}
		return decl, nil
	case Type:
		return p.readTypeDecl(public, pubTok)
	case Alias:
		return p.readAliasDecl(public, pubTok)
	case Error:
		p.pos++
		name, err := p.expect(UpperName, "P16 ErrorDecl")
		if err != nil {
			return nil, err
		}
		fields, err := p.readTypeFields()
		if err != nil {
			return nil, err
		}
		span := p.span(start)
		if public {
			span.Start = pubTok.Span.Start
		}
		return &ErrorDecl{Span: span, Public: public, Name: name.Text, Fields: fields}, nil
	case Main:
		if public {
			return nil, p.fail("P17b MainDecl", "main cannot be marked pub")
		}
		return p.readValueDecl(false, pubTok)
	case LowerName:
		if p.startsAssumedSignature() {
			p.pos++
			return p.readAssumedSignature(public, pubTok)
		}
		if isKeywordHead(start, testKeyword, p.peek(1)) {
			if public {
				return nil, p.fail("P17e TestDecl", "test cannot be marked pub")
			}
			return p.readTestDecl()
		}
		if isKeywordHead(start, rejectsKeyword, p.peek(1)) {
			if public {
				return nil, p.fail("P17f RejectsDecl", "rejects cannot be marked pub")
			}
			return p.readRejectsDecl()
		}
		if p.peek(1).Kind == Bind {
			if public {
				return nil, p.fail("P17i BuildStepDecl", "a build step cannot be marked pub")
			}
			return p.readBuildStepDecl()
		}
		return p.readValueDecl(public, pubTok)
	case Let:
		return p.readRecDecl(public, pubTok)
	}
	if public {
		return nil, p.fail("P12 Decl", "pub must precede a service, type, error, signature, value, let rec, let bounded or let stacksafe declaration")
	}
	return nil, p.fail("P12 Decl", "start an import, service, type, error, signature, main, value, let rec, let bounded or let stacksafe declaration")
}

// isKeywordHead reports whether a LowerName token starts a declaration spelled
// by keyword and followed by a StringLit (P17e, P17f). The word is read by its
// spelling and the StringLit after it: a ValueDecl or TypeSig needs `=` or `:`
// there, so `test "name"` cannot be a value named test.
func isKeywordHead(word Token, keyword string, next Token) bool {
	return word.Text == keyword && next.Kind == StringLit
}

// P17i BuildStepDecl. It is the do block's bind step at the top of a module.
func (p *parser) readBuildStepDecl() (Decl, *Diagnostic) {
	name := p.take()
	p.pos++
	body, err := p.readExpr()
	if err != nil {
		return nil, err
	}
	return &BuildStepDecl{Span: p.span(name), Name: name.Text, NameSpan: name.Span, Body: body}, nil
}

// P17f RejectsDecl. The diagnostic string is read the way P17e reads its name, and
// the body is an Expr between braces.
func (p *parser) readRejectsDecl() (Decl, *Diagnostic) {
	start := p.take()
	diagnostic, err := p.expect(StringLit, "P17f RejectsDecl")
	if err != nil {
		return nil, err
	}
	if _, err := p.expect(LBrace, "P17f RejectsDecl"); err != nil {
		return nil, err
	}
	body, err := p.readExpr()
	if err != nil {
		return nil, err
	}
	if _, err := p.expect(RBrace, "P17f RejectsDecl"); err != nil {
		return nil, err
	}
	return &RejectsDecl{Span: p.span(start), Diagnostic: escapes.Replace(diagnostic.Text[1 : len(diagnostic.Text)-1]), Body: body}, nil
}

// P17e TestDecl. The name is read the way P19b reads its path.
func (p *parser) readTestDecl() (Decl, *Diagnostic) {
	start := p.take()
	name, err := p.expect(StringLit, "P17e TestDecl")
	if err != nil {
		return nil, err
	}
	if _, err := p.expect(Assign, "P17e TestDecl"); err != nil {
		return nil, err
	}
	body, err := p.readExpr()
	if err != nil {
		return nil, err
	}
	return &TestDecl{Span: p.span(start), Name: escapes.Replace(name.Text[1 : len(name.Text)-1]), Body: body}, nil
}

// P19b ImportDecl.
func (p *parser) readImportDecl() (Decl, *Diagnostic) {
	start := p.take()
	pathTok, err := p.expect(StringLit, "P19b ImportDecl")
	if err != nil {
		return nil, err
	}
	decl := &ImportDecl{Path: escapes.Replace(pathTok.Text[1 : len(pathTok.Text)-1])}
	// `as` on the path's line names a namespace; on a later line it is the name of
	// the next declaration, so an import without braces stays one line.
	if as := p.token(); as.Kind == LowerName && as.Text == aliasKeyword && as.Span.Start.Line == pathTok.Span.Start.Line {
		namespace, err := p.readNamespace()
		if err != nil {
			return nil, err
		}
		decl.Namespace, decl.NamespaceSpan = namespace.Text, namespace.Span
	} else if p.token().Kind == LBrace {
		if decl.Names, err = p.readImportNames(); err != nil {
			return nil, err
		}
		decl.Braced = true
	}
	decl.Span = p.span(start)
	return decl, nil
}

// readNamespace reads P19p Namespace, `as` and a capital name.
func (p *parser) readNamespace() (Token, *Diagnostic) {
	p.pos++
	if p.token().Kind != UpperName {
		return Token{}, p.fail("P19b ImportDecl", "name the namespace with a capital name, as import \"path\" as Name")
	}
	if err := p.refuseSelf(p.token()); err != nil {
		return Token{}, err
	}
	return p.take(), nil
}

// readImportNames reads P19o ImportNames, a brace list.
func (p *parser) readImportNames() ([]ImportedName, *Diagnostic) {
	p.pos++
	return readItems(p, RBrace, "P19b ImportDecl", p.readImportName)
}

// importedNamespaces reads the namespaces of a file's P19b imports from its tokens,
// before the main pass, so a use that comes before its import reads the same.
func importedNamespaces(tokens []Token) map[string]bool {
	namespaces := map[string]bool{}
	for i := 0; i+3 < len(tokens); i++ {
		as := tokens[i+2]
		if tokens[i].Kind == Import && tokens[i+1].Kind == StringLit && as.Kind == LowerName && as.Text == aliasKeyword &&
			as.Span.Start.Line == tokens[i+1].Span.Start.Line && tokens[i+3].Kind == UpperName {
			namespaces[tokens[i+3].Text] = true
		}
	}
	return namespaces
}

// qualify reads the member after a namespace, P2a QualifiedName: `Time.Zone` or
// `Time.inZone`. head is the UpperName already taken. An upper-case member always
// qualifies, because no other form puts an UpperName after a dot. A lower-case
// member qualifies only when values is set and head is a namespace this file
// imports; otherwise the dot is the field access of P43, as in `String.length`,
// which the caller reads. The result is one token whose text keeps the dot, so a
// table keyed by name holds the qualified name as one key, which no bare name can
// equal.
func (p *parser) qualify(head Token, values bool) Token {
	if head.Kind != UpperName || p.token().Kind != Dot {
		return head
	}
	member := p.peek(1)
	if member.Kind != UpperName && !(values && member.Kind == LowerName && p.namespaces[head.Text]) {
		return head
	}
	p.pos += 2
	return Token{Kind: member.Kind, Text: head.Text + "." + member.Text, Span: Span{Start: head.Span.Start, End: member.Span.End}}
}

func (p *parser) readImportName() (ImportedName, *Diagnostic) {
	tok := p.token()
	switch tok.Kind {
	case LowerName, UpperName:
		if err := p.refuseSelf(tok); err != nil {
			return ImportedName{}, err
		}
		p.pos++
		return ImportedName{Span: tok.Span, Text: tok.Text, Kind: tok.Kind}, nil
	}
	return ImportedName{}, p.fail("P19c ImportName", "use a LowerName or UpperName here")
}

// The words P19d, P19h and P19j read. They are LowerName tokens the position
// recognises rather than reserved words, because nothing else in the grammar can
// stand where they stand: `foreign` follows `import` and nothing else, a host
// name follows `foreign`, `global` follows the host, and a member marker is
// followed by the member's own name. A program may still name a value `global`;
// that name is read as a name wherever a name is expected, and as the keyword
// only in this one place.
// testKeyword is the word P17e reads. It is a LowerName token, so a program may
// still name a value `test`; the StringLit after it selects the declaration.
const testKeyword = "test"

// rejectsKeyword is the word P17f reads, read the same way as testKeyword.
const rejectsKeyword = "rejects"

// deriveKeyword is the word P14j reads. It is a LowerName everywhere else, and a `(`
// after it is what makes it a clause, so no declaration that begins `derive (` is lost.
const deriveKeyword = "derive"

// opaqueKeyword is the word P14 reads before `type`. It is a LowerName everywhere else, and a
// `type` after it is what makes it a modifier, so a value may still be named `opaque`.
const opaqueKeyword = "opaque"

// factKeyword is the word P14m reads before a fact name. A name and a `(` after it are what make
// it a declaration, so a value may still be named `fact`.
const factKeyword = "fact"

// assumeKeyword is the word P17h and P19l read before a signature. A name and a `:` after it
// are what make it a modifier, so a value may still be named `assume`, and `assume(value, P)`
// stays a call the checker reads (design.md#assume).
const assumeKeyword = "assume"

// pureKeyword is the word P19q and P19n read before a foreign or runtime member. A `:` after
// it makes it the name of a member, as for assume.
const pureKeyword = "pure"

// JSHost is the only foreign host a declaration can name; a runtime block is the
// compiler's own and is always bound on it.
const JSHost = "js"

const (
	foreignKeyword  = "foreign"
	runtimeKeyword  = "runtime"
	globalKeyword   = "global"
	methodKeyword   = "method"
	propertyKeyword = "property"
	aliasKeyword    = "as"
)

// P19d. The host says which foreign world the members come from, and the checker
// decides whether that world is one this compiler knows: which hosts exist is a
// question about the world, not about the shape of a declaration, so the parser
// reads the name and stops there. The target names a package, so it is not
// resolved against the filesystem the way P19b's is, and `global` says the
// members are read from the global object instead of from a package. Public marks
// the block for export the way it marks any other declaration
// (design.md#foreign-export).
func (p *parser) readForeignDecl(public bool, pubTok Token) (Decl, *Diagnostic) {
	start := p.take() // import
	p.pos++           // foreign, checked by the caller
	host, err := p.expect(LowerName, "P19e ForeignHost")
	if err != nil {
		return nil, err
	}
	decl := &ForeignDecl{Public: public, Host: host.Text, HostSpan: host.Span}
	switch target := p.token(); target.Kind {
	case StringLit:
		p.pos++
		decl.Path = escapes.Replace(target.Text[1 : len(target.Text)-1])
	case LowerName:
		if target.Text != globalKeyword {
			return nil, p.fail("P19f ForeignTarget", "name the package as a string, or write global")
		}
		p.pos++
		decl.Global = true
	default:
		return nil, p.fail("P19f ForeignTarget", "name the package as a string, or write global")
	}
	if _, err := p.expect(LBrace, "P19d ForeignDecl"); err != nil {
		return nil, err
	}
	members, err := readItems(p, RBrace, "P19d ForeignDecl", func() (ForeignMember, *Diagnostic) { return p.readForeignMember(false) })
	if err != nil {
		return nil, err
	}
	decl.Members = members
	decl.Span = p.span(start)
	if public {
		decl.Span.Start = pubTok.Span.Start
	}
	return decl, nil
}

// P19m. A runtime block binds exports of the compiler's own runtime
// (design.md#runtime-block). The host is the runtime's, so the block names no host
// and no target. Its members are functions, values and opaque types, and none takes
// a marker: what a member returns is already a runtime value, so no marker has
// anything to say. The checker decides whose module may write one.
func (p *parser) readRuntimeDecl(public bool, pubTok Token) (Decl, *Diagnostic) {
	start := p.take() // import
	p.pos++           // runtime, checked by the caller
	if _, err := p.expect(LBrace, "P19m RuntimeDecl"); err != nil {
		return nil, err
	}
	members, err := readItems(p, RBrace, "P19m RuntimeDecl", func() (ForeignMember, *Diagnostic) { return p.readForeignMember(true) })
	if err != nil {
		return nil, err
	}
	decl := &ForeignDecl{Public: public, Runtime: true, Host: JSHost, Members: members, Span: p.span(start)}
	if public {
		decl.Span.Start = pubTok.Span.Start
	}
	return decl, nil
}

// P19g. One member signature is one scope for type variables, exactly as one
// declaration is: two members may each write `a` and mean unrelated types, so the
// scope advances per member rather than per block. A runtime member takes no
// marker and no assume; it may be marked pure.
func (p *parser) readForeignMember(runtime bool) (ForeignMember, *Diagnostic) {
	p.scope++
	start := p.token()
	if start.Kind == Type {
		return p.readForeignTypeMember()
	}
	// P19q and P19n: `pure` before a member says it reaches no host. A member may still be
	// named pure: `pure :` has no name after it.
	pure := start.Text == pureKeyword && start.Kind == LowerName && p.peek(1).Kind != Colon
	if pure {
		p.pos++
	}
	// P19l: `assume` before a member states the facts of its result without proof. A member
	// may still be named assume: `assume :` has no name after it.
	assumed := p.token().Text == assumeKeyword && p.peek(1).Kind != Colon
	if assumed {
		p.pos++
	}
	kind := p.foreignValueKind()
	if kind != ForeignValue {
		p.pos++
	}
	if runtime {
		if kind != ForeignValue || assumed {
			return ForeignMember{}, p.fail("P19n RuntimeMember", "a runtime member is a function or a type with no marker other than pure and no assume")
		}
	}
	name := p.token()
	if name.Kind != LowerName && name.Kind != UpperName {
		return ForeignMember{}, p.fail("P19h ForeignValueMember", "use a name here")
	}
	p.pos++
	if _, err := p.expect(Colon, "P19h ForeignValueMember"); err != nil {
		return ForeignMember{}, err
	}
	typ, err := p.readType(false)
	if err != nil {
		return ForeignMember{}, err
	}
	member := ForeignMember{Kind: kind, Name: name.Text, Type: typ}
	if p.token().Kind == LowerName && p.token().Text == aliasKeyword {
		p.pos++
		alias, err := p.expect(StringLit, "P19j ForeignAlias")
		if err != nil {
			return ForeignMember{}, err
		}
		member.JSName = escapes.Replace(alias.Text[1 : len(alias.Text)-1])
	}
	member.Assume = assumed
	member.Pure = pure
	member.Span = p.span(start)
	return member, nil
}

// P19g's first alternative. A foreign type names something the host owns. It
// declares parameters and no constructor, so it states a type's arity and nothing
// about its shape, and a program cannot construct a value of it.
func (p *parser) readForeignTypeMember() (ForeignMember, *Diagnostic) {
	start := p.take() // type
	name, err := p.expect(UpperName, "P19g ForeignMember")
	if err != nil {
		return ForeignMember{}, err
	}
	params, err := p.readTypeParams()
	if err != nil {
		return ForeignMember{}, err
	}
	return ForeignMember{Span: p.span(start), Kind: ForeignType, Name: name.Text, Params: params}, nil
}

// P19i. The marker is consumed here or it is the member's own name, which is what
// keeps `method : int` a marker with nothing after it rather than a member named
// method: a marker is always followed by a name.
func (p *parser) foreignValueKind() ForeignKind {
	token := p.token()
	if token.Kind == Default {
		return ForeignDefault
	}
	if token.Kind != LowerName {
		return ForeignValue
	}
	switch token.Text {
	case methodKeyword:
		return ForeignMethod
	case propertyKeyword:
		return ForeignProperty
	}
	return ForeignValue
}

// startsAssumedSignature reports whether the next tokens are `assume name :`.
func (p *parser) startsAssumedSignature() bool {
	word, name, colon := p.token(), p.peek(1), p.peek(2)
	return word.Text == assumeKeyword && name.Kind == LowerName && colon.Kind == Colon
}

// P17h AssumedSignature. `assume name : Type` is a signature whose result facts the module
// states without proof; the binding follows as an ordinary value declaration.
func (p *parser) readAssumedSignature(public bool, pubTok Token) (Decl, *Diagnostic) {
	decl, err := p.readValueDecl(public, pubTok)
	if err != nil {
		return nil, err
	}
	signature, ok := decl.(*TypeSig)
	if !ok {
		return nil, p.fail("P17h AssumedSignature", "assume stands before a signature, `assume name : Type`, and the value follows on its own line")
	}
	signature.Assume = true
	return signature, nil
}

// P17 and P17b: a name, an optional annotation, an equals sign and a body. The
// annotation goes through readAnnotation, which P17c shares too, because one
// binding's annotation is one concept that three productions spell.
func (p *parser) readValueDecl(public bool, pubTok Token) (Decl, *Diagnostic) {
	start := p.take()
	typ, constraints, written, err := p.readAnnotation(start)
	if err != nil {
		return nil, err
	}
	if written && p.token().Kind != Assign && start.Kind == LowerName {
		p.recordAnnotation(start, false)
		span := p.span(start)
		if public {
			span.Start = pubTok.Span.Start
		}
		return &TypeSig{Span: span, Public: public, Name: start.Text, Type: typ, Constraints: constraints}, nil
	}
	production := "P17 ValueDecl"
	if start.Kind == Main {
		production = "P17b MainDecl"
	}
	if _, err := p.expect(Assign, production); err != nil {
		return nil, err
	}
	body, err := p.readExpr()
	if err != nil {
		return nil, err
	}
	if written {
		p.recordAnnotation(start, true)
	}
	span := p.span(start)
	if public {
		span.Start = pubTok.Span.Start
	}
	if start.Kind == Main {
		if !written {
			typ = p.fresh()
		}
		return &MainDecl{Span: span, Type: typ, Constraints: constraints, Body: body}, nil
	}
	return &ValueDecl{Span: span, Public: public, Name: start.Text, Type: typ, Constraints: constraints, Body: body}, nil
}

// P17c, P17d and P17g. `let` and its second word are two reserved words rather than one
// token, so a file that writes one without the other is rejected at a known place
// instead of becoming a dialect. `main` is not a LowerName here: the reserved-word
// exception belongs to P17b's head and to nothing else.
//
// The three productions are one function, because they are one declaration: the
// promise is a flag the checker reads, not a different shape.
//
// The body cannot contain a declaration, so this adds no path to the depth
// guard and cannot be nested by a program.
func (p *parser) readRecDecl(public bool, pubTok Token) (Decl, *Diagnostic) {
	start := p.take()
	production := "P17c RecDecl"
	promise := PromiseNone
	switch {
	case p.match(Rec):
	case p.match(Bounded):
		production = "P17d BoundedDecl"
		promise = PromiseBounded
	case p.match(Stacksafe):
		production = "P17g StackSafeDecl"
		promise = PromiseStacksafe
	default:
		return nil, p.fail(production, "write `rec`, `bounded` or `stacksafe` after `let`")
	}
	name, err := p.expect(LowerName, production)
	if err != nil {
		return nil, err
	}
	typ, constraints, written, err := p.readAnnotation(name)
	if err != nil {
		return nil, err
	}
	if _, err := p.expect(Assign, production); err != nil {
		return nil, err
	}
	body, err := p.readExpr()
	if err != nil {
		return nil, err
	}
	if written {
		p.recordAnnotation(name, true)
	}
	span := p.span(start)
	if public {
		span.Start = pubTok.Span.Start
	}
	if !written {
		typ = nil
	}
	return &RecDecl{Span: span, Public: public, Promise: promise, Name: name.Text, Type: typ, Constraints: constraints, Body: body}, nil
}

// P14b ProtocolDecl and P14c ImplementDecl retain declarations as syntax. Their
// names, arities, coherence and method types remain checker questions.
func (p *parser) readProtocolDecl(public bool, pubTok Token) (Decl, *Diagnostic) {
	start := p.take()
	name, err := p.expect(UpperName, "P14b ProtocolDecl")
	if err != nil {
		return nil, err
	}
	if p.token().Kind != Less {
		return nil, p.fail("P14b ProtocolDecl", "protocol parameters must be written here")
	}
	params, err := p.readTypeParams()
	if err != nil {
		return nil, err
	}
	var fundeps []FunctionalDependency
	for p.match(Pipe) {
		start := p.token()
		left, err := p.readFundepParameters()
		if err != nil {
			return nil, err
		}
		if _, err := p.expect(Arrow, "P14l Fundep"); err != nil {
			return nil, err
		}
		right, err := p.readFundepParameters()
		if err != nil {
			return nil, err
		}
		fundeps = append(fundeps, FunctionalDependency{Span: p.span(start), Determining: left, Determined: right})
	}
	var requires []ProtocolConstraint
	if p.match(Requires) {
		for {
			constraint, err := p.readProtocolConstraint()
			if err != nil {
				return nil, err
			}
			requires = append(requires, constraint)
			if !p.match(Comma) {
				break
			}
		}
	}
	methods, facts, err := p.readProtocolMethods()
	if err != nil {
		return nil, err
	}
	span := p.span(start)
	if public {
		span.Start = pubTok.Span.Start
	}
	paramVars := make([]types.Var, len(params))
	for i, param := range params {
		paramVars[i] = p.annotationVar(param.Name)
	}
	return &ProtocolDecl{Span: span, Public: public, Name: name.Text, Params: paramVars, Fundeps: fundeps, Requires: requires, Methods: methods, Facts: facts}, nil
}

func (p *parser) readFundepParameters() ([]string, *Diagnostic) {
	var names []string
	for {
		name, err := p.expect(LowerName, "P14l Fundep")
		if err != nil {
			return nil, err
		}
		names = append(names, p.annotationVar(name.Text).Name)
		if !p.match(Comma) {
			return names, nil
		}
	}
}

// protocolMember is one entry of a protocol body: a method or a fact.
type protocolMember struct {
	method ProtocolMethod
	fact   *ProtocolFact
}

func (p *parser) readProtocolMethods() ([]ProtocolMethod, []ProtocolFact, *Diagnostic) {
	if _, err := p.expect(LBrace, "P14g ProtocolMethods"); err != nil {
		return nil, nil, err
	}
	members, err := readItems(p, RBrace, "P14g ProtocolMethods", p.readProtocolMember)
	if err != nil {
		return nil, nil, err
	}
	var methods []ProtocolMethod
	var facts []ProtocolFact
	for _, member := range members {
		if member.fact != nil {
			facts = append(facts, *member.fact)
		} else {
			methods = append(methods, member.method)
		}
	}
	return methods, facts, nil
}

// readProtocolMember reads a method, or a fact when `fact` is followed by a name: a
// method may still be called `fact`.
func (p *parser) readProtocolMember() (protocolMember, *Diagnostic) {
	if token := p.token(); token.Kind == LowerName && token.Text == factKeyword && p.peek(1).Kind == LowerName {
		fact, err := p.readProtocolFact()
		return protocolMember{fact: &fact}, err
	}
	method, err := p.readProtocolMethod()
	return protocolMember{method: method}, err
}

// readProtocolFact reads P14n: `fact divisible(x: a, y: b)`.
func (p *parser) readProtocolFact() (ProtocolFact, *Diagnostic) {
	start := p.take()
	name, err := p.expect(LowerName, "P14n ProtocolFact")
	if err != nil {
		return ProtocolFact{}, err
	}
	if _, err := p.expect(LParen, "P14n ProtocolFact"); err != nil {
		return ProtocolFact{}, err
	}
	fact := ProtocolFact{Name: name.Text}
	for p.token().Kind != RParen {
		parameter, err := p.expect(LowerName, "P14n ProtocolFact")
		if err != nil {
			return ProtocolFact{}, err
		}
		if _, err := p.expect(Colon, "P14n ProtocolFact"); err != nil {
			return ProtocolFact{}, err
		}
		typ, err := p.readType(false)
		if err != nil {
			return ProtocolFact{}, err
		}
		fact.Params = append(fact.Params, parameter.Text)
		fact.Types = append(fact.Types, typ)
		if !p.match(Comma) {
			break
		}
	}
	if _, err := p.expect(RParen, "P14n ProtocolFact"); err != nil {
		return ProtocolFact{}, err
	}
	fact.Span = p.span(start)
	return fact, nil
}

func (p *parser) readProtocolMethod() (ProtocolMethod, *Diagnostic) {
	name, err := p.expect(LowerName, "P14h ProtocolMethod")
	if err != nil {
		return ProtocolMethod{}, err
	}
	typ, constraints, written, err := p.readAnnotation(name)
	if err != nil {
		return ProtocolMethod{}, err
	}
	if !written {
		return ProtocolMethod{}, p.fail("P14h ProtocolMethod", "use : here")
	}
	return ProtocolMethod{Span: p.span(name), Name: name.Text, Type: typ, Constraints: constraints}, nil
}

func (p *parser) readImplementDecl() (Decl, *Diagnostic) {
	start := p.take()
	constraint, err := p.readProtocolConstraint()
	if err != nil {
		return nil, err
	}
	var context []ProtocolConstraint
	for p.match(Comma) {
		context = append(context, constraint)
		constraint, err = p.readProtocolConstraint()
		if err != nil {
			return nil, err
		}
	}
	if p.match(FatArrow) {
		context = append(context, constraint)
		constraint, err = p.readProtocolConstraint()
		if err != nil {
			return nil, err
		}
	} else if len(context) > 0 {
		return nil, p.fail("P14c ImplementDecl", "use => after implementation context")
	}
	methods, facts, err := p.readImplementMethods()
	if err != nil {
		return nil, err
	}
	return &ImplementDecl{Span: p.span(start), Context: context, Protocol: constraint.Protocol, Args: constraint.Args, Methods: methods, Facts: facts}, nil
}

// implementMember is one entry of an implementation body: a method or a fact.
type implementMember struct {
	method ImplementationMethod
	fact   *ImplementationFact
}

func (p *parser) readImplementMethods() ([]ImplementationMethod, []ImplementationFact, *Diagnostic) {
	if _, err := p.expect(LBrace, "P14c ImplementDecl"); err != nil {
		return nil, nil, err
	}
	members, err := readItems(p, RBrace, "P14c ImplementDecl", p.readImplementMember)
	if err != nil {
		return nil, nil, err
	}
	var methods []ImplementationMethod
	var facts []ImplementationFact
	for _, member := range members {
		if member.fact != nil {
			facts = append(facts, *member.fact)
		} else {
			methods = append(methods, member.method)
		}
	}
	return methods, facts, nil
}

// readImplementMember reads a method, or a fact when `fact` is followed by a name: a
// method may still be called `fact`.
func (p *parser) readImplementMember() (implementMember, *Diagnostic) {
	if token := p.token(); token.Kind == LowerName && token.Text == factKeyword && p.peek(1).Kind == LowerName {
		fact, err := p.readImplementationFact()
		return implementMember{fact: &fact}, err
	}
	method, err := p.readImplementMethod()
	return implementMember{method: method}, err
}

// readImplementationFact reads P14o: `fact divisible(x, y) = y != 0`.
func (p *parser) readImplementationFact() (ImplementationFact, *Diagnostic) {
	start := p.take()
	name, err := p.expect(LowerName, "P14o ImplementFact")
	if err != nil {
		return ImplementationFact{}, err
	}
	params, err := p.readPredicateParams()
	if err != nil {
		return ImplementationFact{}, err
	}
	if _, err := p.expect(Assign, "P14o ImplementFact"); err != nil {
		return ImplementationFact{}, err
	}
	body, err := p.readPredicateBody("P14o ImplementFact", "a fact body must be a predicate")
	if err != nil {
		return ImplementationFact{}, err
	}
	return ImplementationFact{Span: p.span(start), Name: name.Text, Params: params, Body: body}, nil
}

func (p *parser) readImplementMethod() (ImplementationMethod, *Diagnostic) {
	name, err := p.expect(LowerName, "P14f ImplementMethod")
	if err != nil {
		return ImplementationMethod{}, err
	}
	if _, err = p.expect(Assign, "P14f ImplementMethod"); err != nil {
		return ImplementationMethod{}, err
	}
	body, err := p.readExpr()
	if err != nil {
		return ImplementationMethod{}, err
	}
	return ImplementationMethod{Span: p.span(name), Name: name.Text, Body: body}, nil
}

func (p *parser) readProtocolConstraint() (ProtocolConstraint, *Diagnostic) {
	start := p.token()
	name, err := p.expect(UpperName, "P14d ProtocolConstraint")
	if err != nil {
		return ProtocolConstraint{}, err
	}
	name = p.qualify(name, false)
	if _, err = p.expect(Less, "P14d ProtocolConstraint"); err != nil {
		return ProtocolConstraint{}, err
	}
	args, err := p.readTypeArguments(types.Con{})
	if err != nil {
		return ProtocolConstraint{}, err
	}
	return ProtocolConstraint{Span: p.span(start), Protocol: name.Text, Args: args}, nil
}

// A leading constraint is distinguished by the token after its closing
// parenthesis (or type application), preserving one-member parentheses as type
// grouping everywhere else, including `(Foldable<f>) -> ...`.
func (p *parser) readConstrainedType() ([]ProtocolConstraint, types.Type, *Diagnostic) {
	mark := p.mark()
	var constraints []ProtocolConstraint
	if p.match(LParen) {
		for {
			constraint, err := p.readProtocolConstraint()
			if err != nil {
				p.restore(mark)
				break
			}
			constraints = append(constraints, constraint)
			if !p.match(Comma) {
				break
			}
		}
		if len(constraints) > 0 && p.match(RParen) && p.match(FatArrow) {
			typ, err := p.readType(false)
			return constraints, typ, err
		}
		p.restore(mark)
	} else if p.token().Kind == UpperName && (p.peek(1).Kind == Less || p.peek(1).Kind == Dot && p.peek(2).Kind == UpperName && p.peek(3).Kind == Less) {
		constraint, err := p.readProtocolConstraint()
		if err == nil && p.match(FatArrow) {
			typ, err := p.readType(false)
			return []ProtocolConstraint{constraint}, typ, err
		}
		p.restore(mark)
	}
	typ, err := p.readType(false)
	return nil, typ, err
}

// The optional annotation of a binding. Its type is nil when absent; the
// checker creates the inferred variable. The second result says whether a type
// was written at all.
func (p *parser) readAnnotation(name Token) (types.Type, []ProtocolConstraint, bool, *Diagnostic) {
	if !p.match(Colon) {
		return nil, nil, false, nil
	}
	constraints, typ, err := p.readConstrainedType()
	if err != nil {
		return nil, nil, false, err
	}
	return typ, constraints, true, nil
}

// recordAnnotation notes that a name's type was written. A standalone signature
// and the unannotated binding it checks are not two writes of one name; two
// writes are, and only checkAnnotations knows which of the two this is.
func (p *parser) recordAnnotation(name Token, inline bool) {
	p.annotations = append(p.annotations, annotation{name: name.Text, token: name, inline: inline})
}

// declaredConstructors reads every P14 head in the token stream before any
// declaration is parsed, so that an applied type name can be resolved to the
// constructor its declaration states (design.md#type-parameters). A P19g foreign type head is read too:
// it states parameters and no constructor, and an application of its name has to
// agree with them.
//
// This pass is over TOKENS, so it is safe from the two things that imitate a
// declaration in source: a comment produces no tokens at all, and a string
// literal is one StringLit token. Neither can appear here as the `type` or `alias`
// keyword.
//
// It is deliberately strict. A head it cannot read completely contributes
// nothing, and the main pass reports the real error; a half-registered
// constructor would put a wrong arity into every use of the name.
func declaredConstructors(tokens []Token) map[string][]types.Param {
	declared := map[string][]types.Param{}
	for i := 0; i < len(tokens); i++ {
		head := tokens[i].Kind == Type || tokens[i].Kind == Alias
		if !head || i+2 >= len(tokens) || tokens[i+1].Kind != UpperName {
			continue
		}
		name, params, next := tokens[i+1].Text, []types.Param(nil), i+2
		switch tokens[next].Kind {
		case Assign:
		case Less:
			closed := next + 1
			for closed < len(tokens) && tokens[closed].Kind != Greater && tokens[closed].Kind != GreaterEqual {
				closed++
			}
			// A parameter list holds only names, so counting them is enough; the
			// main pass is what reports a name in the list that is not one.
			for j := next + 1; j < closed; j++ {
				if tokens[j].Kind == LowerName {
					params = append(params, types.Param{Name: tokens[j].Text})
				}
			}
			next = closed
		case Comma, RBrace:
			declared[name] = params
			i = next
			continue
		default:
			continue
		}
		// A closing `>=` is the angle and the equals sign of the declaration.
		closer := next < len(tokens) && tokens[next].Kind == GreaterEqual
		if !closer && next < len(tokens) && tokens[next].Kind == Greater {
			next++
		}
		switch {
		case closer, next < len(tokens) && tokens[next].Kind == Assign:
			declared[name] = params
		case next < len(tokens) && (tokens[next].Kind == Comma || tokens[next].Kind == RBrace):
			// A foreign type head with a parameter list. A P14 head is followed by
			// `=`, so a comma or the block's closing brace here is a member list.
			declared[name] = params
		}
		i = next
	}
	return declared
}

// P14: `opaque type` is a type declaration whose constructors only the declaring
// module may use. It takes a record or a constructor list; a refined type has no
// constructor to hide.
func (p *parser) readOpaqueTypeDecl(public bool, pubTok Token) (Decl, *Diagnostic) {
	opaqueTok := p.take()
	decl, err := p.readTypeDecl(public, pubTok)
	if err != nil {
		return nil, err
	}
	declared, ok := decl.(*TypeDecl)
	if !ok {
		return nil, p.fail("P14 TypeDecl", "opaque applies to a record or a constructor list, not a refined type")
	}
	declared.Opaque = true
	if !public {
		declared.Span.Start = opaqueTok.Span.Start
	}
	return declared, nil
}

// P14 and P14a. The parameter list is read before the constructors because a
// constructor field may use a parameter, and a parameter is an ordinary P27 name
// once it is bound to the declaration rather than to the checker.
func (p *parser) readTypeDecl(public bool, pubTok Token) (Decl, *Diagnostic) {
	start := p.take()
	name, err := p.expect(UpperName, "P14 TypeDecl")
	if err != nil {
		return nil, err
	}
	params, err := p.readTypeParams()
	if err != nil {
		return nil, err
	}
	if _, err = p.expect(Assign, "P14 TypeDecl"); err != nil {
		return nil, err
	}
	// P14 offers a field list where a constructor list begins. A record type is
	// shorthand for the one-constructor type whose constructor takes the type's own
	// name, so the two forms reach the checker as one AST and only Record tells
	// them apart (design.md#distinct-record-types, design.md#type-and-constructor-share-a-name).
	// A braced base followed by `where` is RefinedDecl (P23a): the base is a
	// BracedType, not a nominal record declaration.
	if p.token().Kind == LBrace {
		fields, err := p.readTypeFields()
		if err != nil {
			return nil, err
		}
		if p.token().Kind == Where {
			p.pos++
			binder, err := p.expect(LowerName, "P23a RefinedDecl")
			if err != nil {
				return nil, err
			}
			if _, err := p.expect(Arrow, "P23a RefinedDecl"); err != nil {
				return nil, err
			}
			predicate, err := p.readExpr()
			if err != nil {
				return nil, err
			}
			span := p.span(start)
			if public {
				span.Start = pubTok.Span.Start
			}
			return &RefinedDecl{Span: span, Public: public, Name: name.Text, Params: params, Base: recordTypeFromFields(fields), Binder: binder.Text, Predicate: predicate}, nil
		}
		declared := &TypeDecl{Public: public, Name: name.Text, Params: params, Constructors: []Constructor{{Span: name.Span, Name: name.Text, Fields: fields}}}
		if err := p.readDerives(declared); err != nil {
			return nil, err
		}
		declared.Span = p.span(start)
		if public {
			declared.Span.Start = pubTok.Span.Start
		}
		return declared, nil
	}
	if p.token().Kind != Pipe && !(p.token().Kind == UpperName && p.peek(1).Kind != Where && p.peek(1).Kind != Less) {
		// A refined type declaration: `type Port = int where p -> p >= 0`. The
		// base is a simple type read here, and the binder and predicate follow
		// the `where`; this is the only place `where` stands (P14, P23a). A bare
		// `type Port = int` names no constructors and no refinement, so it is
		// not a declaration.
		if startsSimpleType(p.token().Kind) {
			base, err := p.readSimpleType(false)
			if err != nil {
				return nil, err
			}
			if p.token().Kind != Where {
				return nil, p.fail("P14 TypeDecl", "a type declaration is a record, a constructor list, or a refined type")
			}
			p.pos++
			binder, err := p.expect(LowerName, "P23a RefinedDecl")
			if err != nil {
				return nil, err
			}
			if _, err := p.expect(Arrow, "P23a RefinedDecl"); err != nil {
				return nil, err
			}
			predicate, err := p.readExpr()
			if err != nil {
				return nil, err
			}
			span := p.span(start)
			if public {
				span.Start = pubTok.Span.Start
			}
			return &RefinedDecl{Span: span, Public: public, Name: name.Text, Params: params, Base: base, Binder: binder.Text, Predicate: predicate}, nil
		}
		return nil, p.fail("P14 TypeDecl", "a type declaration is a record, a constructor list, or a refined type")
	}
	// A constructor list may omit its first pipe whether that constructor is
	// fieldless or has named fields. An UpperName followed by `where` or `<` is a
	// refined type's nominal base (`type Port = int where ...`, `type W = Box<a>
	// where ...`); a constructor never takes type arguments and never follows
	// `where`, so those two lookahead tokens keep the refined base out.
	omittedPipe := p.token().Kind != Pipe
	if !omittedPipe {
		p.pos++
	}
	var constructors []Constructor
	for {
		ctor, err := p.expect(UpperName, "P15 Constructor")
		if err != nil {
			return nil, err
		}
		var fields []TypeField
		if p.token().Kind == LBrace {
			fields, err = p.readTypeFields()
			if err != nil {
				return nil, err
			}
		}
		constructors = append(constructors, Constructor{Span: p.span(ctor), Name: ctor.Text, Fields: fields})
		if !p.match(Pipe) {
			break
		}
	}
	if omittedPipe && p.token().Kind == Where {
		return nil, p.fail("P14 TypeDecl", "a refinement needs a simple base type, not a constructor with fields")
	}
	declared := &TypeDecl{Public: public, Name: name.Text, Params: params, Constructors: constructors}
	if err := p.readDerives(declared); err != nil {
		return nil, err
	}
	declared.Span = p.span(start)
	if public {
		declared.Span.Start = pubTok.Span.Start
	}
	return declared, nil
}

// readDerives reads the optional P14j clause after a type's constructors and sets
// declared.Derives to one implementation per protocol it names. Each has the
// head the declaration gives its own type, and a context that holds the protocol
// for every type parameter, so a derived implementation over `Box<a>` assumes
// Decode<a> for the fields that hold a. A clause with no `(` after `derive` is no
// clause: the next declaration may begin with a LowerName.
func (p *parser) readDerives(declared *TypeDecl) *Diagnostic {
	if p.token().Kind != LowerName || p.token().Text != deriveKeyword || p.peek(1).Kind != LParen {
		return nil
	}
	p.pos++
	if _, err := p.expect(LParen, "P14j DeriveClause"); err != nil {
		return err
	}
	var params []types.Type
	for _, param := range declared.Params {
		params = append(params, p.annotationVar(param.Name))
	}
	head := types.Apply{Con: types.NewCon(declared.Name, declared.Params...), Args: params}
	for {
		protocol, err := p.expect(UpperName, "P14j DeriveClause")
		if err != nil {
			return err
		}
		var context []ProtocolConstraint
		for _, param := range params {
			context = append(context, ProtocolConstraint{Span: p.span(protocol), Protocol: protocol.Text, Args: []types.Type{param}})
		}
		declared.Derives = append(declared.Derives, &ImplementDecl{Span: p.span(protocol), Context: context,
			Protocol: protocol.Text, Args: []types.Type{head}, DerivedFrom: declared})
		if !p.match(Comma) || p.token().Kind == RParen {
			break
		}
	}
	_, err := p.expect(RParen, "P14j DeriveClause")
	return err
}

// readAliasDecl reads P14i. `alias` names either a type (`alias Name<a> = Type`, an
// UpperName) or a predicate (`alias mayRead(user, path) = P`, a LowerName); the next
// token tells them apart. The target is a type or a predicate, so it may use the
// parameters the declaration binds before them.
func (p *parser) readAliasDecl(public bool, pubTok Token) (Decl, *Diagnostic) {
	start := p.take()
	if p.token().Kind == LowerName {
		return p.readPredicateAliasDecl(public, pubTok, start)
	}
	name, err := p.expect(UpperName, "P14i AliasDecl")
	if err != nil {
		return nil, err
	}
	params, err := p.readAliasParams()
	if err != nil {
		return nil, err
	}
	if _, err = p.expect(Assign, "P14i AliasDecl"); err != nil {
		return nil, err
	}
	target, err := p.readType(false)
	if err != nil {
		return nil, err
	}
	span := p.span(start)
	if public {
		span.Start = pubTok.Span.Start
	}
	return &AliasDecl{Span: span, Public: public, Name: name.Text, Params: params, Target: target}, nil
}

// readPredicateAliasDecl reads `alias mayRead(user, path) = P`. The parameters are
// the value names the predicate reads, and the body is a predicate expression.
func (p *parser) readPredicateAliasDecl(public bool, pubTok, start Token) (Decl, *Diagnostic) {
	name, err := p.expect(LowerName, "P14i PredicateAlias")
	if err != nil {
		return nil, err
	}
	params, err := p.readPredicateParams()
	if err != nil {
		return nil, err
	}
	if _, err = p.expect(Assign, "P14i PredicateAlias"); err != nil {
		return nil, err
	}
	predicate, err := p.readPredicateBody("P14i PredicateAlias", "an alias body must be a predicate")
	if err != nil {
		return nil, err
	}
	span := p.span(start)
	if public {
		span.Start = pubTok.Span.Start
	}
	return &PredicateAliasDecl{Span: span, Public: public, Name: name.Text, Params: params, Body: predicate}, nil
}

// readFactDecl reads P14m: `fact canSee(who, post) = P` or the bodiless `fact
// isOwnerOf(who, org)`.
func (p *parser) readFactDecl(public bool, pubTok Token) (Decl, *Diagnostic) {
	start := p.take()
	name, err := p.expect(LowerName, "P14m FactDecl")
	if err != nil {
		return nil, err
	}
	params, err := p.readPredicateParams()
	if err != nil {
		return nil, err
	}
	var body types.PredicateExpr
	if p.match(Assign) {
		if body, err = p.readPredicateBody("P14m FactDecl", "a fact body must be a predicate"); err != nil {
			return nil, err
		}
	}
	span := p.span(start)
	if public {
		span.Start = pubTok.Span.Start
	}
	return &FactDecl{Span: span, Public: public, Name: name.Text, Params: params, Body: body}, nil
}

// readPredicateBody reads the expression after `=` in an alias or fact and takes it as a
// predicate.
func (p *parser) readPredicateBody(production, message string) (types.PredicateExpr, *Diagnostic) {
	body, err := p.readExpr()
	if err != nil {
		return nil, err
	}
	predicate, ok := PredicateFromExpr(body)
	if !ok {
		if operator, found := p.tokenInSpan(DotDot, body.Info().Span); found {
			return nil, p.failAt(operator, production, message)
		}
		return nil, p.failIn(body, production, message)
	}
	return predicate, nil
}

// readPredicateParams reads `(user, path)` after a predicate alias name: a list of
// value parameter names the predicate reads.
func (p *parser) readPredicateParams() ([]string, *Diagnostic) {
	if _, err := p.expect(LParen, "P14i PredicateAlias"); err != nil {
		return nil, err
	}
	var params []string
	if p.token().Kind != RParen {
		for {
			name, err := p.expect(LowerName, "P14i PredicateAlias")
			if err != nil {
				return nil, err
			}
			params = append(params, name.Text)
			if p.match(Comma) {
				if p.token().Kind == RParen {
					break
				}
				continue
			}
			break
		}
	}
	if _, err := p.expect(RParen, "P14i PredicateAlias"); err != nil {
		return nil, err
	}
	return params, nil
}

// readTypeParams reads P14a. It returns an empty slice for a declaration that
// declares no parameters, which is the same thing: a constructor of no
// arguments.
func (p *parser) readTypeParams() ([]types.Param, *Diagnostic) {
	if !p.match(Less) {
		return nil, nil
	}
	var params []types.Param
	if p.closeAngle() {
		return params, nil
	}
	for {
		name, err := p.expect(LowerName, "P27 VarName")
		if err != nil {
			return nil, err
		}
		params = append(params, types.Param{Name: name.Text})
		if !p.match(Comma) || p.atAngle() {
			break
		}
	}
	if !p.closeAngle() {
		return nil, p.fail("P14a TypeParams", "use > here")
	}
	return params, nil
}

// readAliasParams reads P14p: the parameters of an alias. A parameter written
// `name: Type` is a value parameter (P14q): the alias's predicates name it, and a use
// writes a value in scope there (design.md#value-parameters). P14a stays the list for
// every other declaration, which has type parameters only.
func (p *parser) readAliasParams() ([]types.Param, *Diagnostic) {
	if !p.match(Less) {
		return nil, nil
	}
	var params []types.Param
	if p.closeAngle() {
		return params, nil
	}
	for {
		name, err := p.expect(LowerName, "P14q AliasParam")
		if err != nil {
			return nil, err
		}
		param := types.Param{Name: name.Text}
		if p.match(Colon) {
			if param.Value, err = p.readType(false); err != nil {
				return nil, err
			}
		}
		params = append(params, param)
		if !p.match(Comma) || p.atAngle() {
			break
		}
	}
	if !p.closeAngle() {
		return nil, p.fail("P14p AliasParams", "use > here")
	}
	return params, nil
}

func (p *parser) readTypeFields() ([]TypeField, *Diagnostic) {
	if _, err := p.expect(LBrace, "P18 BracedFields"); err != nil {
		return nil, err
	}
	return readItems(p, RBrace, "P18 BracedFields", p.readTypeField)
}

// recordTypeFromFields is the structural record a named refinement takes as its
// base when the declaration writes a braced field list before `where`. Field
// order matches readRecordType: the first written field is the outermost row
// member.
func recordTypeFromFields(fields []TypeField) types.Type {
	var tail types.Type = types.RowEmpty{}
	for i := len(fields) - 1; i >= 0; i-- {
		tail = types.Member(fields[i].Name, fields[i].Type, tail)
	}
	return types.Record(tail)
}

// A field label is not a binding. Reserved lower-case words can name fields,
// while puns still require a LowerName that can be bound or referenced.
func (p *parser) readFieldName(production string) (Token, *Diagnostic) {
	if isFieldName(p.token()) {
		return p.take(), nil
	}
	return Token{}, p.fail(production, "use a lower-case field name here")
}

func isFieldName(token Token) bool {
	if token.Kind == LowerName {
		return true
	}
	kind, reserved := vocabulary[token.Text]
	return reserved && kind == token.Kind && token.Text[0] >= 'a' && token.Text[0] <= 'z'
}

func (p *parser) readTypeField() (TypeField, *Diagnostic) {
	name, err := p.readFieldName("P19 Field")
	if err != nil {
		return TypeField{}, err
	}
	if _, err = p.expect(Colon, "P19 Field"); err != nil {
		return TypeField{}, err
	}
	typ, err := p.readType(false)
	if err != nil {
		return TypeField{}, err
	}
	return TypeField{Span: p.span(name), Name: name.Text, Type: typ}, nil
}

// readType implements P20's ordered choice, not an operator precedence table.
// LabelType wins first. ArrowType tries its SimpleType prefix next; without an
// arrow that already-read prefix is the SimpleType alternative, so nested type
// forms are not read twice. The right Type gives arrows their right association.
func (p *parser) readType(row bool) (types.Type, *Diagnostic) {
	return p.readTypeClause(row, true)
}

func (p *parser) readTypeClause(row, demand bool) (types.Type, *Diagnostic) {
	if err := p.enter("P20 Type"); err != nil {
		return nil, err
	}
	defer p.leave()
	if isFieldName(p.token()) && p.peek(1).Kind == Colon {
		label := p.take()
		p.pos++
		value, err := p.readType(false)
		if err != nil {
			return nil, err
		}
		return types.Record(types.Member(label.Text, value, types.RowEmpty{})), nil
	}
	if p.token().Kind == LParen {
		if params, names, ok, err := p.readFunctionTypeParams(row); err != nil {
			return nil, err
		} else if ok {
			codomain, err := p.readTypeClause(false, false)
			if err != nil {
				return nil, err
			}
			function := types.NamedFunction(params, names, codomain)
			if demand {
				return p.readTypePrecondition(function, names)
			}
			return function, nil
		}
	}
	domain, err := p.readSimpleType(row)
	if err != nil {
		return nil, err
	}
	// An inline refinement: `base where binder -> predicate` in a type position
	// (design.md#refined-types-are-nominal). It is a structural type, distinct from the
	// nominal `type Name = T where x -> e`, and its predicate may be an
	// implication `b => c` (design.md#result-facts). The parser accepts the form and the
	// checker decides whether a written inline refinement is a valid result fact.
	if p.token().Kind == Where {
		p.pos++
		binder, err := p.expect(LowerName, "P23a RefinedDecl")
		if err != nil {
			return nil, err
		}
		if _, err := p.expect(Arrow, "P23a RefinedDecl"); err != nil {
			return nil, err
		}
		predicate, err := p.readExpr()
		if err != nil {
			return nil, err
		}
		predicateExpr, ok := PredicateFromExpr(predicate)
		if !ok {
			return nil, p.fail("P23a RefinedDecl", "an inline refinement predicate must be a predicate")
		}
		return types.InlineWhere(domain, binder.Text, predicateExpr), nil
	}
	if p.match(Arrow) {
		codomain, err := p.readTypeClause(false, false)
		if err != nil {
			return nil, err
		}
		function := types.Function([]types.Type{domain}, codomain)
		if demand {
			return p.readTypePrecondition(function, nil)
		}
		return function, nil
	}
	if row {
		if variable, ok := domain.(types.Var); ok {
			return types.RowVar{Name: variable.Name, Level: variable.Level}, nil
		}
	}
	return domain, nil
}

// readTypePrecondition attaches the optional predicate to the function type
// just parsed. The function type owns the parameter names used by the demand.
func (p *parser) readTypePrecondition(typ types.Type, names []string) (types.Type, *Diagnostic) {
	function, ok := typ.(types.Func)
	if !ok {
		return typ, nil
	}
	if p.match(Requires) {
		predicateExpr, err := p.readExpr()
		if err != nil {
			return nil, err
		}
		predicate, ok := PredicateFromExpr(predicateExpr)
		if !ok {
			return nil, p.failIn(predicateExpr, "P20 FunctionType", "requires must be a pure predicate")
		}
		function = function.WithPrecondition(names, predicate)
	}
	return function, nil
}

// PredicateFromExpr converts a parsed predicate to its types form. Each node keeps
// the source range it was read from, so a demand that fails inside it points at
// that text (design.md#predicate-demands).
func PredicateFromExpr(expr Expr) (types.PredicateExpr, bool) {
	return PredicateFromExprWhere(expr, nil)
}

// PredicateFromExprWhere is PredicateFromExpr for a term whose every call must
// satisfy pure: a call it rejects makes the whole term no predicate. A nil pure
// accepts every call. The checker passes its purity test, so the one traversal
// decides both the shape and the calls of a term.
func PredicateFromExprWhere(expr Expr, pure func(*Call) bool) (types.PredicateExpr, bool) {
	at := predicateSpan(expr.Info().Span)
	switch n := expr.(type) {
	case *Name:
		// A bare upper-case name is a nullary constructor. A module qualifier or a
		// callee is read by predicateHead, which keeps the name.
		if n.Kind == UpperName {
			return types.PredRecord{Constructor: n.Text, At: at}, true
		}
		return types.PredName{Name: n.Text, At: at}, true
	case *Literal:
		if n.Kind == IntLit {
			return types.PredInt{Text: n.Value, At: at}, true
		}
		if n.Kind == FloatLit {
			return types.PredFloat{Text: n.Value, At: at}, true
		}
		if n.Kind == StringLit {
			return types.PredString{Text: n.Value, At: at}, true
		}
		if n.Kind == True || n.Kind == False {
			return types.PredBool{Value: n.Kind == True, At: at}, true
		}
		if n.Kind == Unit {
			return types.PredUnit{At: at}, true
		}
	case *Unary:
		operand, ok := PredicateFromExprWhere(n.Operand, pure)
		if ok && (n.Operator == Not || n.Operator == Minus) {
			return types.PredUnary{Op: n.Operator.String(), Operand: operand, At: at}, true
		}
	case *Binary:
		left, lok := PredicateFromExprWhere(n.Left, pure)
		right, rok := PredicateFromExprWhere(n.Right, pure)
		if lok && rok {
			if n.Operator == FatArrow {
				return types.PredImplies{Left: left, Right: right, At: at}, true
			}
			return types.PredBinary{Op: n.Operator.String(), Left: left, Right: right, At: at}, true
		}
	case *Select:
		value, ok := predicateHead(n.Value, pure)
		if ok {
			return types.PredSelect{Value: value, Field: n.Field, At: at}, true
		}
	case *Call:
		if pure != nil && !pure(n) {
			return nil, false
		}
		function, ok := predicateHead(n.Function, pure)
		if !ok {
			return nil, false
		}
		arguments := make([]types.PredicateExpr, len(n.Arguments))
		for i, argument := range n.Arguments {
			arguments[i], ok = PredicateFromExprWhere(argument, pure)
			if !ok {
				return nil, false
			}
		}
		return types.PredCall{Function: function, Arguments: arguments, At: at}, true
	case *Construct:
		name, ok := n.Constructor.(*Name)
		if !ok {
			return nil, false
		}
		fields, ok := predicateFields(n.Fields, pure)
		if !ok {
			return nil, false
		}
		return types.PredRecord{Constructor: name.Text, Fields: fields, At: at}, true
	case *RecordExpr:
		if n.Base != nil {
			return nil, false
		}
		fields, ok := predicateFields(n.Fields, pure)
		if !ok {
			return nil, false
		}
		return types.PredRecord{Fields: fields, At: at}, true
	case *Array:
		elements := make([]types.PredicateExpr, len(n.Elements))
		for i, element := range n.Elements {
			if element.Spread {
				return nil, false
			}
			var ok bool
			elements[i], ok = PredicateFromExprWhere(element.Value, pure)
			if !ok {
				return nil, false
			}
		}
		return types.PredArray{Elements: elements, At: at}, true
	}
	return nil, false
}

// predicateHead converts the base of a member read or the callee of a call: a name
// there is a module, a function or a constructor being applied, never a value.
func predicateHead(expr Expr, pure func(*Call) bool) (types.PredicateExpr, bool) {
	if name, ok := expr.(*Name); ok {
		return types.PredName{Name: name.Text, At: predicateSpan(name.Span)}, true
	}
	return PredicateFromExprWhere(expr, pure)
}

func predicateFields(fields []PayloadField, pure func(*Call) bool) ([]types.PredField, bool) {
	out := make([]types.PredField, len(fields))
	for i, field := range fields {
		value, ok := PredicateFromExprWhere(field.Value, pure)
		if !ok {
			return nil, false
		}
		out[i] = types.PredField{Name: field.Name, Value: value}
	}
	return out, true
}

// predicateSpan is a source range in the types form of a predicate's span.
func typesPos(p Position) types.Pos {
	return types.Pos{File: p.File, Offset: p.Offset, Line: p.Line, Column: p.Column}
}

func predicateSpan(span Span) types.Span {
	return types.Span{
		Start: typesPos(span.Start),
		End:   typesPos(span.End),
	}
}

func (p *parser) readFunctionTypeParams(row bool) ([]types.Type, []string, bool, *Diagnostic) {
	mark := p.pos
	p.pos++
	params := []types.Type{}
	if p.token().Kind == RParen {
		p.pos = mark
		return nil, nil, false, nil
	}
	var names []string
	for {
		start := p.pos
		name := ""
		if p.token().Kind == LowerName && p.peek(1).Kind == Colon {
			name = p.token().Text
			p.pos += 2
		}
		t, err := p.readType(row)
		if err != nil {
			p.pos = mark
			return nil, nil, false, nil
		}
		params = append(params, t)
		names = append(names, name)
		if p.match(Comma) {
			continue
		}
		if _, err := p.expect(RParen, "P22 ArrowType"); err != nil {
			p.pos = mark
			return nil, nil, false, nil
		}
		if !p.match(Arrow) {
			p.pos = mark
			return nil, nil, false, nil
		}
		if p.pos == start {
			p.pos = mark
			return nil, nil, false, nil
		}
		return params, names, true, nil
	}
}

// startsSimpleType reports whether a token can begin a simple type, which is
// what tells a type declaration apart from the refined-type alternative of P14.
func startsSimpleType(kind Kind) bool {
	switch kind {
	case LBrace, LParen, LowerName, UpperName, Effect, Never, Int, String, Bool, Float, Unit, Bytes:
		return true
	}
	return false
}

func (p *parser) readSimpleType(row bool) (types.Type, *Diagnostic) {
	token := p.token()
	switch token.Kind {
	case LBrace:
		return p.readRecordType()
	case LParen:
		return p.readParenType(row)
	case LowerName:
		p.pos++
		v := p.annotationVar(token.Text)
		if p.match(Less) {
			args, err := p.readTypeArguments(types.Con{})
			if err != nil {
				return nil, err
			}
			return types.ApplyVar{Head: v, Args: args}, nil
		}
		return v, nil
	case UpperName, Effect, Never, Int, String, Bool, Float, Unit, Bytes:
		p.pos++
		if p.selfType(token) {
			// Self as a type is this module (design.md#layer-type): its members, or its
			// label where R reads it (requirementPart).
			return types.ModuleLabel(token.Text), nil
		}
		return p.readNamedType(p.qualify(token, false))
	}
	return nil, p.fail("P23 SimpleType", "use a named type, variable, record row or union")
}

// readNamedType resolves the head of an application. A name declared by P14
// carries THAT declaration's parameters, so the constructor agrees with the
// arguments it is about to be applied to and the unifier's arity check sees the
// truth (design.md#type-parameters).
// readNamedType reads a TypeName and, after it, an optional application.
//
// An application carries the parameters its DECLARATION states, so the
// constructor agrees with the arguments it is applied to and the unifier's arity
// check sees the truth. A bare `NewCon(name)` would claim zero arguments and be
// applied to one, which the unifier rejects (design.md#type-parameters).
func (p *parser) readNamedType(token Token) (types.Type, *Diagnostic) {
	// Proof<P> is sugar for the inline refinement `unit where _ -> P`
	// (design.md#proof-values). Its argument is a predicate, read with the
	// expression grammar, not a type.
	if token.Text == "Proof" && p.token().Kind == Less {
		return p.readProofType()
	}
	// resolved means this constructor is a real one: a reserved type, or a name a
	// P14 declaration states. Only an unresolved name gets parameters invented for
	// it, and Effect must never be one of those - it is the package's own
	// constructor, carrying its own variance and row claims.
	con, resolved := types.Effect, token.Kind == Effect
	if token.Kind != Effect {
		con = types.NewCon(token.Text)
		if declared, isDeclared := p.constructors[token.Text]; isDeclared {
			con = types.NewCon(token.Text, declared...)
			resolved = true
		}
	}
	if !p.match(Less) {
		switch token.Kind {
		case Int:
			return types.Int, nil
		case String:
			return types.String, nil
		case Bool:
			return types.Bool, nil
		case Float:
			return types.Float, nil
		case Unit:
			return types.Unit, nil
		case Never:
			return types.RowEmpty{}, nil
		}
		return types.Apply{Con: con}, nil
	}
	args, err := p.readTypeArguments(con)
	if err != nil {
		return nil, err
	}
	if !resolved && len(args) > 0 {
		// An UNDECLARED name gets one unnamed plain parameter per argument, so the
		// Apply never contradicts its own arity. With none, an undeclared name
		// would report "expects 0 arguments, found 1", which describes a nullary
		// constructor nobody wrote. Resolving names is S11's job and not done
		// here; this only keeps the value honest. A DECLARED name keeps its
		// declared arity, so applying a nullary type to an argument still says so.
		con = types.NewCon(token.Text, make([]types.Param, len(args))...)
	}
	return types.Apply{Con: con, Args: args}, nil
}

// readProofType reads the argument of Proof<P> as a predicate and desugars the
// whole to `unit where _ -> P` (design.md#proof-values). The predicate is read with the
// expression grammar inside an angle-depth, so a comparison `>` in the fact is
// read as a comparison and only an unmatched `>` closes the angle.
func (p *parser) readProofType() (types.Type, *Diagnostic) {
	p.pos++ // the opening <
	p.angleDepth++
	defer func() { p.angleDepth-- }()
	predicate, err := p.readExpr()
	if err != nil {
		return nil, err
	}
	if !p.closeAngle() {
		return nil, p.fail("Proof", "use > to close the fact")
	}
	pred, ok := PredicateFromExpr(predicate)
	if !ok {
		return nil, p.fail("Proof", "Proof takes a predicate")
	}
	return types.InlineWhere(types.Unit, "_", pred), nil
}

func (p *parser) readTypeArguments(con types.Con) ([]types.Type, *Diagnostic) {
	var args []types.Type
	if p.closeAngle() {
		return args, nil
	}
	p.angleDepth++
	defer func() { p.angleDepth-- }()
	for {
		var param types.Param
		if len(args) < len(con.Params) {
			param = con.Params[len(args)]
		}
		arg, err := p.readTypeArgument(param)
		if err != nil {
			return nil, err
		}
		args = append(args, arg)
		if !p.match(Comma) || p.atAngle() {
			break
		}
	}
	if !p.closeAngle() {
		return nil, p.fail("P24 AppType", "use > here")
	}
	return args, nil
}

// readTypeArgument reads one type argument, where P24 lets a union of simple
// types omit its parentheses and a bare tag fill a row slot
// (design.md#singleton-error-row-syntax), and a bare variable in a record slot
// read as an open record (design.md#r-is-a-record). The comma and the closing
// `>` delimit the argument, so `A | B` cannot be confused with a declaration-level `|`.
// A `|` beside a `->` has no precedence rule; the argument must say which it
// means with parentheses.
func (p *parser) readTypeArgument(param types.Param) (types.Type, *Diagnostic) {
	mark := p.mark()
	start := p.token()
	arg, err := p.readType(param.Row)
	if err != nil {
		return nil, err
	}
	if param.Record && p.token().Kind == Pipe {
		p.restore(mark)
		return p.readRequirementUnion()
	}
	if p.token().Kind == Pipe {
		p.restore(mark)
		return p.readBareUnion(start, param.Row)
	}
	if _, bare := arg.(types.Apply); param.Row && bare {
		p.unions = append(p.unions, p.newUnion(start, []types.Type{arg}, true))
		return p.unions[len(p.unions)-1].Result, nil
	}
	if param.Record {
		return p.requirementPart(start, arg)
	}
	return arg, nil
}

// requirementPart reads one part of Effect's R as the record it stands for
// (design.md#r-is-written-as-a-union): `never` is the empty record and a bare
// variable is the open record over it. `{}` is not the empty R, so it is refused
// with the form to write.
func (p *parser) requirementPart(start Token, part types.Type) (types.Type, *Diagnostic) {
	switch x := part.(type) {
	case types.Var:
		return types.Record(types.RowVar{Name: x.Name, Level: x.Level}), nil
	case types.RowEmpty:
		return types.Record(x), nil
	case types.RecordType:
		if _, empty := x.Row().(types.RowEmpty); empty {
			return nil, p.failAt(start, "P24 AppType", "an Effect that needs nothing writes R as never: Effect<never, e, a>")
		}
	case types.Apply:
		if x.Con.Module == types.ModuleLabelModule || (len(x.Args) == 0 && p.namespaces[x.Con.Name]) {
			return types.Record(types.Member(x.Con.Name, types.ModuleLabel(x.Con.Name), types.RowEmpty{})), nil
		}
	}
	return part, nil
}

// readBareUnion reads `A | B | ...` in a type argument. Members are simple
// types, so a following `->` or `where` means the author mixed forms.
func (p *parser) readBareUnion(start Token, row bool) (types.Type, *Diagnostic) {
	var members []types.Type
	for {
		member, err := p.readSimpleType(false)
		if err != nil {
			return nil, err
		}
		if kind := p.token().Kind; kind == Arrow || kind == Where {
			return nil, p.fail("P26 UnionType", "a bare union in a type argument joins simple types; add parentheses around the function or refined type")
		}
		members = append(members, member)
		if !p.match(Pipe) {
			break
		}
	}
	p.unions = append(p.unions, p.newUnion(start, members, row))
	return p.unions[len(p.unions)-1].Result, nil
}

func (p *parser) readRecordType() (types.Type, *Diagnostic) {
	p.pos++
	var entries []types.Entry
	var tail types.Type = types.RowEmpty{}
	if p.match(RBrace) {
		return types.Record(tail), nil
	}
	for p.token().Kind != Pipe {
		var label Token
		var err *Diagnostic
		// A field name is lower case, so a capital key is a module. Whether a namespace
		// names it is the checker's to say (grammar.md S15).
		module := p.token().Kind == UpperName
		if module {
			label = p.take()
		} else if label, err = p.readFieldName("P21 LabelType"); err != nil {
			return nil, err
		}
		var value types.Type
		if kind := p.token().Kind; module && (kind == Comma || kind == RBrace || kind == Pipe) {
			// A namespace name alone stands for its module with the module's surface
			// (design.md#label-shorthand).
			value = types.ModuleLabel(label.Text)
		} else if kind == Comma || kind == RBrace || kind == Pipe {
			// A bare label stands for the service of that name (design.md#label-shorthand).
			value = types.ServiceLabel(label.Text)
		} else {
			if _, err = p.expect(Colon, "P21 LabelType"); err != nil {
				return nil, err
			}
			value, err = p.readType(false)
			if err != nil {
				return nil, err
			}
		}
		entries = append(entries, types.Entry{Label: label.Text, Type: value})
		if !p.match(Comma) || p.token().Kind == RBrace || p.token().Kind == Pipe {
			break
		}
	}
	// P25 owns this pipe because its surrounding delimiter is a record brace.
	// P14's constructor pipes and P26's union pipes are read in their own contexts.
	if p.match(Pipe) {
		var err *Diagnostic
		tail, err = p.readRowTail(entries)
		if err != nil {
			return nil, err
		}
	}
	if _, err := p.expect(RBrace, "P25 BracedType"); err != nil {
		return nil, err
	}
	for i := len(entries) - 1; i >= 0; i-- {
		tail = types.Member(entries[i].Label, entries[i].Type, tail)
	}
	return types.Record(tail), nil
}

func (p *parser) readRowTail(entries []types.Entry) (types.Type, *Diagnostic) {
	name, err := p.expect(LowerName, "P27 VarName")
	if err != nil {
		return nil, err
	}
	var labels []string
	for _, entry := range entries {
		labels = append(labels, entry.Label)
	}
	slices.Sort(labels)
	labels = slices.Compact(labels)
	return types.RowVar{Name: p.name + "/annotation/" + strconv.Itoa(p.scope) + "/" + name.Text, Level: 1, Lacks: labels}, nil
}

// readParenType reads a parenthesised type in a type slot: a tuple of two or
// three elements, `(int, string)`, or, when no comma follows the first element,
// the union or grouping that P26 reads. A function type's parenthesised
// parameters, `(int, string) -> T`, are read earlier by readFunctionTypeParams,
// so by the time this runs a comma after the first type can only start a tuple
// (design.md#tuples).
func (p *parser) readParenType(row bool) (types.Type, *Diagnostic) {
	mark := p.mark()
	open := p.take()
	first, err := p.readType(false)
	if err != nil {
		p.restore(mark)
		return nil, err
	}
	if p.token().Kind != Comma {
		p.restore(mark)
		return p.readUnionType(row)
	}
	elements := []types.Type{first}
	for p.match(Comma) {
		element, err := p.readType(false)
		if err != nil {
			return nil, err
		}
		elements = append(elements, element)
		if len(elements) > 3 {
			return nil, p.failAt(open, "P23b TupleType", "tuples have at most three elements; use a record")
		}
	}
	if _, err := p.expect(RParen, "P23b TupleType"); err != nil {
		return nil, err
	}
	return types.TupleOf(elements...), nil
}

// A singleton P26 in a type slot is grouping. A row slot, and every P26 with
// multiple members, retains its members for the checker to validate and bind
// into a row. Even (e | f) preserves both variables without inventing labels.
func (p *parser) readUnionType(row bool) (types.Type, *Diagnostic) {
	start := p.take()
	var members []types.Type
	for {
		// A union member is a type, not a row: a named case, or a bare variable
		// whose kind (row or plain) the checker reads from its other uses
		// (design.md#one-row-variable-per-union, design.md#proof-values).
		member, err := p.readType(false)
		if err != nil {
			return nil, err
		}
		members = append(members, member)
		if !p.match(Pipe) {
			break
		}
	}
	if _, err := p.expect(RParen, "P26 UnionType"); err != nil {
		return nil, err
	}
	if len(members) == 1 && !row {
		return members[0], nil
	}
	union := p.newUnion(start, members, row)
	p.unions = append(p.unions, union)
	return union.Result, nil
}

// newUnion makes the hole a union's members will bind, from start to the
// current token. In a row slot the hole is a row; in a type slot it is a type,
// which the checker binds to the value union over that row
// (design.md#value-unions).
func (p *parser) newUnion(start Token, members []types.Type, row bool) Union {
	fresh := p.fresh()
	if row {
		return Union{Span: p.span(start), Result: types.RowVar{Name: fresh.Name, Level: fresh.Level}, Members: members}
	}
	return Union{Span: p.span(start), Result: fresh, Members: members}
}

func (p *parser) readExpr() (Expr, *Diagnostic) {
	if err := p.enter("P30 Expr"); err != nil {
		return nil, err
	}
	defer p.leave()
	if open := p.token(); open.Kind == LParen {
		parameters, ok, err := p.readLambdaParams()
		if err != nil {
			return nil, err
		}
		if ok {
			body, err := p.readExpr()
			if err != nil {
				return nil, err
			}
			parameterTypes := make([]types.Type, len(parameters))
			for i := range parameters {
				parameterTypes[i] = parameters[i].Type
			}
			return &Lambda{ExprInfo: ExprInfo{Span: p.info(open.Span.Start, body.Info().Span.End).Span, Type: types.Function(parameterTypes, body.Info().Type)}, Parameters: parameters, Body: body}, nil
		}
	}
	if p.token().Kind == LowerName && p.peek(1).Kind == Arrow && !p.stops[p.pos+1] {
		name := p.take()
		p.pos++
		parameter := p.binding(name)
		body, err := p.readExpr()
		if err != nil {
			return nil, err
		}
		info := ExprInfo{Span: p.span(name), Type: types.Function([]types.Type{parameter.Type}, body.Info().Type)}
		return &Lambda{ExprInfo: info, Parameters: []Binding{parameter}, Body: body}, nil
	}
	switch p.token().Kind {
	case Let:
		return p.readLetExpr()
	case If:
		return p.readIfExpr()
	case Provide:
		return p.readProvide()
	}
	return p.readBinary(0)
}

// readLambdaParams reads `(a, b) ->` and reports ok; on any other shape it
// rewinds so the caller reads a parenthesized expression. `( name :` starts no
// expression, so it is reported as an annotated lambda parameter.
func (p *parser) readLambdaParams() ([]Binding, bool, *Diagnostic) {
	mark := p.pos
	open := p.take()
	if p.token().Kind == RParen {
		p.pos++
		if p.stops[p.pos] || !p.match(Arrow) {
			p.pos = mark
			return nil, false, nil
		}
		return []Binding{{Span: Span{open.Span.Start, p.previous().Span.End}, Name: "_", Type: p.fresh(), Unit: true}}, true, nil
	}
	var params []Binding
	for {
		t, err := p.expect(LowerName, "P31 Lambda")
		if err != nil {
			p.pos = mark
			return nil, false, nil
		}
		if p.token().Kind == Colon {
			return nil, false, p.fail("P31 Lambda", "a lambda parameter takes no type annotation; write the types in the binding's signature, as in `f : (string, int) -> bool`")
		}
		params = append(params, p.binding(t))
		if p.match(Comma) {
			continue
		}
		if _, err = p.expect(RParen, "P31 Lambda"); err != nil || p.stops[p.pos] || !p.match(Arrow) {
			p.pos = mark
			return nil, false, nil
		}
		return params, true, nil
	}
}

func (p *parser) readProvide() (Expr, *Diagnostic) {
	start := p.take()
	layers, err := p.readExpr()
	if err != nil {
		return nil, err
	}
	if _, err = p.expect(In, "P30d Provide"); err != nil {
		return nil, err
	}
	body, err := p.readExpr()
	if err != nil {
		return nil, err
	}
	return &ProvideExpr{ExprInfo: p.info(start.Span.Start, body.Info().Span.End), Layers: layers, Body: body}, nil
}

func (p *parser) readLetExpr() (Expr, *Diagnostic) {
	start := p.take()
	var bindings []LetBinding
	for {
		name, err := p.expect(LowerName, "P30a LetExpr")
		if err != nil {
			return nil, err
		}
		if _, err = p.expect(Assign, "P30a LetExpr"); err != nil {
			return nil, err
		}
		value, err := p.readExpr()
		if err != nil {
			return nil, err
		}
		bindings = append(bindings, LetBinding{Span: p.span(name), Name: name.Text, Value: value})
		if !p.match(Comma) {
			break
		}
	}
	if _, err := p.expect(In, "P30a LetExpr"); err != nil {
		return nil, err
	}
	body, err := p.readExpr()
	if err != nil {
		return nil, err
	}
	return &LetExpr{ExprInfo: p.info(start.Span.Start, body.Info().Span.End), Bindings: bindings, Body: body}, nil
}

func (p *parser) readIfExpr() (Expr, *Diagnostic) {
	start := p.take()
	condition, err := p.readExpr()
	if err != nil {
		return nil, err
	}
	if _, err = p.expect(Then, "P30c If"); err != nil {
		return nil, err
	}
	thenBranch, err := p.readExpr()
	if err != nil {
		return nil, err
	}
	if _, err = p.expect(Else, "P30c If"); err != nil {
		return nil, err
	}
	elseBranch, err := p.readExpr()
	if err != nil {
		return nil, err
	}
	return &IfExpr{ExprInfo: p.info(start.Span.Start, elseBranch.Info().Span.End), Condition: condition, Then: thenBranch, Else: elseBranch}, nil
}

func (p *parser) readBinary(minimum int) (Expr, *Diagnostic) {
	left, err := p.readUnaryOrNot(minimum)
	if err != nil {
		return nil, err
	}
	for {
		op := p.token()
		// A `>` or `>=` inside angle brackets closes the type argument list
		// (P24 AppType) only when the token after it cannot begin a comparison
		// operand; otherwise it is the comparison (P37c). A where predicate such
		// as `int where p -> p > 0` reads the `>` as the comparison and leaves the
		// unmatched closing angle for readTypeArguments to consume, while
		// `bool where b -> b => mayRead(path)` still ends at the angle.
		if p.angleDepth > 0 && (op.Kind == Greater || op.Kind == GreaterEqual) && !p.comparisonOperand() {
			return left, nil
		}
		// The pipe binds looser than every binary operator (design.md#pipe): its
		// left side is the whole expression, and its right side is one call. Its
		// result is a plain call, so no binary operator binds it; a `+` or `==`
		// after the call is the surrounding expression asking for a non-call right
		// side, which is an error the declaration's end reports.
		if op.Kind == PipeArrow {
			if minimum > pipePrecedence {
				return left, nil
			}
			p.pos++
			for {
				left, err = p.readPipeRHS(left)
				if err != nil {
					return nil, err
				}
				if p.token().Kind != PipeArrow {
					return left, nil
				}
				p.pos++
			}
		}
		rank := binaryRank(op.Kind)
		if rank < minimum {
			return left, nil
		}
		p.pos++
		right, err := p.readBinary(rank + 1)
		if err != nil {
			return nil, err
		}
		if op.Kind == DotDot {
			left = &RangeExpr{ExprInfo: p.info(left.Info().Span.Start, right.Info().Span.End), Lo: left, Hi: right}
			continue
		}
		left = &Binary{ExprInfo: p.info(left.Info().Span.Start, right.Info().Span.End), Operator: op.Kind, Left: left, Right: right}
	}
}

// comparisonOperand reports whether the token after a `>` or `>=` inside angle
// brackets begins the right operand of a comparison, rather than leaving the `>`
// as the type argument's closing angle (P24 AppType). A closing angle is
// followed by a token that continues or ends the type, or by the next
// declaration's head — a name followed by `=`, `:` or a test/rejects string. A
// comparison is followed by an operand: a literal, a bracket, a constructor, a
// unary minus, or a name that is not a declaration head.
func (p *parser) comparisonOperand() bool {
	switch next := p.peek(1).Kind; next {
	case Minus, UpperName, IntLit, FloatLit, StringLit, True, False, LBrace, LParen, LBracket:
		return true
	case LowerName:
		switch p.peek(2).Kind {
		case Assign, Colon, StringLit:
			return false
		}
		return true
	}
	return false
}

// pipePrecedence sits below every binary operator: a pipe's left side reads as
// the whole expression to its left, so `a + b |> f(c)` is `f(a + b, c)` and
// `a or b |> f(c)` is `f(a or b, c)`. It binds tighter than a lambda (design.md#pipe).
const pipePrecedence = 0

func binaryRank(kind Kind) int {
	switch kind {
	case FatArrow:
		// Implication binds loosest: `b => c or d` is `b => (c or d)`
		// (design.md#result-facts).
		return 0
	case Or:
		return 1
	case And:
		return 2
	case DotDot:
		return 3
	case Equal, NotEqual, Less, LessEqual, Greater, GreaterEqual:
		return 4
	case Plus, Minus, Concat:
		return 5
	case Star, Slash, Percent:
		return 6
	}
	return -1
}

func (p *parser) readUnary() (Expr, *Diagnostic) {
	if p.token().Kind == Minus {
		operator := p.take()
		// `-` stays a tight prefix over whatever follows, including a `not`
		// expression, so `- not x` still reads as `-(not x)`.
		operand, err := p.readUnaryOrNot(binaryRank(Equal))
		if err != nil {
			return nil, err
		}
		return &Unary{ExprInfo: p.info(operator.Span.Start, operand.Info().Span.End), Operator: Minus, Operand: operand}, nil
	}
	return p.readPostfix()
}

// readUnaryOrNot parses one operand of a binary operator: a unary expression,
// or a `not` expression when the surrounding precedence admits one. `not` is
// looser than comparison and tighter than `and` (design.md#fact-atoms), so an operand read at
// comparison level or looser takes a `not`, while an arithmetic or comparison
// operand does not: `not a == b` is `not (a == b)`, and `a - not b` is refused.
func (p *parser) readUnaryOrNot(minimum int) (Expr, *Diagnostic) {
	if p.token().Kind == Not && minimum <= binaryRank(Equal) {
		operator := p.take()
		operand, err := p.readBinary(binaryRank(Equal))
		if err != nil {
			return nil, err
		}
		return &Unary{ExprInfo: p.info(operator.Span.Start, operand.Info().Span.End), Operator: Not, Operand: operand}, nil
	}
	return p.readUnary()
}

// readPostfix reads an atom and its suffixes. A do block and a match end in a
// brace, so each is an operand of `|>` and of every binary operator (P39), but
// takes no suffix: `do { ... }(x)` needs the parentheses `(do { ... })(x)`.
func (p *parser) readPostfix() (Expr, *Diagnostic) {
	switch p.token().Kind {
	case Do:
		return p.readDo()
	case Match:
		return p.readMatch()
	}
	value, err := p.readAtom()
	if err != nil {
		return nil, err
	}
	for {
		switch p.token().Kind {
		case LParen:
			open := p.token() // the `(` a nullary call turns into its unit argument
			args, hole, holeToken, err := p.readArguments()
			if err != nil {
				return nil, err
			}
			if hole >= 0 {
				value = p.captureLambda(value, args, hole, holeToken)
			} else {
				// f() is one call of one unit argument, added here and not in
				// readArguments so a pipe reads the list as empty.
				if len(args) == 0 {
					args = append(args, &Literal{ExprInfo: ExprInfo{Span: Span{open.Span.Start, p.previous().Span.End}, Type: types.Unit}, Kind: Unit})
				}
				value = &Call{ExprInfo: p.info(value.Info().Span.Start, p.previous().Span.End), Function: value, Arguments: args}
			}
		case LBrace:
			if p.stops[p.pos] || !payloadBrace(p.tokens, p.pos) {
				return value, nil
			}
			fields, err := p.readPayload()
			if err != nil {
				return nil, err
			}
			value = &Construct{ExprInfo: p.info(value.Info().Span.Start, p.previous().Span.End), Constructor: value, Fields: fields}
		case Dot:
			p.pos++
			field, err := p.readFieldName("P43 FieldAccess")
			if err != nil {
				return nil, err
			}
			value = &Select{ExprInfo: p.info(value.Info().Span.Start, field.Span.End), Value: value, Field: field.Text}
		default:
			return value, nil
		}
	}
}

// readArguments reads a call's argument list. It returns the index of the one
// `_` capture hole, or -1 when there is none; the hole leaves a nil placeholder
// in args for the caller to fill (design.md#capture). A second `_` is an error,
// and a `_` nested inside an argument is refused by readAtom, which has no case
// for Discard.
//
// An empty list stays empty here. The nullary call that needs the unit argument
// adds it (readPostfix), and the pipe must see the list as empty so `x |> id()`
// is id(x), not id(x, ()) (design.md#pipe).
func (p *parser) readArguments() ([]Expr, int, Token, *Diagnostic) {
	openAt := p.pos
	open := p.take() // (
	var args []Expr
	hole := -1
	var holeToken Token
	if p.match(RParen) {
		return args, -1, holeToken, nil
	}
	for {
		if p.token().Kind == Discard {
			if hole >= 0 {
				return nil, 0, holeToken, p.fail("P41 Args", "a call takes at most one _")
			}
			holeToken = p.take()
			hole = len(args)
			args = append(args, nil)
		} else {
			arg, err := p.readExpr()
			if err != nil {
				return nil, 0, holeToken, err
			}
			args = append(args, arg)
		}
		if !p.match(Comma) || p.token().Kind == RParen {
			break
		}
	}
	if _, err := p.expect(RParen, "P41 Args"); err != nil {
		// A list whose next token starts a later line, with no matching ) after the (,
		// was never closed, so the diagnostic also names the (. Both conditions are
		// needed: a missing comma in a closed list fails mid-line, and a construct the
		// parser reached after a stray ( can be closed by a ) that belonged to an outer
		// list. The primary location stays at the previous token, which the
		// line-break rule in expect chooses.
		if startsLine(p.tokens, p.pos) && p.token().Span.Start.Line > open.Span.Start.Line && !closesAfter(p.tokens, openAt) {
			err.Related = relatedAt(p.source, open, "this ( is never closed")
		}
		return nil, 0, holeToken, err
	}
	return args, hole, holeToken, nil
}

// readPipeCallee reads the function a pipe calls: a name or a field access, with
// no call of its own, so `x |> foo.bar(a)` pipes into foo.bar.
func (p *parser) readPipeCallee() (Expr, *Diagnostic) {
	value, err := p.readAtom()
	if err != nil {
		return nil, err
	}
	for p.token().Kind == Dot {
		p.pos++
		field, err := p.readFieldName("P43 FieldAccess")
		if err != nil {
			return nil, err
		}
		value = &Select{ExprInfo: p.info(value.Info().Span.Start, field.Span.End), Value: value, Field: field.Text}
	}
	return value, nil
}

// readPipeRHS reads the call on the right of a pipe and rewrites it with left in
// place: `x |> f(a)` is `f(x, a)` and `x |> f(a, _)` is `f(a, x)` (design.md#pipe).
// The call's span starts at the piped value, so a diagnostic points at the whole
// `1 |> other(_)` and a chain `a |> f() |> g()` spans from `a`.
func (p *parser) readPipeRHS(left Expr) (Expr, *Diagnostic) {
	// A right side that is not a call is named at its first token: the token after it
	// can be lines away, past a parenthesized or braced right side.
	start := p.token()
	callee, err := p.readPipeCallee()
	if err != nil {
		return nil, err
	}
	if p.token().Kind != LParen {
		return nil, p.failAt(start, "P37 Pipe", "the right side of |> must be a call, like f(args)")
	}
	args, hole, _, err := p.readArguments()
	if err != nil {
		return nil, err
	}
	if hole >= 0 {
		args[hole] = left
	} else {
		args = append([]Expr{left}, args...)
	}
	return &Call{ExprInfo: p.info(left.Info().Span.Start, p.previous().Span.End), Function: callee, Arguments: args}, nil
}

// captureBinding names the parameter of a capture lambda. `$` cannot appear in a
// Quill identifier, so the name can never collide with one the author wrote, and
// it is a valid JavaScript identifier for emission.
func (p *parser) captureBinding(token Token) Binding {
	p.captures++
	return Binding{Span: token.Span, Name: "$capture" + strconv.Itoa(p.captures), Type: p.fresh()}
}

// captureLambda rewrites the call f(a, _) to the lambda $captureN -> f(a, $captureN)
// (design.md#capture). args holds a nil placeholder at the hole index.
func (p *parser) captureLambda(function Expr, args []Expr, hole int, holeToken Token) *Lambda {
	parameter := p.captureBinding(holeToken)
	args[hole] = &Name{ExprInfo: ExprInfo{Span: holeToken.Span, Type: parameter.Type}, Text: parameter.Name, Kind: LowerName}
	call := &Call{ExprInfo: p.info(function.Info().Span.Start, p.previous().Span.End), Function: function, Arguments: args}
	return &Lambda{
		ExprInfo:   ExprInfo{Span: call.Info().Span, Type: types.Function([]types.Type{parameter.Type}, call.Info().Type)},
		Parameters: []Binding{parameter},
		Body:       call,
	}
}

func (p *parser) readPayload() ([]PayloadField, *Diagnostic) {
	p.pos++
	return readItems(p, RBrace, "P42 BracedPayload", p.readPayloadField)
}

func (p *parser) readPayloadField() (PayloadField, *Diagnostic) {
	name, err := p.readFieldName("P19a PayloadField")
	if err != nil {
		return PayloadField{}, err
	}
	if name.Kind == LowerName && (p.token().Kind == Comma || p.token().Kind == RBrace) {
		value := &Name{ExprInfo: p.info(name.Span.Start, name.Span.End), Text: name.Text, Kind: LowerName}
		return PayloadField{Span: p.span(name), Name: name.Text, Value: value}, nil
	}
	if _, err = p.expect(Colon, "P19a PayloadField"); err != nil {
		return PayloadField{}, err
	}
	value, err := p.readExpr()
	if err != nil {
		return PayloadField{}, err
	}
	return PayloadField{Span: p.span(name), Name: name.Text, Value: value}, nil
}

func (p *parser) readRecordField() (PayloadField, *Diagnostic) {
	// A capital key is a module, written by its namespace name, as in a layer's
	// record or a provide: `{ Clock: fake }` (design.md#module-label). Whether a
	// namespace names it is the checker's to say (grammar.md S15).
	if token := p.token(); token.Kind == UpperName {
		p.pos++
		if _, err := p.expect(Colon, "P45b RecordField"); err != nil {
			return PayloadField{}, err
		}
		value, err := p.readExpr()
		if err != nil {
			return PayloadField{}, err
		}
		return PayloadField{Span: p.span(token), Name: token.Text, Value: value}, nil
	}
	name, err := p.readFieldName("P45b RecordField")
	if err != nil {
		return PayloadField{}, err
	}
	if p.match(Colon) {
		value, err := p.readExpr()
		if err != nil {
			return PayloadField{}, err
		}
		return PayloadField{Span: p.span(name), Name: name.Text, Value: value}, nil
	}
	if name.Kind != LowerName || (p.token().Kind != Comma && p.token().Kind != RBrace) {
		return PayloadField{}, p.fail("P19a PayloadField", "write a record field as name: value or a pun as name")
	}
	value := &Name{ExprInfo: p.info(name.Span.Start, name.Span.End), Text: name.Text, Kind: LowerName}
	return PayloadField{Span: p.span(name), Name: name.Text, Value: value}, nil
}

func (p *parser) readAtom() (Expr, *Diagnostic) {
	token := p.token()
	switch token.Kind {
	case LowerName, UpperName:
		if token.Kind == UpperName && token.Text == SelfName {
			return p.readSelfLayer(token)
		}
		p.pos++
		token = p.qualify(token, true)
		return &Name{ExprInfo: p.info(token.Span.Start, token.Span.End), Text: token.Text, Kind: token.Kind}, nil
	case IntLit, FloatLit, StringLit, True, False:
		p.pos++
		typ := types.Int
		value := token.Text
		if token.Kind == True || token.Kind == False {
			typ = types.Bool
		}
		if token.Kind == FloatLit {
			typ = types.Float
		}
		if token.Kind == StringLit {
			typ = types.String
			value = escapes.Replace(token.Text[1 : len(token.Text)-1])
		}
		return &Literal{ExprInfo: ExprInfo{Span: token.Span, Type: typ}, Kind: token.Kind, Value: value}, nil
	case LBrace:
		if p.hasBlockSeparator() {
			return p.readBlock()
		}
		p.pos++
		var base, overlay Expr
		if p.token().Kind == Ellipsis {
			p.pos++
			var err *Diagnostic
			base, err = p.readExpr()
			if err != nil {
				return nil, err
			}
			if _, err = p.expect(Comma, "P45a Record"); err != nil {
				return nil, err
			}
			if p.match(Ellipsis) {
				overlay, err = p.readExpr()
				if err != nil {
					return nil, err
				}
				p.match(Comma)
				if _, err = p.expect(RBrace, "P45a Record"); err != nil {
					return nil, err
				}
				return &RecordExpr{ExprInfo: p.info(token.Span.Start, p.previous().Span.End), Base: base, Overlay: overlay}, nil
			}
		}
		fields, err := readItems(p, RBrace, "P45a Record", p.readRecordField)
		if err != nil {
			return nil, err
		}
		if base != nil && len(fields) == 0 {
			return nil, p.fail("P45a Record", "an update needs at least one field")
		}
		return &RecordExpr{ExprInfo: p.info(token.Span.Start, p.previous().Span.End), Base: base, Fields: fields}, nil
	case LParen:
		p.pos++
		if p.match(RParen) {
			return &Literal{ExprInfo: ExprInfo{Span: p.span(token), Type: types.Unit}, Kind: Unit}, nil
		}
		value, err := p.readExpr()
		if err != nil {
			return nil, err
		}
		if p.token().Kind == Comma {
			return p.readTuple(token, value)
		}
		if _, err := p.expect(RParen, "P45 Paren"); err != nil {
			return nil, p.failAt(token, "P45 Paren", "the parenthesized expression opened here is missing )")
		}
		value.Info().Span = p.span(token)
		return value, nil
	case LBracket:
		p.pos++
		var elements []ArrayElement
		if !p.match(RBracket) {
			for {
				spread := p.match(Ellipsis)
				if spread && (p.token().Kind == Comma || p.token().Kind == RBracket) {
					return nil, p.fail("P52 Array", "write an expression after ...")
				}
				element, err := p.readExpr()
				if err != nil {
					return nil, err
				}
				elements = append(elements, ArrayElement{Value: element, Spread: spread})
				if !p.match(Comma) || p.token().Kind == RBracket {
					break
				}
			}
			if _, err := p.expect(RBracket, "P52 Array"); err != nil {
				return nil, p.failAt(token, "P52 Array", "the array opened here is missing ]")
			}
		}
		return &Array{ExprInfo: p.info(token.Span.Start, p.previous().Span.End), Elements: elements}, nil
	case Discard:
		return nil, p.fail("P44 Atom", "`_` is a capture only as a call argument, like f(a, _)")
	}
	return nil, p.fail("P44 Atom", "use a name, literal, unit or parenthesised expression")
}

// readTuple reads the rest of a tuple value after its first element. `open` is
// the opening parenthesis and `first` the element already read. A tuple holds
// two or three elements; a fourth is refused with a message that says to use a
// record, as Elm 0.19 does (design.md#tuples).
func (p *parser) readTuple(open Token, first Expr) (Expr, *Diagnostic) {
	elements := []Expr{first}
	for p.match(Comma) {
		element, err := p.readExpr()
		if err != nil {
			return nil, err
		}
		elements = append(elements, element)
		if len(elements) > 3 {
			return nil, p.fail("P45a Tuple", "tuples have at most three elements; use a record")
		}
	}
	if _, err := p.expect(RParen, "P45a Tuple"); err != nil {
		return nil, p.failAt(open, "P45a Tuple", "the tuple opened here is missing )")
	}
	return &Tuple{ExprInfo: p.info(open.Span.Start, p.previous().Span.End), Elements: elements}, nil
}

// hasBlockSeparator selects a block only when a semicolon occurs at this brace
// level. This lets every expression position share the same block syntax while
// commas and semicolons inside nested records and blocks keep their own meaning.
func (p *parser) hasBlockSeparator() bool {
	parens, brackets, braces := 0, 0, 0
	for i := p.pos + 1; i < len(p.tokens); i++ {
		switch p.tokens[i].Kind {
		case LParen:
			parens++
		case RParen:
			parens--
		case LBracket:
			brackets++
		case RBracket:
			brackets--
		case LBrace:
			braces++
		case RBrace:
			if braces == 0 {
				return false
			}
			braces--
		case Semicolon:
			if braces == 0 && parens == 0 && brackets == 0 {
				return true
			}
		case EOF:
			return false
		}
	}
	return false
}

func (p *parser) readBlock() (Expr, *Diagnostic) {
	start := p.take()
	var steps []Step
	for {
		step, err := p.readBlockStep()
		if err != nil {
			return nil, err
		}
		if p.match(Semicolon) {
			steps = append(steps, step)
			if p.token().Kind == RBrace || p.token().Kind == EOF {
				return nil, p.fail("P35 Block", "write a result expression after the final semicolon")
			}
			continue
		}
		result := step.Value
		if _, err = p.expect(RBrace, "P35 Block"); err != nil {
			return nil, err
		}
		return &DoExpr{ExprInfo: p.info(start.Span.Start, p.previous().Span.End), Steps: steps, Result: result}, nil
	}
}

func (p *parser) readBlockStep() (Step, *Diagnostic) {
	start := p.token()
	if p.match(Let) {
		name, err := p.expect(LowerName, "P35 Block let")
		if err != nil {
			return Step{}, err
		}
		if _, err = p.expect(Assign, "P35 Block let"); err != nil {
			return Step{}, err
		}
		value, err := p.readExpr()
		if err != nil {
			return Step{}, err
		}
		binding := p.binding(name)
		return Step{Span: p.span(start), Binding: &binding, Value: value, Kind: ValueStep}, nil
	}
	var binding *Binding
	kind := DiscardStep
	if p.token().Kind == LowerName && p.peek(1).Kind == Bind {
		name := p.take()
		p.pos++
		value := p.binding(name)
		binding = &value
		kind = EffectStep
	}
	value, err := p.readExpr()
	if err != nil {
		return Step{}, err
	}
	return Step{Span: p.span(start), Binding: binding, Value: value, Kind: kind}, nil
}

var escapes = strings.NewReplacer("\\n", "\n", "\\t", "\t", "\\r", "\r", "\\\"", "\"", "\\\\", "\\")

func (p *parser) readDo() (Expr, *Diagnostic) {
	start := p.take()
	if _, err := p.expect(LBrace, "P35 DoBlock"); err != nil {
		return nil, err
	}
	steps, err := readItems(p, RBrace, "P35 DoBlock", p.readStep)
	if err != nil {
		return nil, err
	}
	return &DoExpr{ExprInfo: p.info(start.Span.Start, p.previous().Span.End), Steps: steps}, nil
}

func (p *parser) readStep() (Step, *Diagnostic) {
	start := p.token()
	var binding *Binding
	if p.token().Kind == LowerName && p.peek(1).Kind == Bind {
		name := p.take()
		p.pos++
		b := p.binding(name)
		binding = &b
	}
	value, err := p.readExpr()
	if err != nil {
		return Step{}, err
	}
	return Step{Span: p.span(start), Binding: binding, Value: value}, nil
}

// readMatch reads `match` scrutinee `{` arms `}`. P33's arm block opener can
// also start P42's optional postfix payload on the scrutinee, so a greedy
// scrutinee can read it as a payload and fail (`match f { x -> 1 }` reads `{
// x -> 1 }` as a payload for `f` and stops at the `->`). When the first attempt
// fails before the arm block opener is found, each payload brace the scrutinee
// read is retried as a stop, which ends the scrutinee there and opens the arm
// block at that brace.
//
// A brace at or past the block opener is not a candidate. Past it the arms have
// begun, and a payload's `name: value` field can never be an arm's `pattern ->
// body`, so no shorter scrutinee can read those tokens as arms. Inside the arms
// a brace belongs to a pattern, a payload, or a nested match, and a nested
// match's own readMatch has already tried that brace as a stop. Retrying it here
// re-reads the same arms for no new production, and the nested matches in those
// arms then re-scan their own arms in turn: the two multiply, so one unbalanced
// brace makes the cost grow with every enclosing match.
func (p *parser) readMatch() (Expr, *Diagnostic) {
	start := p.take()
	mark := p.mark()
	result, opened, err := p.matchBody(start)
	if err == nil || opened {
		return result, err
	}
	return p.retryScrutinee(start, mark, p.pos, err)
}

// retryScrutinee re-reads a failed match through matchBody, once per payload
// brace below limit, with that brace marked as a stop. limit is the position the
// first attempt reached: a brace at or beyond it was not read as a payload, so
// stopping it cannot end the scrutinee earlier. The first retry that reads a
// complete match wins; otherwise the furthest failure is the diagnostic, and the
// parser is restored to the match's first token for the caller to report it.
func (p *parser) retryScrutinee(start Token, mark checkpoint, limit int, best *Diagnostic) (Expr, *Diagnostic) {
	for candidate := limit - 1; candidate >= mark.pos; candidate-- {
		if p.tokens[candidate].Kind != LBrace || p.stops[candidate] || !payloadBrace(p.tokens, candidate) {
			continue
		}
		p.restore(mark)
		p.stops[candidate] = true
		result, _, err := p.matchBody(start)
		delete(p.stops, candidate)
		if err == nil {
			return result, nil
		}
		if err.Token.Span.Start.Offset > best.Token.Span.Start.Offset {
			best = err
		}
	}
	p.restore(mark)
	return nil, best
}

// payloadBrace reports whether the brace at i can start P42's optional postfix
// payload, which opens before a field name or a closer. Any other brace is read
// as a delimiter by the production that owns it, never as a payload, so marking
// it as a stop cannot change how far a scrutinee reads.
func payloadBrace(tokens []Token, i int) bool {
	next := tokens[i+1]
	return next.Kind == LowerName || next.Kind == RBrace || (isFieldName(next) && tokens[i+2].Kind == Colon)
}

// matchBody reads the scrutinee, the arm block opener and the arms. opened
// reports whether it got past the opener, so a failure in the arms is not
// retried as a shorter scrutinee.
func (p *parser) matchBody(start Token) (match Expr, opened bool, err *Diagnostic) {
	value, err := p.readExpr()
	if err != nil {
		return nil, false, err
	}
	if _, err := p.expect(LBrace, "P33 Match"); err != nil {
		return nil, false, err
	}
	arms, err := readItems(p, RBrace, "P33 Match", p.readArm)
	if err != nil {
		return nil, true, err
	}
	return &MatchExpr{ExprInfo: p.info(start.Span.Start, p.previous().Span.End), Value: value, Arms: arms}, true, nil
}

func (p *parser) readArm() (Arm, *Diagnostic) {
	pattern, err := p.readPattern()
	if err != nil {
		return Arm{}, err
	}
	var guard Expr
	var guardSpan Span
	if p.match(If) {
		ifToken := p.previous()
		arrow := p.armArrow()
		if arrow < 0 {
			return Arm{}, p.fail("P34 Arm", "a guard must end with -> before the arm body")
		}
		p.stops[arrow] = true
		guard, err = p.readExpr()
		delete(p.stops, arrow)
		if err != nil {
			return Arm{}, err
		}
		guardSpan = Span{ifToken.Span.Start, guard.Info().Span.End}
	}
	if _, err = p.expect(Arrow, "P34 Arm"); err != nil {
		return Arm{}, err
	}
	body, err := p.readExpr()
	if err != nil {
		return Arm{}, err
	}
	return Arm{Span: Span{pattern.Span.Start, body.Info().Span.End}, Pattern: pattern, Guard: guard, GuardSpan: guardSpan, Body: body}, nil
}

// armArrow finds the arm's unparenthesised arrow. Nested matches, lambdas, and
// blocks keep their arrows inside delimiters; the outer arrow ends the guard.
func (p *parser) armArrow() int {
	parens, brackets, braces := 0, 0, 0
	for i := p.pos; i < len(p.tokens); i++ {
		switch p.tokens[i].Kind {
		case LParen:
			parens++
		case RParen:
			parens--
		case LBracket:
			brackets++
		case RBracket:
			brackets--
		case LBrace:
			braces++
		case RBrace:
			if braces == 0 && parens == 0 && brackets == 0 {
				return -1
			}
			braces--
		case Arrow:
			if parens == 0 && brackets == 0 && braces == 0 {
				return i
			}
		case Comma:
			if parens == 0 && brackets == 0 && braces == 0 {
				return -1
			}
		}
	}
	return -1
}

// P46-P58. Pattern recurses through constructor fields and array elements.
func (p *parser) readPattern() (Pattern, *Diagnostic) {
	if err := p.enter("P46 Pattern"); err != nil {
		return Pattern{}, err
	}
	defer p.leave()
	first, err := p.readPatternAtom()
	if err != nil {
		return Pattern{}, err
	}
	if p.token().Kind != Pipe {
		return first, nil
	}
	pattern := Pattern{Kind: OrPattern, Alternatives: []Pattern{first}}
	for p.match(Pipe) {
		alternative, err := p.readPatternAtom()
		if err != nil {
			return Pattern{}, err
		}
		pattern.Alternatives = append(pattern.Alternatives, alternative)
	}
	pattern.Span = Span{first.Span.Start, pattern.Alternatives[len(pattern.Alternatives)-1].Span.End}
	return pattern, nil
}

func (p *parser) readPatternAtom() (Pattern, *Diagnostic) {
	token := p.token()
	switch token.Kind {
	case LBracket:
		return p.readArrayPattern()
	case LParen:
		return p.readTuplePattern()
	case LowerName:
		p.pos++
		binding := p.binding(token)
		if p.token().Kind == Colon {
			return p.readTypedPattern(token, &binding)
		}
		return Pattern{Span: p.span(token), Kind: VariablePattern, Name: token.Text, Binding: &binding}, nil
	case Discard:
		p.pos++
		if p.token().Kind == Colon {
			return p.readTypedPattern(token, nil)
		}
		return Pattern{Span: p.span(token), Kind: WildcardPattern}, nil
	case IntLit, FloatLit, StringLit, Minus:
		return p.readLiteralPattern()
	case UpperName, True, False:
		if err := p.refuseSelf(token); err != nil {
			return Pattern{}, err
		}
		p.pos++
		token = p.qualify(token, false)
		pattern := Pattern{Kind: ConstructorPattern, Name: token.Text}
		if p.match(LBrace) {
			fields, err := readItems(p, RBrace, "P56 BracedPattern", p.readPatternField)
			if err != nil {
				return Pattern{}, err
			}
			pattern.Fields = fields
		}
		pattern.Span = p.span(token)
		return pattern, nil
	default:
		return Pattern{}, p.fail("P48 PatternAtom", "expected a constructor, literal, wildcard, binding name, or array pattern")
	}
}

// P59. A parenthesised pattern is a tuple of two or three sub-patterns,
// `(p, q)`. A single sub-pattern between parentheses is not a pattern of its
// own: there is no grouping form, so the parser asks for a second element and a
// fourth is refused with a message that says to use a record (design.md#tuples).
func (p *parser) readTuplePattern() (Pattern, *Diagnostic) {
	start := p.take() // (
	first, err := p.readPattern()
	if err != nil {
		return Pattern{}, err
	}
	if p.token().Kind != Comma {
		return Pattern{}, p.fail("P59 TuplePattern", "a tuple pattern needs two or three elements")
	}
	elements := []Pattern{first}
	for p.match(Comma) {
		element, err := p.readPattern()
		if err != nil {
			return Pattern{}, err
		}
		elements = append(elements, element)
		if len(elements) > 3 {
			return Pattern{}, p.fail("P59 TuplePattern", "tuples have at most three elements; use a record")
		}
	}
	if _, err := p.expect(RParen, "P59 TuplePattern"); err != nil {
		return Pattern{}, err
	}
	return Pattern{Span: Span{start.Span.Start, p.previous().Span.End}, Kind: TuplePattern, Elements: elements}, nil
}

func (p *parser) readLiteralPattern() (Pattern, *Diagnostic) {
	start := p.token()
	negative := p.match(Minus)
	token := p.token()
	if token.Kind != IntLit && token.Kind != FloatLit && token.Kind != StringLit {
		return Pattern{}, p.fail("P58 LiteralPattern", "a minus in a pattern must precede an integer or float literal")
	}
	if negative && token.Kind == StringLit {
		return Pattern{}, p.fail("P58 LiteralPattern", "a string literal pattern cannot have a minus sign")
	}
	p.pos++
	typ := types.Int
	value := token.Text
	switch token.Kind {
	case FloatLit:
		typ = types.Float
	case StringLit:
		typ = types.String
		value = escapes.Replace(token.Text[1 : len(token.Text)-1])
	}
	if negative {
		value = "-" + value
	}
	span := Span{start.Span.Start, token.Span.End}
	literal := &Literal{ExprInfo: ExprInfo{Span: span, Type: typ}, Kind: token.Kind, Value: value}
	return Pattern{Span: span, Kind: LiteralPattern, Value: literal}, nil
}

// P53. A fixed shape states one length; a rest element states that length and
// every one above it. The rest element is last and there is one of them at
// most, because a rest in the middle would state two shapes at once and a
// second rest would state the same shape twice.
func (p *parser) readArrayPattern() (Pattern, *Diagnostic) {
	start := p.take() // [
	pattern := Pattern{Kind: ArrayPattern}
	if p.match(RBracket) {
		pattern.Span = p.span(start)
		return pattern, nil
	}
	for {
		element, err := p.readPatternElement()
		if err != nil {
			return Pattern{}, err
		}
		pattern.Elements = append(pattern.Elements, element)
		if element.Kind == RestPattern {
			if p.token().Kind != RBracket {
				return Pattern{}, p.fail("P53 ArrayPattern", "the rest element must be last")
			}
			break
		}
		if !p.match(Comma) || p.token().Kind == RBracket {
			break
		}
	}
	if _, err := p.expect(RBracket, "P53 ArrayPattern"); err != nil {
		return Pattern{}, err
	}
	pattern.Span = p.span(start)
	return pattern, nil
}

// P54. Every array element is a pattern. P55 adds the rest form and keeps it last.
func (p *parser) readPatternElement() (Pattern, *Diagnostic) {
	if p.token().Kind == Ellipsis {
		return p.readRestPattern()
	}
	return p.readPattern()
}

// P55. `..._` states the length and binds nothing, which is how a program reads
// a shape it does not need the tail of.
func (p *parser) readRestPattern() (Pattern, *Diagnostic) {
	start := p.take() // ...
	token := p.token()
	switch token.Kind {
	case LowerName:
		p.pos++
		binding := p.binding(token)
		return Pattern{Kind: RestPattern, Span: p.span(start), Binding: &binding}, nil
	case Discard:
		p.pos++
		return Pattern{Kind: RestPattern, Span: p.span(start)}, nil
	}
	return Pattern{}, p.fail("P55 RestPattern", "write a name or _ after ...")
}

func (p *parser) readPatternField() (PatternField, *Diagnostic) {
	field, err := p.readFieldName("P57 FieldPattern")
	if err != nil {
		return PatternField{}, err
	}
	if field.Kind == LowerName && (p.token().Kind == Comma || p.token().Kind == RBrace) {
		return PatternField{Span: p.span(field), Name: field.Text, Binding: p.binding(field)}, nil
	}
	if _, err = p.expect(Colon, "P57 FieldPattern"); err != nil {
		return PatternField{}, err
	}
	value, err := p.readPattern()
	if err != nil {
		return PatternField{}, err
	}
	result := PatternField{Span: Span{field.Span.Start, value.Span.End}, Name: field.Text}
	if value.Kind == VariablePattern {
		result.Binding = *value.Binding
	} else {
		result.Pattern = &value
	}
	return result, nil
}

// All comma-delimited productions permit an empty list and one trailing comma.
// The item reader supplies the production-specific content and diagnostics.
func readItems[T any](p *parser, close Kind, production string, read func() (T, *Diagnostic)) ([]T, *Diagnostic) {
	var items []T
	if p.match(close) {
		return items, nil
	}
	for {
		item, err := read()
		if err != nil {
			return nil, err
		}
		items = append(items, item)
		if !p.match(Comma) || p.token().Kind == close {
			break
		}
	}
	if _, err := p.expect(close, production); err != nil {
		return nil, err
	}
	return items, nil
}

func (p *parser) checkAnnotations() {
	seen := map[string]annotation{}
	for _, check := range p.annotations {
		if prior, ok := seen[check.name]; ok && (!check.inline || !prior.inline) {
			p.diagnostics = append(p.diagnostics, *located(p.name, p.source, check.token, "P17/P17a annotation check", "write the binding's type only once"))
		}
		seen[check.name] = check
	}
}

// recover resumes at a later declaration head that starts a line at or left of the
// anchor declaration's column. A head inside a bracket the anchor left open is not a
// declaration: the bracket's contents are fields, arms or inner bindings. So the
// depth is counted from the anchor, and a head counts only at depth zero, like
// rustc's parser skips a balanced block when it recovers
// (https://rustc-dev-guide.rust-lang.org/the-parser.html). start is the failed
// attempt's first token; recovery always consumes at least that token.
func (p *parser) recover(anchor, start int) {
	at := p.tokens[anchor].Span.Start
	if p.pos <= start {
		p.pos = start + 1
	}
	depth := 0
	for i := anchor; i < p.pos; i++ {
		depth = bracketDepth(depth, p.tokens[i].Kind)
	}
	for p.token().Kind != EOF {
		tok := p.token()
		if depth == 0 && tok.Span.Start.Line > at.Line && tok.Span.Start.Column <= at.Column && p.declarationHead() {
			return
		}
		depth = bracketDepth(depth, tok.Kind)
		p.pos++
	}
}

// startsLine reports whether token i is the first token on its line.
func startsLine(tokens []Token, i int) bool {
	return i == 0 || tokens[i-1].Span.End.Line < tokens[i].Span.Start.Line
}

// closesAfter reports whether the opener at tokens[open] has a matching closer. The
// first point where the depth returns to zero is that closer, since brackets nest.
func closesAfter(tokens []Token, open int) bool {
	depth := 0
	for _, tok := range tokens[open:] {
		depth = bracketDepth(depth, tok.Kind)
		if depth == 0 {
			return true
		}
	}
	return false
}

// bracketDepth is the open-bracket depth after a token of kind. An unmatched
// closer leaves the depth at zero, so a stray closer cannot hide later heads.
func bracketDepth(depth int, kind Kind) int {
	switch kind {
	case LParen, LBrace, LBracket:
		return depth + 1
	case RParen, RBrace, RBracket:
		if depth > 0 {
			return depth - 1
		}
	}
	return depth
}

func (p *parser) declarationHead() bool {
	switch p.token().Kind {
	case Service, Type, Error, Main, Let, Import, Pub:
		return true
	case LowerName:
		return p.peek(1).Kind == Assign || p.peek(1).Kind == Colon || p.peek(1).Kind == Bind || isKeywordHead(p.token(), testKeyword, p.peek(1)) || isKeywordHead(p.token(), rejectsKeyword, p.peek(1))
	}
	return false
}

func (p *parser) fresh() types.Var {
	p.next++
	return types.Var{Name: p.name + "/term/" + strconv.Itoa(p.next), Level: 1}
}

func (p *parser) annotationVar(name string) types.Var {
	return types.Var{Name: p.name + "/annotation/" + strconv.Itoa(p.scope) + "/" + name, Level: 1}
}
func (p *parser) binding(token Token) Binding {
	return Binding{Span: token.Span, Name: token.Text, Type: p.fresh()}
}
func (p *parser) info(start, end Position) ExprInfo {
	return ExprInfo{Span: Span{start, end}, Type: p.fresh()}
}
func (p *parser) span(start Token) Span { return Span{start.Span.Start, p.previous().Span.End} }
func (p *parser) mark() checkpoint      { return checkpoint{p.pos, p.next, len(p.unions), len(p.splits)} }
func (p *parser) restore(mark checkpoint) {
	p.pos = mark.pos
	p.next = mark.next
	p.unions = p.unions[:mark.unions]
	for len(p.splits) > mark.splits {
		last := p.splits[len(p.splits)-1]
		p.tokens[last.pos] = last.token
		p.splits = p.splits[:len(p.splits)-1]
	}
}

// atAngle reports whether the next token closes an angle list. The lexer reads
// a longest match, so `>=` closes one when the equals sign follows at once, as in
// `type T<a>= | Leaf`.
func (p *parser) atAngle() bool {
	kind := p.token().Kind
	return kind == Greater || kind == GreaterEqual
}

// closeAngle consumes the closing angle of P14a or P24. A `>=` token is split in
// place: its first character closes the list and the token becomes the `=` the
// declaration needs. Types and expressions are separate nonterminals, so no
// expression is ever read through a split token. A restore undoes the split.
//
// Prior art: rustc splits `>>`, `>=` and `>>=` when it expects a closing `>` of
// generic arguments, and javac splits `>>` and `>>>` the same way. Here only
// `>=` can arise, because the language has no shift operator.
func (p *parser) closeAngle() bool {
	switch token := p.token(); token.Kind {
	case Greater:
		p.pos++
		return true
	case GreaterEqual:
		p.splits = append(p.splits, split{p.pos, token})
		start := token.Span.Start
		start.Offset++
		start.Column++
		p.tokens[p.pos] = Token{Kind: Assign, Text: "=", Span: Span{start, token.Span.End}}
		return true
	}
	return false
}
func (p *parser) token() Token            { return p.tokens[p.pos] }
func (p *parser) peek(distance int) Token { return p.tokens[min(p.pos+distance, len(p.tokens)-1)] }
func (p *parser) previous() Token         { return p.tokens[max(0, p.pos-1)] }
func (p *parser) take() Token {
	token := p.token()
	if token.Kind != EOF {
		p.pos++
	}
	return token
}
func (p *parser) match(kind Kind) bool {
	if p.token().Kind != kind {
		return false
	}
	p.pos++
	return true
}
func (p *parser) expect(kind Kind, production string) (Token, *Diagnostic) {
	if p.token().Kind != kind {
		diagnostic := p.fail(production, "use "+kind.String()+" here")
		previous := p.previous()
		if p.pos > 0 && p.token().Span.Start.Line > previous.Span.End.Line {
			// The construct could have continued through the previous token, so anchor
			// a missing-token diagnostic there while retaining the found token's text.
			end := previous.Span.End
			diagnostic.Token.Span = Span{Start: end, End: end}
			diagnostic.SourceLine = located(p.name, p.source, Token{Span: diagnostic.Token.Span}, production, diagnostic.Message).SourceLine
		}
		return Token{}, diagnostic
	}
	if err := p.refuseSelf(p.token()); err != nil {
		return Token{}, err
	}
	return p.take(), nil
}
func (p *parser) fail(production, message string) *Diagnostic {
	return located(p.name, p.source, p.token(), production, message)
}
func (p *parser) failAt(token Token, production, message string) *Diagnostic {
	return located(p.name, p.source, token, production, message)
}

func (p *parser) tokenInSpan(kind Kind, span Span) (Token, bool) {
	for _, token := range p.tokens {
		if token.Kind == kind && token.Span.Start.Offset >= span.Start.Offset && token.Span.End.Offset <= span.End.Offset {
			return token, true
		}
	}
	return Token{}, false
}

// failIn reports a failure at the first token of an expression already read, so a
// refused construct is pointed at where it starts and not at the token after it.
func (p *parser) failIn(expr Expr, production, message string) *Diagnostic {
	start := expr.Info().Span.Start.Offset
	for _, token := range p.tokens {
		if token.Span.Start.Offset == start {
			return p.failAt(token, production, message)
		}
	}
	return p.fail(production, message)
}

func (p *parser) enter(production string) *Diagnostic {
	if p.depth >= maxNesting {
		return p.fail(production, "nesting exceeds the safe parser depth")
	}
	p.depth++
	return nil
}
func (p *parser) leave() { p.depth-- }

// readTypedPattern reads P60 after its name or `_`: a colon, then a SimpleType.
// A SimpleType has no arrow and no bare union, so the arm's `->`, an
// or-pattern's `|` and a guard's `if` each end the pattern.
func (p *parser) readTypedPattern(start Token, binding *Binding) (Pattern, *Diagnostic) {
	if err := p.enter("P60 TypedPattern"); err != nil {
		return Pattern{}, err
	}
	defer p.leave()
	p.pos++
	typ, err := p.readSimpleType(false)
	if err != nil {
		return Pattern{}, err
	}
	pattern := Pattern{Kind: TypedPattern, Binding: binding, Type: typ, Span: p.span(start)}
	if binding != nil {
		pattern.Name = binding.Name
	}
	return pattern, nil
}

// readRequirementUnion reads R written as a union of more than one part, `Clock |
// Console | r` (design.md#r-is-written-as-a-union). Each module is written by the
// namespace name the file imports it under, and a row variable, if any, is the last
// part. A service label has no place in a union: it is written in braces as the
// whole R until `service` is deleted. A capital name that no import makes a
// namespace is the checker's to refuse (grammar.md S15).
func (p *parser) readRequirementUnion() (types.Type, *Diagnostic) {
	var entries []types.Entry
	var tail types.Type = types.RowEmpty{}
	for {
		token := p.token()
		if token.Kind == LowerName {
			var err *Diagnostic
			if tail, err = p.readRowTail(entries); err != nil {
				return nil, err
			}
			if p.token().Kind == Pipe {
				return nil, p.fail("P24 AppType", "a row variable is the last part of R")
			}
			break
		}
		if token.Kind != UpperName {
			return nil, p.failAt(token, "P24 AppType", "a part of a union R is a module, written by the namespace name its file imports it under, or a row variable last; a service label is written in braces as the whole R")
		}
		p.pos++
		entries = append(entries, types.Entry{Label: token.Text, Type: types.ModuleLabel(token.Text)})
		if !p.match(Pipe) {
			break
		}
	}
	for i := len(entries) - 1; i >= 0; i-- {
		tail = types.Member(entries[i].Label, entries[i].Type, tail)
	}
	return types.Record(tail), nil
}
