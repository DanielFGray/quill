// Command quill checks Quill modules and compiles them to JavaScript.
//
//	quill build -runtime <specifier> [-o dir] [-checked] [-check-int] entry.quill
//	quill check [-json] <entry.quill>...
//	quill test -runtime <path> <entry.quill>...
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
	"os"
	"path/filepath"
	"strings"

	"quill/internal/inspect"
	"quill/internal/modulepath"
	"quill/internal/syntax"
)

func main() {
	if len(os.Args) < 2 || (os.Args[1] != "build" && os.Args[1] != "check" && os.Args[1] != "test") {
		fmt.Fprintln(os.Stderr, "usage: quill build -runtime <specifier> [-o dir] [-checked] [-check-int] entry.quill | quill check [-json] <entry.quill>... | quill test -runtime <path> <entry.quill>...")
		os.Exit(2)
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
		if err := check(flags.Args(), *jsonOutput); err != nil {
			fmt.Fprintln(os.Stderr, err)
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
	if err := validateOutputNames(files); err != nil {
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
		base := filepath.Join(out, modulepath.Stem(f.Name)+".js")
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

func validateOutputNames(files []inspect.SourceFile) error {
	seen := make(map[string]string, len(files))
	for _, file := range files {
		stem := modulepath.Stem(file.Name)
		if previous, ok := seen[stem]; ok && previous != file.Name {
			return fmt.Errorf("modules %q and %q both write %q.js", previous, file.Name, stem)
		}
		seen[stem] = file.Name
	}
	return nil
}

// check compiles each entry as its own program and reports the diagnostics of the
// entries that fail. With several entries, text output starts each failing entry
// with its path. JSON output is one array of every entry's diagnostics.
func check(entries []string, jsonOutput bool) error {
	entries = uniqueEntries(entries)
	var failed []inspect.Diagnostic
	var text strings.Builder
	for _, entry := range entries {
		files, err := withImports(entry)
		if err != nil {
			return err
		}
		result := inspect.Compile(inspect.Input{Files: files})
		if len(result.Diagnostics) == 0 {
			continue
		}
		failed = append(failed, result.Diagnostics...)
		if len(entries) > 1 {
			fmt.Fprintf(&text, "== %s\n", entry)
		}
		fmt.Fprintf(&text, "%s\n", inspect.Render(result.Diagnostics, files))
	}
	if len(failed) == 0 {
		return nil
	}
	if jsonOutput {
		data, err := json.Marshal(failed)
		if err != nil {
			return err
		}
		return fmt.Errorf("%s", data)
	}
	return fmt.Errorf("%s", strings.TrimSuffix(text.String(), "\n"))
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
// names are normalized relative to the entry's directory: the entry's base
// name is the root, and each relative import resolves from its importer's
// directory through the shared modulepath contract.
//
// Imports are the parser's ordinary ImportDecl declarations, so text that only
// looks like an import - inside a string or a comment - discovers nothing, and
// an import the grammar accepts anywhere a declaration stands is found. A file
// with a syntax error still contributes its own source: the compiler owns
// parser diagnostics, so gathering reports no parse error itself and invents
// no imports from what did not parse.
func withImports(entry string) ([]inspect.SourceFile, error) {
	dir := filepath.Dir(entry)
	var files []inspect.SourceFile
	seen := map[string]bool{}
	var visit func(name string) error
	visit = func(name string) error {
		name = filepath.Clean(name)
		if seen[name] {
			return nil
		}
		seen[name] = true
		path := name
		if !filepath.IsAbs(name) {
			path = filepath.Join(dir, name)
		}
		source, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		files = append(files, inspect.SourceFile{Name: name, Source: string(source)})
		file, _ := syntax.Parse(name, string(source))
		if file == nil {
			return nil
		}
		for _, decl := range file.Declarations {
			imp, ok := decl.(*syntax.ImportDecl)
			if !ok {
				continue
			}
			if err := visit(modulepath.Resolve(name, imp.Path)); err != nil {
				return err
			}
		}
		return nil
	}
	return files, visit(filepath.Base(entry))
}
