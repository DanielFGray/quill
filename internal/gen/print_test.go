package gen

import (
	"math/rand/v2"
	"testing"

	"quill/internal/syntax"
)

// seedBytes returns n deterministic pseudo-random input bytes for seed.
func seedBytes(seed uint64, n int) []byte {
	r := rand.New(rand.NewPCG(seed, 0x9e3779b97f4a7c15))
	data := make([]byte, n)
	for i := range data {
		data[i] = byte(r.UintN(256))
	}
	return data
}

// Every generated program must print source the parser accepts: a parse error here
// is a defect in the printer or the generator, never a finding about the compiler.
func TestPrintedSourceParses(t *testing.T) {
	var total Stats
	generated := 0
	for seed := uint64(0); seed < 300; seed++ {
		result, stats, err := Generate(seedBytes(seed, 64+int(seed%200)))
		total.Merge(stats)
		if err != nil {
			continue
		}
		generated++
		source := result.Program.Source()
		if _, parseErrors := syntax.Parse("program.quill", source); len(parseErrors) != 0 {
			t.Fatalf("seed %d: printed source does not parse: %v\n%s", seed, parseErrors, source)
		}
	}
	if generated < 200 {
		t.Errorf("only %d of 300 seeds gave a program; the evaluator refuses too many", generated)
	}
	t.Logf("generated %d of 300\n%s", generated, total.Table())
}
