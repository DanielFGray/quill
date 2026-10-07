// Command quill compiles Quill modules to JavaScript.
//
//	quill build -runtime <specifier> [-o dir] entry.quill
//
// It compiles the entry and every module it imports, found by file name beside
// it, and writes <name>.js and <name>.js.map for each into the output directory.
// The runtime specifier is written into each module's import as given, so it is
// resolved from the output directory: a relative path, an absolute path, or a
// URL the page serves. Diagnostics print as file:line:col and the exit code is 1.
package main

import (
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
	if len(os.Args) < 2 || os.Args[1] != "build" {
		fmt.Fprintln(os.Stderr, "usage: quill build -runtime <specifier> [-o dir] entry.quill")
		os.Exit(2)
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
		lines := make([]string, len(result.Diagnostics))
		for i, d := range result.Diagnostics {
			lines[i] = fmt.Sprintf("%s:%d:%d: %s", d.File, d.Span.Start.Line, d.Span.Start.Col, d.Message)
		}
		return fmt.Errorf("%s", strings.Join(lines, "\n"))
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
