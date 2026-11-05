package gen

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// TestSweep runs the oracle over many seeded inputs and prints a count per outcome
// class and one line per input that is not ok. It is a measuring tool, not a gate: a
// plain `go test` skips it, because 1500 seeds compile and run 1500 programs under
// node, minutes of work that a pass or fail does not need.
//
//	QUILL_SWEEP=1 nice -n 19 go test ./internal/gen -run '^TestSweep$' -v -parallel 1 -timeout 0
//
// Settings, all optional:
//
//	SWEEP_FIRST  first seed (default 0)
//	SWEEP_SEEDS  number of seeds (default 1500)
//	SWEEP_BYTES  bytes per seed (default 512), or "mixed" for 120+(seed%100)*3
//	SWEEP_OUT    a directory; each non-ok seed's bytes are written there as a Go
//	             fuzz corpus file, ready to copy into testdata/findings/
//
// The standard that findings/README.md names is the defaults, so counts from two
// slices compare.
func TestSweep(t *testing.T) {
	if os.Getenv("QUILL_SWEEP") == "" {
		t.Skip("set QUILL_SWEEP=1 to run the seed sweep (see the doc comment)")
	}
	first := sweepNumber(t, "SWEEP_FIRST", 0)
	seeds := sweepNumber(t, "SWEEP_SEEDS", 1500)
	size := func(uint64) int { return 512 }
	if v := os.Getenv("SWEEP_BYTES"); v == "mixed" {
		size = func(seed uint64) int { return 120 + int(seed%100)*3 }
	} else if v != "" {
		n := sweepNumber(t, "SWEEP_BYTES", 512)
		size = func(uint64) int { return n }
	}
	out := os.Getenv("SWEEP_OUT")
	if out != "" {
		if err := os.MkdirAll(out, 0o755); err != nil {
			t.Fatal(err)
		}
	}

	counts := map[string]int{}
	withLemma, withAccepted := 0, 0
	for seed := uint64(first); seed < uint64(first+seeds); seed++ {
		data := seedBytes(seed, size(seed))
		result, _, err := Generate(data)
		if err != nil {
			counts["discarded"]++
			fmt.Printf("seed %d: discarded: %s\n", seed, firstLine(err.Error()))
			sweepWrite(t, out, seed, data)
			continue
		}
		got, accepted := check(result.Program)
		if len(result.Program.Lemmas) > 0 {
			withLemma++
		}
		if accepted > 0 {
			withAccepted++
		}
		counts[got.Class]++
		if got.Class != classOK {
			fmt.Printf("seed %d: %s: %s\n", seed, got.Class, firstLine(got.Detail))
			sweepWrite(t, out, seed, data)
		}
	}

	classes := make([]string, 0, len(counts))
	for c := range counts {
		classes = append(classes, c)
	}
	slices.Sort(classes)
	var parts []string
	for _, c := range classes {
		parts = append(parts, fmt.Sprintf("%s %d", c, counts[c]))
	}
	fmt.Printf("sweep seeds %d..%d, %s bytes: %s\n", first, first+seeds-1, bytesLabel(), strings.Join(parts, ", "))
	fmt.Printf("sweep lemmas: %d programs write a lemma, %d keep an accepted lemma call\n", withLemma, withAccepted)
}

func bytesLabel() string {
	if v := os.Getenv("SWEEP_BYTES"); v != "" {
		return v
	}
	return "512"
}

func sweepNumber(t *testing.T, name string, fallback int) int {
	v := os.Getenv(name)
	if v == "" {
		return fallback
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < 0 {
		t.Fatalf("%s=%q is not a count", name, v)
	}
	return n
}

func sweepWrite(t *testing.T, dir string, seed uint64, data []byte) {
	if dir == "" {
		return
	}
	body := fmt.Sprintf("go test fuzz v1\n[]byte(%q)\n", data)
	if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("seed-%d", seed)), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}
