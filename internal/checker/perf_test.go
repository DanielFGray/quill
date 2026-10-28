package checker

import (
	"fmt"
	"math/rand/v2"
	"path/filepath"
	"testing"

	"quill/internal/gen"
	"quill/internal/modulepath"
	"quill/internal/syntax"
)

// BenchmarkCheckCorpus measures checker time and allocations after file loading
// and parsing. Each corpus entry is the same module set used by the CLI check.
func BenchmarkCheckCorpus(b *testing.B) {
	for name, entries := range benchmarkEntries() {
		b.Run(name, func(b *testing.B) {
			files, err := modulepath.LoadMissing(nil, entries...)
			if err != nil {
				b.Fatal(err)
			}
			benchmarkCheckModules(b, files)
		})
	}
	b.Run("generated20", func(b *testing.B) {
		benchmarkCheckGenerated(b, generatedBenchmarkFiles(b))
	})
}

func benchmarkEntries() map[string][]string {
	root := filepath.Join("..", "..")
	entries := map[string][]string{
		"catalog":   {"program/catalog/catalog.quill"},
		"showcase":  {"program/showcase/facts.quill", "program/showcase/mixed-blocks.quill", "program/showcase/protocols.quill", "program/showcase/result-guarantees.quill", "program/showcase/shipper.quill", "program/showcase/types.quill"},
		"protocols": {"program/protocols/core.quill"},
		"compiler":  {"program/compiler/types/types.quill"},
	}
	for name, paths := range entries {
		for i, path := range paths {
			entries[name][i] = filepath.Join(root, path)
		}
	}
	return entries
}

func generatedBenchmarkFiles(b *testing.B) []*syntax.File {
	files := make([]*syntax.File, 0, 20)
	for seed := uint64(0); len(files) < 20 && seed < 10000; seed++ {
		data := make([]byte, 160)
		r := rand.New(rand.NewPCG(seed, 0x9e3779b97f4a7c15))
		for i := range data {
			data[i] = byte(r.UintN(256))
		}
		generated, _, err := gen.Generate(data)
		if err != nil {
			continue
		}
		file, parseErrors := syntax.Parse(fmt.Sprintf("generated-%d.quill", seed), generated.Program.Source())
		if len(parseErrors) != 0 {
			b.Fatalf("generated seed %d does not parse: %v", seed, parseErrors)
		}
		files = append(files, file)
	}
	if len(files) != 20 {
		b.Fatalf("made %d generated programs", len(files))
	}
	return files
}

func benchmarkCheckModules(b *testing.B, files []*syntax.File) {
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_, diagnostics := CheckAll(files)
		if len(diagnostics) != 0 {
			b.Fatalf("check returned %d diagnostics", len(diagnostics))
		}
	}
}

func benchmarkCheckGenerated(b *testing.B, files []*syntax.File) {
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		for _, file := range files {
			_, diagnostics := Check(file)
			if len(diagnostics) != 0 {
				b.Fatalf("check returned %d diagnostics", len(diagnostics))
			}
		}
	}
}
