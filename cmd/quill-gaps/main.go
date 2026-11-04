// Command quill-gaps writes doc/gaps.md, the proof-gap ledger. It is the only writer:
// the test in this package fails when the file differs from a fresh count.
// Run: go run ./cmd/quill-gaps -o doc/gaps.md
package main

import (
	"flag"
	"fmt"
	"os"

	"quill/internal/gaps"
)

func main() {
	outPath := flag.String("o", "", "write the ledger to this path (stdout if empty)")
	root := flag.String("root", ".", "repository root")
	flag.Parse()

	entries, err := gaps.Corpus(*root)
	if err != nil {
		fmt.Fprintf(os.Stderr, "quill-gaps: %v\n", err)
		os.Exit(1)
	}
	text := gaps.Render(entries)
	if *outPath == "" {
		fmt.Print(text)
		return
	}
	if err := os.WriteFile(*outPath, []byte(text), 0o644); err != nil {
		fmt.Fprintf(os.Stderr, "quill-gaps: %v\n", err)
		os.Exit(1)
	}
}
