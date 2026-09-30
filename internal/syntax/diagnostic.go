package syntax

import (
	"fmt"
	"strconv"
	"strings"
)

// Diagnostic preserves the offending token and its whole source line.
type Diagnostic struct {
	File       string
	Token      Token
	Production string
	Message    string
	SourceLine string
}

func (d Diagnostic) Error() string {
	found := strconv.Quote(d.Token.Text)
	if d.Token.Kind == EOF {
		found = "end of file"
	}
	return fmt.Sprintf("%s:%d:%d: expected %s, found %s (%s): %s\n%s\n%s^",
		d.File, d.Token.Span.Start.Line, d.Token.Span.Start.Column,
		d.Production, found, d.Token.Kind, d.Message, d.SourceLine,
		strings.Repeat(" ", d.Token.Span.Start.Column-1))
}

func located(file, source string, token Token, production, message string) *Diagnostic {
	offset := token.Span.Start.Offset
	start := strings.LastIndexByte(source[:offset], '\n') + 1
	end := strings.IndexByte(source[offset:], '\n')
	if end < 0 {
		end = len(source)
	} else {
		end += offset
	}
	return &Diagnostic{File: file, Token: token, Production: production, Message: message, SourceLine: source[start:end]}
}
