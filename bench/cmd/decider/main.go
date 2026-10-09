// decider measures the cost of checking the regress corpus, which is where the
// refinement decider runs (design.md#refinement-decider): every refined-type flow,
// every Array.at bound and every `requires` discharge asks the decider to prove
// a predicate. The decider is the only code the slice changes, so the difference
// between a run before and after the change is the decider's added cost
// (congruence closure and the equality/difference-bound exchange).
//
// Run with:
//
//	go run ./bench/cmd/decider
//
// It parses the corpus once, then times CheckAll over a warmup and several
// samples, and reports the median milliseconds per full-corpus check.
package main

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"time"

	"quill/internal/checker"
	"quill/internal/syntax"
)

const samples = 9

func main() {
	entries, err := filepath.Glob(filepath.Join("regress", "*.quill"))
	if err != nil {
		panic(err)
	}
	var files []*syntax.File
	for _, path := range entries {
		source, err := os.ReadFile(path)
		if err != nil {
			panic(err)
		}
		decl, err := syntax.ParseRegressHeader(string(source))
		if err != nil {
			panic(err)
		}
		if decl.Outcome == syntax.RegressRejected && decl.Phase == syntax.RegressParse {
			continue // a parse-rejected file has no checked form
		}
		file, _ := syntax.Parse(path, string(source))
		if file == nil {
			continue
		}
		files = append(files, file)
	}

	times := make([]float64, 0, samples)
	for i := 0; i < samples+1; i++ {
		start := time.Now()
		checker.CheckAll(files)
		elapsed := float64(time.Since(start)) / float64(time.Millisecond)
		if i > 0 { // first run is a warmup
			times = append(times, elapsed)
		}
	}
	sort.Float64s(times)
	median := times[len(times)/2]

	fmt.Printf("decider corpus check: %d files, median %.2f ms per CheckAll (%d samples)\n", len(files), median, samples)
	fmt.Printf("  per file: %.2f us\n", median*1000/float64(len(files)))
}
