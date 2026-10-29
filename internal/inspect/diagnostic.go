package inspect

import (
	"fmt"

	"quill/internal/checker"
	"quill/internal/syntax"
	"quill/internal/types"
)

// Phase names the compiler phase that reported a Diagnostic.
const (
	PhaseParse    = "parse"
	PhaseCheck    = "check"
	PhaseInternal = "internal"
)

// Diagnostic is one parse or check error, or a recovered panic. Left and Right
// are the two types a check diagnostic failed to unify; they are empty otherwise.
// Related is the second place a parse diagnostic is about, such as an unclosed
// opener; it is nil otherwise.
//
// An "internal" diagnostic names no file and carries the zero Span, because a
// crash is not attributable to one input. Its Message holds the panic value and
// the Go stack, which is the only place that information can survive: there is no
// second field for it, and a long message beats a second shape to keep in step
// with the TypeScript contract.
type Diagnostic struct {
	Phase   string `json:"phase"`
	File    string `json:"file"`
	Span    Span   `json:"span"`
	Message string `json:"message"`
	Text    string `json:"text"`
	// Source quotes a core or prelude diagnostic; see checker.Diagnostic.Source.
	Source  string   `json:"-"`
	Left    string   `json:"left,omitempty"`
	Right   string   `json:"right,omitempty"`
	Related *Related `json:"related,omitempty"`
}

// Related is a second source location a Diagnostic names, with its own message.
type Related struct {
	Span    Span   `json:"span"`
	Message string `json:"message"`
}

// Span is a source range. Start is inclusive and End is exclusive.
type Span struct {
	Start Position `json:"start"`
	End   Position `json:"end"`
}

// Position is a point in a source file.
type Position struct {
	Line   int `json:"line"`
	Col    int `json:"col"`
	Offset int `json:"offset"`
}

func spanOf(s syntax.Span) Span {
	return Span{Start: positionOf(s.Start), End: positionOf(s.End)}
}

func positionOf(p syntax.Position) Position {
	return Position{Line: p.Line, Col: p.Column, Offset: p.Offset}
}

func parseDiagnostic(d syntax.Diagnostic) Diagnostic {
	out := Diagnostic{
		Phase:   PhaseParse,
		File:    d.File,
		Span:    spanOf(d.Token.Span),
		Message: "expected " + d.Production + ": " + d.Message,
	}
	if r := d.Related; r != nil {
		out.Related = &Related{Span: spanOf(r.Token.Span), Message: r.Message}
	}
	return out
}

func checkDiagnostic(d checker.Diagnostic) Diagnostic {
	out := Diagnostic{Phase: PhaseCheck, File: d.File, Span: spanOf(d.Span), Message: d.Message, Source: d.Source}
	if d.Left != nil {
		out.Left = types.Print(d.Left)
	}
	if d.Right != nil {
		out.Right = types.Print(d.Right)
	}
	return out
}

// Obligation is one result fact a module states by `assume` without proof
// (design.md#assume): where, in which binding and member, and which fact.
type Obligation struct {
	File    string `json:"file"`
	Binding string `json:"binding"`
	Member  string `json:"member,omitempty"`
	Fact    string `json:"fact"`
	Span    Span   `json:"span"`
}

// Text is the obligation as `quill check` lists it: the location, then the stated result.
func (o Obligation) Text() string {
	what := o.Binding
	if o.Member != "" {
		what += "." + o.Member
	}
	return fmt.Sprintf("%s:%d:%d: assumed: %s states %s", o.File, o.Span.Start.Line, o.Span.Start.Col, what, o.Fact)
}
