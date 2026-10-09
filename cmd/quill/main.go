// Command quill checks Quill modules and compiles them to JavaScript.
//
//	quill build -runtime <specifier> [-o dir] entry.quill
//	quill check [-json] <entry.quill>...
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
	if len(os.Args) < 2 || (os.Args[1] != "build" && os.Args[1] != "check") {
		fmt.Fprintln(os.Stderr, "usage: quill build -runtime <specifier> [-o dir] entry.quill | quill check [-json] <entry.quill>...")
		os.Exit(2)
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
	_ = flags.Parse(os.Args[2:])
	if *runtime == "" || flags.NArg() != 1 {
		flags.Usage()
		os.Exit(2)
	}
	if err := build(flags.Arg(0), *runtime, *out); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func build(entry, runtime, out string) error {
	files, err := withImports(entry)
	if err != nil {
		return err
	}
	result := inspect.Compile(inspect.Input{Files: files, Runtime: runtime})
	if len(result.Diagnostics) > 0 {
		return fmt.Errorf("%s", formatDiagnostics(result.Diagnostics, files))
	}
	if err := os.MkdirAll(out, 0o755); err != nil {
		return err
	}
	for _, f := range result.Files {
		base := filepath.Join(out, strings.TrimSuffix(f.Name, ".quill")+".js")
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

func check(entries []string, jsonOutput bool) error {
	var files []inspect.SourceFile
	for _, entry := range entries {
		loaded, err := withImports(entry)
		if err != nil {
			return err
		}
		files = append(files, loaded...)
	}
	result := inspect.Compile(inspect.Input{Files: files})
	if len(result.Diagnostics) == 0 {
		return nil
	}
	if jsonOutput {
		data, err := json.MarshalIndent(result.Diagnostics, "", "  ")
		if err != nil {
			return err
		}
		return fmt.Errorf("%s", data)
	}
	return fmt.Errorf("%s", formatDiagnostics(result.Diagnostics, files))
}

func formatDiagnostics(diagnostics []inspect.Diagnostic, files []inspect.SourceFile) string {
	sources := make(map[string]string, len(files))
	for _, file := range files {
		sources[file.Name] = file.Source
	}
	blocks := make([]string, 0, len(diagnostics))
	for _, d := range diagnostics {
		block := fmt.Sprintf("%s:%d:%d: %s", d.File, d.Span.Start.Line, d.Span.Start.Col, d.Message)
		if source, ok := sources[d.File]; ok {
			lines := strings.Split(source, "\n")
			if line := d.Span.Start.Line; line > 0 && line <= len(lines) {
				text := lines[line-1]
				width := d.Span.End.Col - d.Span.Start.Col
				if width < 1 {
					width = 1
				}
				block += fmt.Sprintf("\n%s\n%s%s", text, strings.Repeat(" ", max(0, d.Span.Start.Col-1)), strings.Repeat("^", width))
			}
		}
		blocks = append(blocks, block)
	}
	return strings.Join(blocks, "\n\n")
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
