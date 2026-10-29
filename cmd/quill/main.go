// Command quill checks Quill modules and compiles them to JavaScript.
//
//	quill build -runtime <specifier> [-o dir] [-checked] [-check-int] entry.quill
//	quill check [-json] <entry.quill>...
//	quill test -runtime <path> <entry.quill>...
//	quill dump-syntax <entry.quill>
//
// It compiles the entry and every module it imports, found by file name beside
// it, and writes <name>.js and <name>.js.map for each into the output directory.
// The runtime specifier is written into each module's import as given, so it is
// resolved from the output directory: a relative path, an absolute path, or a
// URL the page serves. Diagnostics print as file:line:col and the exit code is 1.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"quill/internal/checker"
	"quill/internal/inspect"
	"quill/internal/modulepath"
)

func main() {
	if len(os.Args) < 2 || (os.Args[1] != "build" && os.Args[1] != "check" && os.Args[1] != "test" && os.Args[1] != "dump-syntax") {
		fmt.Fprintln(os.Stderr, "usage: quill build -runtime <specifier> [-o dir] [-checked] [-check-int] entry.quill | quill check [-json] <entry.quill>... | quill test -runtime <path> <entry.quill>... | quill dump-syntax <entry.quill>")
		os.Exit(2)
	}
	if os.Args[1] == "dump-syntax" {
		if len(os.Args) != 3 {
			fmt.Fprintln(os.Stderr, "usage: quill dump-syntax <entry.quill>")
			os.Exit(2)
		}
		if err := dumpSyntax(os.Args[2], os.Stdout); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	if os.Args[1] == "test" {
		flags := flag.NewFlagSet("test", flag.ExitOnError)
		runtime := flags.String("runtime", "", "the runtime module the tests import, as a path (required)")
		_ = flags.Parse(os.Args[2:])
		if *runtime == "" || flags.NArg() == 0 {
			fmt.Fprintln(os.Stderr, "usage: quill test -runtime <path> <entry.quill>...")
			os.Exit(2)
		}
		status, err := runTests(flags.Args(), *runtime, os.Stdout)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		os.Exit(status)
	}
	if os.Args[1] == "check" {
		flags := flag.NewFlagSet("check", flag.ExitOnError)
		jsonOutput := flags.Bool("json", false, "print diagnostics as JSON")
		_ = flags.Parse(os.Args[2:])
		if flags.NArg() == 0 {
			fmt.Fprintln(os.Stderr, "usage: quill check [-json] <entry.quill>...")
			os.Exit(2)
		}
		results, err := checkWithConfig(flags.Args(), checker.Config{})
		if err == nil {
			err = writeCheck(results, *jsonOutput, os.Stdout, os.Stderr)
		}
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		if len(allDiagnostics(results)) > 0 {
			os.Exit(1)
		}
		return
	}
	flags := flag.NewFlagSet("build", flag.ExitOnError)
	runtime := flags.String("runtime", "", "the runtime module specifier written into each import (required)")
	out := flags.String("o", ".", "the output directory")
	checked := flags.Bool("checked", false, "assert every demand the checker discharged at run time")
	checkInt := flags.Bool("check-int", false, "check int arithmetic results at run time")
	_ = flags.Parse(os.Args[2:])
	if *runtime == "" || flags.NArg() != 1 {
		flags.Usage()
		os.Exit(2)
	}
	if err := build(flags.Arg(0), *runtime, *out, *checked, *checkInt); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

// build compiles entry and writes each module's JavaScript. checked selects the
// checked emission (design.md#checked-run).
func build(entry, runtime, out string, checked, checkInt bool) error {
	files, err := withImports(entry)
	if err != nil {
		return err
	}
	result := inspect.Compile(inspect.Input{Files: files, Runtime: runtime, Checked: checked, CheckInt: checkInt})
	if len(result.Diagnostics) > 0 {
		return fmt.Errorf("%s", inspect.Render(result.Diagnostics, files))
	}
	if err := os.MkdirAll(out, 0o755); err != nil {
		return err
	}
	for _, f := range result.Files {
		base := filepath.Join(out, f.Module)
		if err := os.MkdirAll(filepath.Dir(base), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(base, []byte(f.Emitted), 0o644); err != nil {
			return err
		}
		if err := os.WriteFile(base+".map", []byte(f.SourceMap), 0o644); err != nil {
			return err
		}
	}
	return nil
}

func moduleOutputNames(files []inspect.SourceFile) (map[string]string, error) {
	names := make([]string, len(files))
	for i, file := range files {
		names[i] = file.Name
	}
	return modulepath.OutputNames(names)
}

// entryCheck is the outcome of checking one entry as its own program: the files the
// program was built from, and the diagnostics the compiler reported over them.
type entryCheck struct {
	entry       string
	files       []inspect.SourceFile
	diagnostics []inspect.Diagnostic
	obligations []inspect.Obligation
}

// check compiles each unique entry as its own program and returns every entry's
// outcome, in the order given. A program with diagnostics is a result, not an error.
// The error is for a failure to read an entry or an import.
func check(entries []string) ([]entryCheck, error) {
	return checkWithConfig(entries, checker.Config{})
}

func checkWithConfig(entries []string, config checker.Config) ([]entryCheck, error) {
	entries = uniqueEntries(entries)
	results := make([]entryCheck, 0, len(entries))
	for _, entry := range entries {
		files, err := withImports(entry)
		if err != nil {
			return nil, err
		}
		result := inspect.Compile(inspect.Input{Files: files, CheckerConfig: config})
		results = append(results, entryCheck{entry: entry, files: files, diagnostics: result.Diagnostics, obligations: result.Obligations})
	}
	return results, nil
}

// allDiagnostics returns every entry's diagnostics, in entry order.
func allDiagnostics(results []entryCheck) []inspect.Diagnostic {
	var all []inspect.Diagnostic
	for _, result := range results {
		all = append(all, result.diagnostics...)
	}
	return all
}

// writeCheck prints a check at the edge of the command. With -json, stdout is one object
// holding the diagnostics and the obligations; otherwise diagnostics go to stderr as text and
// the obligations of a clean check go to stdout. A clean check with no obligation writes
// nothing.
func writeCheck(results []entryCheck, jsonOutput bool, stdout, stderr io.Writer) error {
	diagnostics := allDiagnostics(results)
	obligations := allObligations(results)
	if jsonOutput {
		if len(diagnostics) == 0 && len(obligations) == 0 {
			return nil
		}
		report := struct {
			Diagnostics []inspect.Diagnostic `json:"diagnostics"`
			Obligations []inspect.Obligation `json:"obligations"`
		}{Diagnostics: diagnostics, Obligations: obligations}
		if report.Diagnostics == nil {
			report.Diagnostics = []inspect.Diagnostic{}
		}
		if report.Obligations == nil {
			report.Obligations = []inspect.Obligation{}
		}
		data, err := json.Marshal(report)
		if err != nil {
			return err
		}
		_, err = fmt.Fprintf(stdout, "%s\n", data)
		return err
	}
	if len(diagnostics) > 0 {
		_, err := fmt.Fprintln(stderr, checkText(results))
		return err
	}
	for _, obligation := range obligations {
		if _, err := fmt.Fprintln(stdout, obligation.Text()); err != nil {
			return err
		}
	}
	return nil
}

// checkText renders the diagnostics as text, one block per rejected entry. With
// several entries, each block starts with the entry's path.
func checkText(results []entryCheck) string {
	var text strings.Builder
	for _, result := range results {
		if len(result.diagnostics) == 0 {
			continue
		}
		if len(results) > 1 {
			fmt.Fprintf(&text, "== %s\n", result.entry)
		}
		fmt.Fprintf(&text, "%s\n", inspect.Render(result.diagnostics, result.files))
	}
	return strings.TrimSuffix(text.String(), "\n")
}

// uniqueEntries drops an entry given twice, by its cleaned path, so one file
// runs or is reported once.
func uniqueEntries(entries []string) []string {
	seen := map[string]bool{}
	var unique []string
	for _, entry := range entries {
		clean := filepath.Clean(entry)
		if seen[clean] {
			continue
		}
		seen[clean] = true
		unique = append(unique, entry)
	}
	return unique
}

// withImports reads the entry and, transitively, every module it imports. The
// names are canonical absolute paths, so absolute and relative imports of one
// file share one identity. Each relative import resolves from its importer's
// directory through the shared modulepath contract.
//
// Imports are the parser's ordinary ImportDecl declarations, so text that only
// looks like an import - inside a string or a comment - discovers nothing, and
// an import the grammar accepts anywhere a declaration stands is found. A file
// with a syntax error still contributes its own source: the compiler owns
// parser diagnostics, so gathering reports no parse error itself and invents
// no imports from what did not parse.
func withImports(entry string) ([]inspect.SourceFile, error) {
	entry, err := filepath.Abs(entry)
	if err != nil {
		return nil, err
	}
	modules, err := modulepath.LoadModules(entry)
	if err != nil {
		return nil, err
	}
	files := make([]inspect.SourceFile, len(modules))
	for i, module := range modules {
		files[i] = inspect.SourceFile{Name: module.Name, Source: module.Source}
	}
	return files, nil
}

// allObligations returns every entry's obligations, in entry order: each result fact a module
// states by `assume` (design.md#assume).
func allObligations(results []entryCheck) []inspect.Obligation {
	var all []inspect.Obligation
	for _, result := range results {
		all = append(all, result.obligations...)
	}
	return all
}
