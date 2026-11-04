package emit

import (
	"encoding/json"
	"sort"
	"strings"
	"unicode/utf8"

	"quill/internal/syntax"
)

// Origin is the Quill module an emission came from. With it, EmitModule records a
// source map; without it, nothing is recorded.
//
// Source is the module's text, which the map needs because a Quill span counts
// columns in runes and the map counts them in UTF-16 code units. Declarations
// holds the declaration span of each binding the module declares, which the
// checker's Binding does not keep.
type Origin struct {
	Name         string
	Source       string
	Declarations map[string]syntax.Span
}

// SourceMap is a version 3 source map (ECMA-426) for one emitted module. Lines and
// columns are 0-based. Both the generated and the original column count UTF-16
// code units, as that specification defines them and as JavaScript consumers
// index strings; a Quill span's own column counts runes, so the writer converts.
type SourceMap struct {
	Version        int      `json:"version"`
	Sources        []string `json:"sources"`
	SourcesContent []string `json:"sourcesContent"`
	Names          []string `json:"names"`
	Mappings       string   `json:"mappings"`
}

// JSON is the map as the text a consumer parses.
func (m SourceMap) JSON() string {
	out, err := json.Marshal(m)
	if err != nil {
		// Every field is a string, a slice of strings or an int.
		panic("emit: source map is not serialisable: " + err.Error())
	}
	return string(out)
}

// writer accumulates the emitted text and knows the line and column it has reached,
// so a mapping is recorded where the text is written and never recovered from the
// output afterwards. Its text is the emission, byte for byte, whether or not an
// origin is set.
type writer struct {
	text   strings.Builder
	line   int // 0-based line of the next byte written
	col    int // 0-based UTF-16 column of the next byte written
	origin *originIndex
	marks  []mark
}

// mark says the text written from this generated position on came from this
// original position.
type mark struct {
	line, col       int
	srcLine, srcCol int
}

func newWriter(origin *Origin) *writer {
	w := &writer{}
	if origin != nil {
		w.origin = indexOrigin(*origin)
	}
	return w
}

// str writes s. A newline moves to the next line; a character outside the Basic
// Multilingual Plane is two UTF-16 code units wide.
func (w *writer) str(s string) {
	w.text.WriteString(s)
	for _, r := range s {
		switch {
		case r == '\n':
			w.line++
			w.col = 0
		case r >= 0x10000:
			w.col += 2
		default:
			w.col++
		}
	}
}

// atColumn maps span to a generated column on the current line, for text
// assembled ahead of the writer's position.
func (w *writer) atColumn(span syntax.Span, col int) {
	w.atLineColumn(span, w.line, col)
}

func (w *writer) atLineColumn(span syntax.Span, line, col int) {
	if w.origin == nil || span.Start.Line < 1 {
		return
	}
	srcLine, srcCol, ok := w.origin.position(span.Start)
	if !ok {
		return
	}
	w.append(mark{line: line, col: col, srcLine: srcLine, srcCol: srcCol})
}

// replaceAtLineColumn changes the source location for text already marked at a
// generated position. A parent declaration can be rendered after its child value
// has marked the same position during ahead-of-time string construction.
func (w *writer) replaceAtLineColumn(span syntax.Span, line, col int) {
	if w.origin == nil || span.Start.Line < 1 {
		return
	}
	srcLine, srcCol, ok := w.origin.position(span.Start)
	if !ok {
		return
	}
	for i := range w.marks {
		if w.marks[i].line == line && w.marks[i].col == col {
			w.marks[i].srcLine = srcLine
			w.marks[i].srcCol = srcCol
			return
		}
	}
	w.append(mark{line: line, col: col, srcLine: srcLine, srcCol: srcCol})
}

// scratch returns an empty writer that records against the same origin. The
// index is read-only, so it is shared: building it scans the whole source, and a
// scratch writer is made once per top-level binding.
func (w *writer) scratch() *writer { return &writer{origin: w.origin} }

// appendMarksFrom takes over another writer's marks, shifted down by
// lineOffset generated lines. Emission writes a module's body into a scratch
// writer first, because the import block above it is only known afterwards;
// this is how those marks reach the module's own map.
func (w *writer) appendMarksFrom(other *writer, lineOffset int) {
	if other == nil || len(other.marks) == 0 {
		return
	}
	for _, m := range other.marks {
		m.line += lineOffset
		w.marks = append(w.marks, m)
	}
	sort.SliceStable(w.marks, func(i, j int) bool {
		if w.marks[i].line != w.marks[j].line {
			return w.marks[i].line < w.marks[j].line
		}
		return w.marks[i].col < w.marks[j].col
	})
}

// at maps span to the writer's current position, which is where the text
// written next begins.
func (w *writer) at(span syntax.Span) {
	w.atColumn(span, w.col)
}

// append adds a mark, replacing an earlier one at the same generated position:
// the later call names the finer node, because a parent marks its position
// before its child writes text there.
func (w *writer) append(m mark) {
	if n := len(w.marks); n > 0 && w.marks[n-1].line == m.line && w.marks[n-1].col == m.col {
		w.marks[n-1] = m
		return
	}
	w.marks = append(w.marks, m)
}

func (w *writer) sourceMap() *SourceMap {
	if w.origin == nil {
		return nil
	}
	return &SourceMap{
		Version:        3,
		Sources:        []string{w.origin.name},
		SourcesContent: []string{w.origin.source},
		Names:          []string{},
		Mappings:       encodeMappings(w.marks),
	}
}

// originIndex converts a Quill position to the map's own units.
type originIndex struct {
	name, source string
	lineStarts   []int // byte offset where each 0-based line begins
	declarations map[string]syntax.Span
}

func indexOrigin(o Origin) *originIndex {
	idx := &originIndex{name: o.Name, source: o.Source, lineStarts: []int{0}, declarations: o.Declarations}
	for i := 0; i < len(o.Source); i++ {
		if o.Source[i] == '\n' {
			idx.lineStarts = append(idx.lineStarts, i+1)
		}
	}
	return idx
}

// position is the 0-based line and UTF-16 column of p. Quill's line is one-based
// and its offset counts bytes, so the column is the UTF-16 length of the bytes
// between the line's start and the offset.
func (o *originIndex) position(p syntax.Position) (line, col int, ok bool) {
	line = p.Line - 1
	if line < 0 || line >= len(o.lineStarts) {
		return 0, 0, false
	}
	start := o.lineStarts[line]
	if p.Offset < start || p.Offset > len(o.source) {
		return 0, 0, false
	}
	return line, utf16Len(o.source[start:p.Offset]), true
}

func utf16Len(s string) int {
	n := 0
	for len(s) > 0 {
		r, size := utf8.DecodeRuneInString(s)
		s = s[size:]
		if r >= 0x10000 {
			n += 2
		} else {
			n++
		}
	}
	return n
}

// encodeMappings is the "mappings" field: generated lines separated by ";",
// segments by ",", each segment four base64 VLQ fields written as deltas. The
// generated column restarts at each line; the source index, line and column carry
// across lines. The marks arrive in generated order, because text is only
// appended.
func encodeMappings(marks []mark) string {
	var out strings.Builder
	line, genCol, srcLine, srcCol := 0, 0, 0, 0
	for i, m := range marks {
		if i > 0 && (m.line < marks[i-1].line || (m.line == marks[i-1].line && m.col <= marks[i-1].col)) {
			panic("emit: source map marks out of order")
		}
		for ; line < m.line; line++ {
			out.WriteByte(';')
			genCol = 0
		}
		if i > 0 && marks[i-1].line == m.line {
			out.WriteByte(',')
		}
		vlq(&out, m.col-genCol)
		vlq(&out, 0) // the one source
		vlq(&out, m.srcLine-srcLine)
		vlq(&out, m.srcCol-srcCol)
		genCol, srcLine, srcCol = m.col, m.srcLine, m.srcCol
	}
	return out.String()
}

const base64Digits = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/"

// vlq writes n as a base64 VLQ: the sign in the lowest bit, then five bits per
// digit, low bits first, the sixth bit of a digit set when more digits follow.
func vlq(out *strings.Builder, n int) {
	v := n << 1
	if n < 0 {
		v = (-n << 1) | 1
	}
	for {
		digit := v & 31
		v >>= 5
		if v > 0 {
			digit |= 32
		}
		out.WriteByte(base64Digits[digit])
		if v == 0 {
			return
		}
	}
}
