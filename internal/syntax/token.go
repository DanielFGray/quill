// Package syntax reads Quill source into typed terms without checking programs.
package syntax

// Token identifies a source token without interpreting a literal's value.
type Token struct {
	Kind Kind
	Text string
	Span Span
}

// Position names a point in the source file File. Offsets are only meaningful
// in that file, so a checker reads a span's text only from the file it names.
type Position struct {
	File   string
	Offset int
	Line   int
	Column int
}

// Span uses byte offsets for slicing and one-based rune columns for diagnostics.
type Span struct{ Start, End Position }

type Kind uint8

const (
	EOF Kind = iota
	Invalid
	LowerName
	UpperName
	IntLit
	FloatLit
	StringLit
	Service
	Default
	Type
	Alias
	Error
	Main
	Let
	Rec
	Bounded
	Stacksafe
	In
	If
	Then
	Else
	Import
	Pub
	Protocol
	Implement
	Requires
	Do
	Provide
	Match
	Where
	And
	Or
	Not
	True
	False
	Effect
	Never
	Int
	String
	Bool
	Float
	Unit
	Bytes
	LParen
	RParen
	LBrace
	RBrace
	LBracket
	RBracket
	Comma
	Semicolon
	Dot
	Ellipsis
	Colon
	Pipe
	Assign
	Bind
	Arrow
	FatArrow
	Star
	Slash
	Percent
	Plus
	Minus
	Concat
	Equal
	NotEqual
	Less
	LessEqual
	Greater
	GreaterEqual
	// DotDot is the closed range operator: `0..n` reads a lazy sequence 0 to n-1
	// (P37h). It is its own token so the lexer's longest match does not read a
	// range as two dots or half a spread.
	DotDot
	// Discard is the underscore that `..._` writes. It is a token of its own
	// because P3 has no name that starts with an underscore, and a name that did
	// would be writable everywhere a LowerName is.
	Discard
	// PipeArrow is `|>`. It is a token of its own so the pipe never reads as a
	// union's `|` followed by a `>` (design.md#pipe).
	PipeArrow
)

func (k Kind) String() string {
	switch k {
	case EOF:
		return "end of file"
	case Invalid:
		return "invalid token"
	case LowerName:
		return "LowerName"
	case UpperName:
		return "UpperName"
	case IntLit:
		return "IntLit"
	case FloatLit:
		return "FloatLit"
	case StringLit:
		return "StringLit"
	case Discard:
		return "_"
	}
	for text, kind := range vocabulary {
		if kind == k {
			return text
		}
	}
	return "unknown token"
}

var vocabulary = map[string]Kind{
	"service": Service, "default": Default, "type": Type, "alias": Alias, "error": Error, "main": Main,
	"let": Let, "rec": Rec, "bounded": Bounded, "stacksafe": Stacksafe, "in": In, "if": If, "then": Then, "else": Else,
	"import": Import, "pub": Pub,
	"protocol": Protocol, "implement": Implement, "requires": Requires,
	"do": Do, "provide": Provide, "match": Match, "where": Where, "and": And, "or": Or, "not": Not,
	"true": True, "false": False,
	"Effect": Effect, "never": Never, "int": Int, "string": String,
	"bool": Bool, "float": Float, "unit": Unit, "bytes": Bytes,
	"(": LParen, ")": RParen, "{": LBrace, "}": RBrace,
	"[": LBracket, "]": RBracket, ",": Comma, ";": Semicolon, ".": Dot, "...": Ellipsis, ":": Colon, "|": Pipe,
	"..": DotDot,
	"=":  Assign, "<-": Bind, "->": Arrow, "=>": FatArrow, "*": Star, "/": Slash, "%": Percent,
	"+": Plus, "-": Minus, "++": Concat, "==": Equal, "!=": NotEqual,
	"<": Less, "<=": LessEqual, ">": Greater, ">=": GreaterEqual, "|>": PipeArrow,
}
