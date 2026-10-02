// Package inspect is the bridge between the compiler and a tool that shows its
// work, such as the playground. It runs the parser, the checker and the emitter
// over a set of files and returns one JSON-serialisable Result that holds
// everything those phases know, with spans on every item so a UI can map from
// source to result and back.
//
// # Contract
//
// Compile takes an Input: { files: [{name, source}], runtime: "<specifier>" }.
// runtime is the ES import specifier the emitted modules use for the runtime.
// Files are checked together with checker.CheckAll, so imports between them
// resolve by path.
//
// A Result holds:
//
//   - files: one FileResult per input file, in input order. Each has
//     parse: the syntax tree as Nodes. An expression Node carries the type the
//     parser gave it, so a hole prints as a type variable (D16, ep-03875b).
//     checked: the checker's tree. Each top-level binding is a Node whose Type
//     is its inferred type. Its children are the checked expressions.
//     bindings: one Binding per top-level binding (main included): name, printed
//     type, Public, and, when the type is an Effect after its arrows, the split
//     Effect {A, E, R} with E as an ErrorRow and R as a CapabilityRow.
//     publicRow and requirements: the module rows, as CapabilityRow.
//     emitted: the module's JavaScript. Present only when every file in the
//     set parsed and checked clean.
//     sourceMap: the JSON text of an ECMA-426 (version 3) source map from emitted
//     to the Quill file. It is present exactly when emitted is. Its sources is the
//     file's name, its sourcesContent the Quill text, and its lines and columns
//     are 0-based UTF-16 code units, unlike a Span (see below). Every call that
//     builds Fail, CatchTag, Service or Sync, and every binding, maps to the Quill
//     node that produced it.
//     Each checked Node whose type is an Effect also carries effect: the same
//     split {A, E, R} a Binding has, with E as an ErrorRow and R as a CapabilityRow.
//   - diagnostics: every parse and check diagnostic, with phase ("parse" or
//     "check"), file, span and message. A check diagnostic that unified two
//     types also has left and right, printed.
//
// Files are checked only when every file parses. A check of a partial set would
// report an import of a broken file as missing, which is noise, so a parse
// diagnostic leaves the checked tree, bindings, rows and emitted code empty.
//
// A CapabilityRow lists capabilities by label. Each Capability lists the fields
// of its record, with the printed type, argument types and result type of each field, which is enough
// to name every host function a program needs and to generate a stub for it.
// An ErrorRow lists the tags of the error union. A non-empty Tail means the row
// is open: more tags may arrive from the caller.
//
// Spans are {start, end}, each {line, col, offset}: line and col are one-based,
// col counts runes, offset counts bytes.
package inspect

import (
	"path/filepath"

	"quill/internal/checker"
	"quill/internal/emit"
	"quill/internal/syntax"
)

// Input is the request.
type Input struct {
	Files   []SourceFile `json:"files"`
	Runtime string       `json:"runtime"`
}

// SourceFile is one module's name and text.
type SourceFile struct {
	Name   string `json:"name"`
	Source string `json:"source"`
}

// Result is the response. See the package comment.
type Result struct {
	Files       []FileResult `json:"files"`
	Diagnostics []Diagnostic `json:"diagnostics"`
}

// FileResult is everything known about one module.
type FileResult struct {
	Name         string         `json:"name"`
	Parse        *Node          `json:"parse,omitempty"`
	Checked      *Node          `json:"checked,omitempty"`
	Bindings     []Binding      `json:"bindings"`
	PublicRow    *CapabilityRow `json:"publicRow,omitempty"`
	Requirements *CapabilityRow `json:"requirements,omitempty"`
	Emitted      string         `json:"emitted,omitempty"`
	SourceMap    string         `json:"sourceMap,omitempty"`
}

// Compile runs every phase over in. It never fails: a problem in the source is
// a Diagnostic in the Result.
func Compile(in Input) Result {
	result := Result{Files: make([]FileResult, len(in.Files)), Diagnostics: []Diagnostic{}}
	parsed := make([]*syntax.File, len(in.Files))
	parseFailed := false
	for i, f := range in.Files {
		file, diags := syntax.Parse(f.Name, f.Source)
		result.Files[i] = FileResult{Name: f.Name, Bindings: []Binding{}}
		if file != nil {
			result.Files[i].Parse = parseTree(file)
		}
		for _, d := range diags {
			result.Diagnostics = append(result.Diagnostics, parseDiagnostic(d))
			parseFailed = true
		}
		parsed[i] = file
	}
	if parseFailed {
		return result
	}

	programs, diags := checker.CheckAll(parsed)
	for _, d := range diags {
		result.Diagnostics = append(result.Diagnostics, checkDiagnostic(d))
	}
	for i, file := range parsed {
		program := programs[filepath.Clean(file.Name)]
		if program == nil {
			continue
		}
		fr := &result.Files[i]
		spans := declarationSpans(file)
		fr.Checked = checkedTree(file, program, spans)
		fr.Bindings = bindingsOf(program, spans)
		fr.PublicRow = capabilityRow(program.PublicRow)
		fr.Requirements = capabilityRow(program.Requirements)
		if len(diags) == 0 {
			module := emit.EmitModule(program, in.Runtime, emit.Origin{Name: file.Name, Source: in.Files[i].Source, Declarations: spans})
			fr.Emitted = module.JS
			fr.SourceMap = module.Map.JSON()
		}
	}
	return result
}
