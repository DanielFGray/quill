package main

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"

	"github.com/evanw/esbuild/pkg/api"
)

func main() {
	if len(os.Args) != 2 {
		fmt.Fprintln(os.Stderr, "usage: bundle current-entry.mjs")
		os.Exit(2)
	}
	files := []string{"bench/bundle-effect.mjs", "bench/bundle-flatmap.mjs", "bench/bundle-generator.mjs", os.Args[1]}
	labels := []string{"Effect 4 generator", "type-directed flatMap", "type-directed generator", "current emitter"}
	moduleRoot, err := filepath.Abs("playground/node_modules")
	if err != nil {
		panic(err)
	}
	results := make(map[string]map[string]int)
	for i, file := range files {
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
		results[labels[i]] = map[string]int{"bytes": len(built.OutputFiles[0].Contents), "gzip": packed.Len()}
	}
	if err := json.NewEncoder(os.Stdout).Encode(results); err != nil {
		panic(err)
	}
}
