package main

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/evanw/esbuild/pkg/api"
)

// Bundles each `label=path` argument (minified ES2022 module for node) and prints
// {label: {bytes, gzip}} as JSON. Bare imports resolve against playground/node_modules.
func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: bundle label=entry.mjs...")
		os.Exit(2)
	}
	moduleRoot, err := filepath.Abs("playground/node_modules")
	if err != nil {
		panic(err)
	}
	results := make(map[string]map[string]int)
	for _, arg := range os.Args[1:] {
		label, file, ok := strings.Cut(arg, "=")
		if !ok {
			fmt.Fprintf(os.Stderr, "argument %q is not label=path\n", arg)
			os.Exit(2)
		}
		built := api.Build(api.BuildOptions{
			EntryPoints: []string{file}, Bundle: true, Write: false, MinifyWhitespace: true,
			MinifyIdentifiers: true, MinifySyntax: true, Format: api.FormatESModule,
			Platform: api.PlatformNode, Target: api.ES2022, NodePaths: []string{moduleRoot},
		})
		if len(built.Errors) != 0 {
			fmt.Fprintln(os.Stderr, built.Errors)
			os.Exit(1)
		}
		var packed bytes.Buffer
		writer := gzip.NewWriter(&packed)
		if _, err := writer.Write(built.OutputFiles[0].Contents); err != nil {
			panic(err)
		}
		if err := writer.Close(); err != nil {
			panic(err)
		}
		results[label] = map[string]int{"bytes": len(built.OutputFiles[0].Contents), "gzip": packed.Len()}
	}
	if err := json.NewEncoder(os.Stdout).Encode(results); err != nil {
		panic(err)
	}
}
