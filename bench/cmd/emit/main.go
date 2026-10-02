package main

import (
	"fmt"
	"os"

	"quill/internal/checker"
	"quill/internal/emit"
	"quill/internal/syntax"
)

func main() {
	if len(os.Args) != 4 {
		fmt.Fprintln(os.Stderr, "usage: emit input.quill output.mjs runtime-specifier")
		os.Exit(2)
	}
	source, err := os.ReadFile(os.Args[1])
	if err != nil {
		panic(err)
	}
	file, diagnostics := syntax.Parse(os.Args[1], string(source))
	for _, diagnostic := range diagnostics {
		fmt.Fprintln(os.Stderr, diagnostic.Error())
	}
	if len(diagnostics) != 0 {
		os.Exit(1)
	}
	program, checkDiagnostics := checker.Check(file)
	for _, diagnostic := range checkDiagnostics {
		fmt.Fprintln(os.Stderr, diagnostic.Error())
	}
	if len(checkDiagnostics) != 0 {
		os.Exit(1)
	}
	js := emit.Emit(program, os.Args[3])
	if err := os.WriteFile(os.Args[2], []byte(js), 0o644); err != nil {
		panic(err)
	}
}
