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
	"regexp"
	"strings"

	"quill/internal/inspect"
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
		if err := os.WriteFile(base, []byte(f.Emitted), 0o644); err != nil {
			return err
		}
		if err := os.WriteFile(base+".map", []byte(f.SourceMap), 0o644); err != nil {
			return err
		}
	}
	return nil
}

// importLine matches a module import, which names its file relative to the
// importing module's directory, as the playground's example loader reads it.
var importLine = regexp.MustCompile(`(?m)^import\s+"([^"]+)"`)

// withImports reads the entry and, transitively, every module it imports. The
// names are relative to the entry's directory, because the checker resolves an
// import by the name it was given.
func withImports(entry string) ([]inspect.SourceFile, error) {
	dir := filepath.Dir(entry)
	var files []inspect.SourceFile
	seen := map[string]bool{}
	var visit func(name string) error
	visit = func(name string) error {
		if seen[name] {
			return nil
		}
		seen[name] = true
		source, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			return err
		}
		files = append(files, inspect.SourceFile{Name: name, Source: string(source)})
		for _, m := range importLine.FindAllStringSubmatch(string(source), -1) {
			if err := visit(m[1]); err != nil {
				return err
			}
		}
		return nil
	}
	return files, visit(filepath.Base(entry))
}
