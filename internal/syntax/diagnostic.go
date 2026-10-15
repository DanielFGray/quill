package syntax

import (
	"fmt"
	"strconv"
	"strings"
)

// Diagnostic preserves the offending token and its whole source line. Related,
// when set, is a second place the error is about, such as the opener of a
// delimiter that is never closed.
type Diagnostic struct {
	File       string
	Token      Token
	Production string
	Message    string
	SourceLine string
	Related    *Related
}

// Related is a second location a Diagnostic points at, with its own source line.
type Related struct {
	Token      Token
	Message    string
	SourceLine string
}

func (d Diagnostic) Error() string {
	found := strconv.Quote(d.Token.Text)
	if d.Token.Kind == EOF {
		found = "end of file"
	}
	out := fmt.Sprintf("%s:%d:%d: expected %s, found %s (%s): %s\n%s\n%s",
		d.File, d.Token.Span.Start.Line, d.Token.Span.Start.Column,
		d.Production, found, d.Token.Kind, d.Message, d.SourceLine, caret(d.Token))
	if r := d.Related; r != nil {
		out += fmt.Sprintf("\n%s:%d:%d: %s\n%s\n%s",
			d.File, r.Token.Span.Start.Line, r.Token.Span.Start.Column,
			r.Message, r.SourceLine, caret(r.Token))
	}
	return out
}

// caret points at the start column of a token, under its source line.
func caret(token Token) string {
	return strings.Repeat(" ", token.Span.Start.Column-1) + "^"
}

func located(file, source string, token Token, production, message string) *Diagnostic {
	return &Diagnostic{File: file, Token: token, Production: production, Message: message, SourceLine: sourceLineAt(source, token.Span.Start.Offset)}
}

func relatedAt(source string, token Token, message string) *Related {
	return &Related{Token: token, Message: message, SourceLine: sourceLineAt(source, token.Span.Start.Offset)}
}

// sourceLineAt returns the line that holds offset, without its newline.
func sourceLineAt(source string, offset int) string {
	start := strings.LastIndexByte(source[:offset], '\n') + 1
	end := strings.IndexByte(source[offset:], '\n')
	if end < 0 {
		end = len(source)
	} else {
		end += offset
	}
	return source[start:end]
}
