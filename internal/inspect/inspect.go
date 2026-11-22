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
//   - files: input files in input order, followed by embedded imports that were
//     not supplied by the caller. Each has a source name and an output module name,
//     followed by
//     parse: the syntax tree as Nodes. An expression Node carries the type the
//     parser gave it, so a hole prints as a type variable.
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
//     types also has left and right, printed. A panic anywhere in the phases
//     becomes one diagnostic with phase "internal": no file, the zero span, and
//     a message holding "the compiler crashed: <panic value>" followed by the Go
//     stack. Its Result holds one empty FileResult per input, so a caller that
//     always reads files and diagnostics keeps working after a crash.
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
	"fmt"
	"maps"
	"path/filepath"
	"runtime/debug"

	"quill/internal/checker"
	"quill/internal/emit"
	"quill/internal/modulepath"
	"quill/internal/syntax"
)

// Input is the request.
type Input struct {
	Files   []SourceFile `json:"files"`
	Runtime string       `json:"runtime"`
	// Tests selects a test build: each file's emitted module also exports its
	// test declarations. A production build leaves it false.
	Tests bool `json:"tests,omitempty"`
	// Checked selects a checked build: each demand the checker discharged is also
	// asserted at run time. A production build leaves it false.
	Checked bool `json:"checked,omitempty"`
	// CheckInt checks int arithmetic results in emitted modules.
	CheckInt bool `json:"checkInt,omitempty"`
	// Entries selects a build for a runner that picks a binding: each emitted module
	// also exports $entry (design.md#run-entry). A production build leaves it false.
	Entries bool `json:"entries,omitempty"`
	// Host is the host the emitted modules run in, and the one place a caller sets it.
	// The playground sends "browser", which refuses a module that needs a server host
	// (S29); left out, it is a server host, node or bun.
	Host checker.Host `json:"host,omitempty"`
	// CoreSource replaces the embedded core's source for one compile. It is
	// process-local: a JSON request cannot carry it.
	CoreSource string `json:"-"`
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
	// Obligations lists every result fact a module states by `assume`, in file order
	// (design.md#assume).
	Obligations []Obligation `json:"obligations,omitempty"`
}

// FileResult is everything known about one module.
type FileResult struct {
	Name string `json:"name"`
	// Module is the JavaScript path relative to the output root. Source identities
	// stay in Name, including absolute file names and embedded import names.
	Module       string         `json:"module"`
	Parse        *Node          `json:"parse,omitempty"`
	Checked      *Node          `json:"checked,omitempty"`
	Bindings     []Binding      `json:"bindings"`
	PublicRow    *CapabilityRow `json:"publicRow,omitempty"`
	Requirements *CapabilityRow `json:"requirements,omitempty"`
	Emitted      string         `json:"emitted,omitempty"`
	SourceMap    string         `json:"sourceMap,omitempty"`
}

// Compile runs every phase over in. It never fails: a problem in the source is
// a Diagnostic in the Result, and a panic anywhere in the phases becomes one
// too, so one bad input cannot end the process for its caller.
func Compile(in Input) Result {
	result := recovered(in, compile)
	for i := range result.Diagnostics {
		result.Diagnostics[i].Text = Render(result.Diagnostics[i:i+1], in.Files)
	}
	return result
}

// recovered runs one compile step and turns a panic into a Result. It takes the
// step as a parameter so the recovery is testable against a step that panics,
// which no compiler would do on demand and a test-only hook in the compiler
// could not do honestly.
//
// A panic stops the WASM build's Go program: every later compile in a browser
// page then fails with "Go program has already exited". A Result is what every
// consumer already reads, so a crash comes back as a Diagnostic and not as a
// second error channel. The named result is what lets the deferred recover hand
// a value back at all.
func recovered(in Input, step func(Input) Result) (result Result) {
	defer func() {
		if value := recover(); value != nil {
			result = crashResult(in, value)
		}
	}()
	return step(in)
}

// crashResult is the Result for a panicking compile: one Diagnostic naming the
// crash, and one empty FileResult per input so consumers keep the shape they
// always read. The Go stack is in the message because a Diagnostic has no other
// field for it.
func crashResult(in Input, value any) Result {
	files := make([]FileResult, len(in.Files))
	for i, f := range in.Files {
		files[i] = FileResult{Name: f.Name, Bindings: []Binding{}}
	}
	diagnostic := Diagnostic{Phase: PhaseInternal, Message: panicMessage(value)}
	if refusal, ok := value.(emit.Unlowerable); ok {
		diagnostic.File = refusal.File
		diagnostic.Span = spanOf(refusal.Span)
	}
	return Result{Files: files, Diagnostics: []Diagnostic{diagnostic}}
}

// panicMessage is the diagnostic text for a panic. A refusal is named work the
// emitter does not do yet, so its reason is the whole message. Any other panic is
// a defect, and it keeps the Go stack.
func panicMessage(value any) string {
	if refusal, ok := value.(emit.Unlowerable); ok {
		return refusal.Reason
	}
	return fmt.Sprintf("the compiler crashed: %v\n\n%s", value, debug.Stack())
}

// compile is the real body of Compile, separated so recovered can wrap it.
func compile(in Input) Result {
	result, _, refused := assemble(in)
	if len(refused) > 0 {
		return crashResult(in, refused[0])
	}
	return result
}

// assemble is the compile phases over in. It returns the Result, the gaps of the program,
// and the checked refusals, which compile turns into a diagnostic and CountGaps counts.
func assemble(in Input) (Result, Gaps, []emit.Unlowerable) {
	var gaps Gaps
	var refused []emit.Unlowerable
	unfollowed := map[string]int{}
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
		return result, gaps, nil
	}
	parsed = modulepath.WithEmbedded(parsed)
	for len(result.Files) < len(parsed) {
		file := parsed[len(result.Files)]
		result.Files = append(result.Files, FileResult{Name: file.Name, Parse: parseTree(file), Bindings: []Binding{}})
	}
	names := make([]string, len(parsed))
	for i, file := range parsed {
		names[i] = file.Name
	}
	outputs, err := modulepath.OutputNames(names)
	if err != nil {
		result.Diagnostics = append(result.Diagnostics, Diagnostic{Phase: PhaseCheck, Message: err.Error()})
		return result, gaps, nil
	}

	config := checker.Config{CoreSource: in.CoreSource, Host: in.Host}
	programs, diags := config.CheckAll(parsed)
	for _, d := range diags {
		result.Diagnostics = append(result.Diagnostics, checkDiagnostic(d))
	}
	for i, file := range parsed {
		program := programs[filepath.Clean(file.Name)]
		if program == nil {
			continue
		}
		fr := &result.Files[i]
		fr.Module = modulepath.Stem(outputs[file.Name]) + ".js"
		spans := declarationSpans(file)
		p := printer{modules: program.Modules}
		fr.Checked = p.checkedTree(file, program, spans)
		fr.Bindings = p.bindingsOf(program, spans)
		for _, o := range program.Obligations {
			result.Obligations = append(result.Obligations, Obligation{File: file.Name, Binding: o.Binding, Member: o.Member, Fact: o.Fact, Span: spanOf(o.Span)})
		}
		fr.PublicRow = p.capabilityRow(program.PublicRow)
		fr.Requirements = p.capabilityRow(program.Requirements)
		gaps.Assume += program.Assumptions()
		gaps.ForeignTrust += program.ForeignTrusted()
		maps.Copy(unfollowed, program.UnfollowedApplications)
		if len(diags) == 0 {
			origin := emit.Origin{Name: file.Name, Source: file.Source, Declarations: spans}
			module := emit.EmitModule(program, in.Runtime, origin, emit.Options{
				Tests: in.Tests, Checked: in.Checked, CheckInt: in.CheckInt, Entries: in.Entries,
			})
			fr.Emitted = module.JS
			fr.SourceMap = module.Map.JSON()
			refused = append(refused, module.Refused...)
		}
	}
	for _, count := range unfollowed {
		gaps.OpaqueApplication += count
	}
	gaps.CheckedRefused = len(refused)
	return result, gaps, refused
}
