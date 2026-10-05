package main

import (
	"flag"
	"fmt"
	"os"

	"quill/internal/checker"
	"quill/internal/emit"
	"quill/internal/syntax"
)

func main() {
	sourcePath := flag.String("source", "", "Quill source file")
	runtimePath := flag.String("runtime", "", "runtime/js/index.js path")
	outputPath := flag.String("output", "", "emitted JavaScript path")
	flag.Parse()
	source, err := os.ReadFile(*sourcePath)
	if err != nil {
		fail(err)
	}
	file, parseErrors := syntax.Parse(*sourcePath, string(source))
	if len(parseErrors) > 0 {
		fail(fmt.Errorf("parse: %v", parseErrors))
	}
	program, diagnostics := checker.Check(file)
	if len(diagnostics) > 0 {
		fail(fmt.Errorf("check: %v", diagnostics))
	}
	if err := os.WriteFile(*outputPath, []byte(emit.Emit(program, *runtimePath)), 0o600); err != nil {
		fail(err)
	}
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, err)
	os.Exit(1)
}
