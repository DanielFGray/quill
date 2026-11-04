package decider_test

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"quill/internal/checker"
	"quill/internal/decider"
	"quill/internal/emit"
	"quill/internal/syntax"
	"quill/internal/testutil"
)

// The decider folds a closed int or float expression in binary64 and proves
// refinements from the value it computes, so a proof is exactly as sound as that
// value's agreement with the JavaScript the emitter produces. This target holds
// the two to each other: each batch of closed expressions is folded by the
// decider, emitted, and run in one node process. A comparison the decider proves
// must be true in JavaScript, a comparison it refutes must be false, and a folded
// value must be the same binary64 value (Object.is: -0 differs from 0, NaN equals
// NaN). An Unknown answer is incompleteness and never a failure.
//
// A fuzz input is a PRNG seed and a mode. Mode 0 is the exhaustive table of edge
// atoms under every operator, cut into batches that the seed selects; any other
// mode draws random expressions from the seed. One input is one batch, so the
// plain `go test` run costs one node process per corpus file.

// A fuzz input is a small batch: the cost of one is the node process and the
// checker, so a few cases per input keeps hundreds of inputs a minute.
const batchSize = 10

const exhaustiveBatch = 300

func FuzzClosedFoldMatchesJavaScript(f *testing.F) {
	f.Add(uint64(1), uint8(1))
	f.Fuzz(func(t *testing.T, seed uint64, mode uint8) {
		cases := closedCases(seed, mode)
		if problems := compareWithJavaScript(t, cases); len(problems) > 0 {
			t.Fatalf("%d disagreements between the decider and JavaScript:\n%s", len(problems), strings.Join(problems, "\n"))
		}
	})
}

// TestClosedFoldExhaustiveEdges runs the whole edge table, in a few large
// batches. A fuzz input is a small batch so that it runs fast, and the corpus
// seeds reach only some of the table.
func TestClosedFoldExhaustiveEdges(t *testing.T) {
	table := exhaustiveCases()
	for start := 0; start < len(table); start += exhaustiveBatch {
		cases := table[start:min(start+exhaustiveBatch, len(table))]
		if problems := compareWithJavaScript(t, cases); len(problems) > 0 {
			t.Fatalf("%d disagreements between the decider and JavaScript:\n%s", len(problems), strings.Join(problems, "\n"))
		}
	}
}

// closedCase is one closed expression of one numeric type and the second
// operand its comparisons use.
type closedCase struct {
	typeName string // "int" or "float"
	expr     string
	other    string
}

var comparisons = []struct {
	name, text string
	kind       syntax.Kind
}{
	{"eq", "==", syntax.Equal}, {"ne", "!=", syntax.NotEqual},
	{"lt", "<", syntax.Less}, {"le", "<=", syntax.LessEqual},
	{"gt", ">", syntax.Greater}, {"ge", ">=", syntax.GreaterEqual},
}

// The atoms sit on the binary64 edges. The checker refuses an int literal above
// 2^53 - 1, so ints past it come from sums and products of these. Floats name the
// largest exact int, the first int a
// double cannot hold, the first odd int it rounds, the largest and smallest
// positive floats, and producers of Infinity and NaN.
var intAtoms = []string{
	"0", "1", "2", "3", "4503599627370496", "4503599627370497", "9007199254740991", "3002399751580331",
}

// Quill has no exponent notation, so the extreme floats are spelled in digits.
var floatAtoms = []string{
	"0.0", "-0.0", "1.0", "0.5", "9007199254740991.0", "9007199254740992.0", "9007199254740994.0",
	large("1", 308), large("17976931348623157", 292), tiny("5", 324), tiny("1", 320),
	"(" + large("1", 308) + " * 10.0)", "(-" + large("1", 308) + " * 10.0)",
	"((" + large("1", 308) + " * 10.0) - (" + large("1", 308) + " * 10.0))",
}

// large spells digits followed by zeros as a float literal.
func large(digits string, zeros int) string { return digits + strings.Repeat("0", zeros) + ".0" }

// tiny spells a digit in the given decimal place of a float literal.
func tiny(digit string, place int) string { return "0." + strings.Repeat("0", place-1) + digit }

func closedCases(seed uint64, mode uint8) []closedCase {
	if mode == 0 {
		table := exhaustiveCases()
		start := int(seed%uint64(len(table)/batchSize+1)) * batchSize
		return table[start:min(start+batchSize, len(table))]
	}
	r := rand.New(rand.NewPCG(seed, uint64(mode)))
	cases := make([]closedCase, 0, batchSize)
	for len(cases) < batchSize {
		if r.IntN(2) == 0 {
			cases = append(cases, closedCase{"int", randomExpr(r, intAtoms, 3), pick(r, intAtoms)})
		} else {
			cases = append(cases, closedCase{"float", randomExpr(r, floatAtoms, 3), pick(r, floatAtoms)})
		}
	}
	return cases
}

// exhaustiveCases pairs every atom with every atom under +, - and *, then
// compares each result with every atom.
func exhaustiveCases() []closedCase {
	var cases []closedCase
	for _, side := range []struct {
		typeName string
		atoms    []string
	}{{"int", intAtoms}, {"float", floatAtoms}} {
		for _, a := range side.atoms {
			cases = append(cases, closedCase{side.typeName, atom(a), side.atoms[0]})
			cases = append(cases, closedCase{side.typeName, "-" + atom(a), side.atoms[0]})
			for _, b := range side.atoms {
				for _, op := range []string{"+", "-", "*"} {
					expr := atom(a) + " " + op + " " + atom(b)
					cases = append(cases, closedCase{side.typeName, expr, b})
				}
			}
		}
	}
	return cases
}

// atom wraps a literal in parentheses, so a negative literal after a binary
// operator reads as written by the grammar's own unary minus.
func atom(a string) string {
	if strings.HasPrefix(a, "-") {
		return "(" + a + ")"
	}
	return a
}

func randomExpr(r *rand.Rand, atoms []string, depth int) string {
	if depth == 0 || r.IntN(3) == 0 {
		return atom(pick(r, atoms))
	}
	switch r.IntN(4) {
	case 0:
		return "(-" + randomExpr(r, atoms, depth-1) + ")"
	default:
		op := []string{"+", "-", "*"}[r.IntN(3)]
		return "(" + randomExpr(r, atoms, depth-1) + " " + op + " " + randomExpr(r, atoms, depth-1) + ")"
	}
}

func pick(r *rand.Rand, atoms []string) string { return atom(atoms[r.IntN(len(atoms))]) }

// compareWithJavaScript returns one line per disagreement, each naming the
// expression.
func compareWithJavaScript(t *testing.T, cases []closedCase) []string {
	t.Helper()
	var source strings.Builder
	source.WriteString("import \"quill/prelude\"\n")
	for i, c := range cases {
		fmt.Fprintf(&source, "pub e%d : %s\ne%d = %s\n", i, c.typeName, i, c.expr)
		for _, cmp := range comparisons {
			fmt.Fprintf(&source, "pub c%d%s : bool\nc%d%s = (%s) %s %s\n", i, cmp.name, i, cmp.name, c.expr, cmp.text, c.other)
		}
	}
	file, parseErrors := syntax.Parse("fold.quill", source.String())
	if len(parseErrors) > 0 {
		t.Fatalf("parse: %v", parseErrors)
	}
	bodies := map[string]syntax.Expr{}
	for _, d := range file.Declarations {
		if v, ok := d.(*syntax.ValueDecl); ok {
			bodies[v.Name] = v.Body
		}
	}
	program, diagnostics := checkReusingPrelude(file)
	if len(diagnostics) > 0 {
		t.Fatalf("check: %v", diagnostics)
	}
	runtime, err := filepath.Abs("../../runtime/js/index.js")
	if err != nil {
		t.Fatal(err)
	}
	js := emit.EmitModule(program, runtime, emit.Origin{Name: "fold.quill", Source: source.String()}, emit.Options{}).JS
	got := runBatch(t, js, len(cases))

	var problems []string
	for i, c := range cases {
		if value, ok := decider.ClosedValue(bodies[fmt.Sprintf("e%d", i)]); ok {
			if want := valueText(value); got[fmt.Sprintf("e%d", i)] != want {
				problems = append(problems, fmt.Sprintf("value of %s %s: decider %s, JavaScript %s", c.typeName, c.expr, want, got[fmt.Sprintf("e%d", i)]))
			}
		}
		for _, cmp := range comparisons {
			name := fmt.Sprintf("c%d%s", i, cmp.name)
			decision := decider.DecidePredicateEnv(bodies[name], nil, nil)
			js := got[name]
			if (decision == decider.True && js != "true") || (decision == decider.False && js != "false") {
				problems = append(problems, fmt.Sprintf("%s: (%s) %s %s: decider %v, JavaScript %s", c.typeName, c.expr, cmp.text, c.other, decision, js))
			}
		}
	}
	return problems
}

// valueText names a binary64 value as JavaScript's Object.is sees it: NaN is one
// value, and every other value is its bit pattern.
func valueText(v float64) string {
	if math.IsNaN(v) {
		return "NaN"
	}
	return strconv.FormatUint(math.Float64bits(v), 16)
}

// runBatch imports the emitted module in one node process and prints every
// public value, numbers as valueText does.
func runBatch(t *testing.T, js string, n int) map[string]string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "program.mjs"), []byte(js), 0o600); err != nil {
		t.Fatal(err)
	}
	runner := `import * as m from "./program.mjs";
const buf = new DataView(new ArrayBuffer(8));
const out = {};
for (const [k, v] of Object.entries(m)) {
  if (typeof v === "number") {
    if (Number.isNaN(v)) { out[k] = "NaN"; continue; }
    buf.setFloat64(0, v);
    out[k] = buf.getBigUint64(0).toString(16);
  } else out[k] = String(v);
}
console.log(JSON.stringify(out));
`
	runnerPath := filepath.Join(dir, "run.mjs")
	if err := os.WriteFile(runnerPath, []byte(runner), 0o600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	out, err := testutil.NodeCommand(ctx, "node", runnerPath).CombinedOutput()
	if err != nil {
		t.Fatalf("node: %v\n%s", err, out)
	}
	got, err := parseObject(out)
	if err != nil {
		t.Fatalf("node output: %v\n%s", err, out)
	}
	if len(got) < n {
		t.Fatalf("node printed %d values for %d cases", len(got), n)
	}
	return got
}

func parseObject(data []byte) (map[string]string, error) {
	var m map[string]string
	return m, json.Unmarshal(data, &m)
}

// preludeCache holds the checked prelude, which every batch imports and none
// changes; checking it again for each input would cost more than the batch.
var (
	preludeMu    sync.Mutex
	preludeCache = &checker.ModuleCache{}
)

func checkReusingPrelude(file *syntax.File) (*checker.Program, []checker.Diagnostic) {
	preludeMu.Lock()
	defer preludeMu.Unlock()
	programs, diagnostics := checker.CheckAllCached(preludeCache, []*syntax.File{file})
	return programs[file.Name], diagnostics
}
