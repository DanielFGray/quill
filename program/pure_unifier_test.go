package program_test

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
	"time"

	"quill/internal/syntax"
)

var unifierDepth = flag.Int("unifier-depth", 0, "measure the original pathological fixture at this depth and binding count; zero probes the default stack")
var unifierSamples = flag.Int("unifier-samples", 3, "independent Node processes per timing median")

// The existing oracle owns all inputs and expected results. This runner changes
// only the call protocol: mutable operations become explicit returned states.
func TestPureUnifierOracle(t *testing.T) {
	libraries := unifierLibraries(t)
	count := 0
	totals := map[string]float64{}
	bytes := map[string]int{}
	for _, c := range compilerTypesOracleCases() {
		if overflowsPureStack[c.name] {
			continue
		}
		t.Run(c.name, func(t *testing.T) {
			pureBody := pureOracleBody(t, c.body)
			for _, version := range []string{"Ref", "list", "tree"} {
				body, prelude := pureBody, pureOraclePrelude()
				if version == "Ref" {
					body, prelude = c.body, unifierCasePrelude
				}
				measurement, err := measureUnifierSource(t, libraries[version]+"\n"+prelude+"\n"+body)
				if err != nil {
					t.Fatalf("%s: %v", version, err)
				}
				got := measurement.result
				if got["pass"] != true {
					t.Errorf("%s oracle assertion: %s", version, mustJSON(t, got))
				}
				message, ok := got["message"].(string)
				if !ok {
					t.Fatalf("%s message is not a string", version)
				}
				for _, want := range c.messages {
					if !strings.Contains(message, want) {
						t.Errorf("%s diagnostic %q does not contain %q", version, message, want)
					}
				}
				totals[version] += measurement.milliseconds
				bytes[version] += measurement.bytes
				t.Logf("%s=%.3fms emitted=%d bytes", version, measurement.milliseconds, measurement.bytes)
			}
			count++
		})
	}
	t.Logf("oracle: %d cases; Ref=%.3fms list=%.3fms tree=%.3fms tree/Ref=%.3f tree/list=%.3f; summed emitted bytes Ref=%d list=%d tree=%d; excludes Node startup and compilation", count, totals["Ref"], totals["list"], totals["tree"], totals["tree"]/totals["Ref"], totals["tree"]/totals["list"], bytes["Ref"], bytes["list"], bytes["tree"])
}

// The pure variants share the shipped type constructors and add their own
// prototype. Ref measurements do not include either prototype.
func unifierLibraries(t *testing.T) map[string]string {
	t.Helper()
	read := func(path string) string {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	types := read("compiler/types/types.quill")
	return map[string]string{
		"Ref":  types,
		"list": types + "\n" + read("compiler/types/pure_unifier.quill"),
		"tree": read("../stdlib/ordered_map.quill") + "\n" + types + "\n" + read("compiler/types/tree_unifier.quill"),
	}
}

// Resolve and unify have different result types in the two implementations.
// Adapt the fixture helper functions at their call sites, with no mutable state
// holder and no wrapper that gives the pure implementation a mutable interface.
func pureOraclePrelude() string {
	s := unifierCasePrelude
	s = strings.ReplaceAll(s, "unifyAll(makeUnifier(0),", "pUnifyAll(pMake(0),")
	s = strings.ReplaceAll(s, "match result {", "match pErrOf(result) {")
	replace := map[string]string{
		`pairMessage = (u, left, right) -> errorText(u, unifyAll(u, left, right))`:                                                                                                                `pairMessage = (u, left, right) -> pErrorText(pUnifyAll(u, left, right))`,
		`bindRowTest = (u, row) -> both(unified(unifyAll(u, r("r"), row)), equal(resolve(u, r("r")), row))`:                                                                                       `bindRowTest = (u, row) -> let result = pUnifyAll(u, r("r"), row) in both(unified(result), equal(pResolve(pStateOf(result), r("r")), row))`,
		`rowOrderTest = (u, left, right, want) -> both(unified(unifyAll(u, left, right)), both(equal(resolve(u, left), want), equal(resolve(u, right), want)))`:                                   `rowOrderTest = (u, left, right, want) -> let result = pUnifyAll(u, left, right) in both(unified(result), both(equal(pResolve(pStateOf(result), left), want), equal(pResolve(pStateOf(result), right), want)))`,
		`sharedTailTest = (u, tail, level) -> both(unified(unifyAll(u, member("io", named("Io"), tail), member("io", named("Io"), tail))), rowHasLacks(resolve(u, tail), "r", level, one("io")))`: `sharedTailTest = (u, tail, level) -> let result = pUnifyAll(u, member("io", named("Io"), tail), member("io", named("Io"), tail)) in both(unified(result), rowHasLacks(pResolve(pStateOf(result), tail), "r", level, one("io")))`,
		`symmetryTest = (u, left, right, want) -> both(unified(unifyAll(u, left, right)), equal(resolve(u, v("a")), want))`:                                                                       `symmetryTest = (u, left, right, want) -> let result = pUnifyAll(u, left, right) in both(unified(result), equal(pResolve(pStateOf(result), v("a")), want))`,
		`selfTest = (u, variable) -> both(unified(unifyAll(u, variable, variable)), equal(resolve(u, variable), variable))`:                                                                       `selfTest = (u, variable) -> let result = pUnifyAll(u, variable, variable) in both(unified(result), equal(pResolve(pStateOf(result), variable), variable))`,
	}
	for old, next := range replace {
		if !strings.Contains(s, old) {
			panic("oracle helper changed: " + old)
		}
		s = strings.ReplaceAll(s, old, next)
	}
	return strings.ReplaceAll(s, "makeUnifier(0)", "pMake(0)")
}

// At module scope each operation gets a new binding. Later reads use its
// returned state. The expression order and all type-building expressions stay
// those of the original fixture. Helpers above handle function-local states.
func pureOracleBody(t *testing.T, source string) string {
	t.Helper()
	file, ds := syntax.Parse("oracle.quill", source)
	if len(ds) != 0 {
		t.Fatalf("oracle parse: %v", ds)
	}
	states := map[string]string{}
	var out strings.Builder
	// steps holds each build step and each binding that reads one. Such a binding
	// is written as a build step too, because a top-level value may not read module
	// state when the module loads (grammar.md S35).
	steps := map[string]bool{}
	readsStep := func(text string) bool {
		for _, name := range oracleIdentifier.FindAllString(text, -1) {
			if steps[name] {
				return true
			}
		}
		return false
	}
	bind := func(name, body string) {
		if readsStep(body) {
			steps[name] = true
			fmt.Fprintf(&out, "%s <- sync(() -> %s)\n", name, body)
			return
		}
		fmt.Fprintf(&out, "%s = %s\n", name, body)
	}
	serial := 0
	var rewrite func(syntax.Expr) string
	rewrite = func(expr syntax.Expr) string {
		span := expr.Info().Span
		if call, ok := expr.(*syntax.Call); ok {
			if name, ok := call.Function.(*syntax.Name); ok {
				args := make([]string, len(call.Arguments))
				for i, arg := range call.Arguments {
					args[i] = rewrite(arg)
				}
				switch name.Text {
				case "makeUnifier":
					return "pMake(" + strings.Join(args, ", ") + ")"
				case "resolve":
					state := args[0]
					if current, ok := states[state]; ok {
						state = current
					}
					return "pResolve(" + state + ", " + args[1] + ")"
				case "errorText":
					return "pErrorText(" + args[1] + ")"
				case "unifyAll":
					state := args[0]
					if current, ok := states[state]; ok {
						state = current
					}
					serial++
					result := fmt.Sprintf("oracleResult%d", serial)
					bind(result, fmt.Sprintf("pUnifyAll(%s, %s, %s)", state, args[1], args[2]))
					if _, tracked := states[args[0]]; tracked {
						next := fmt.Sprintf("oracleState%d", serial)
						bind(next, "pStateOf("+result+")")
						states[args[0]] = next
					}
					return result
				default:
					return name.Text + "(" + strings.Join(args, ", ") + ")"
				}
			}
		}
		children := oracleExprChildren(expr)
		sort.Slice(children, func(i, j int) bool {
			return children[i].Info().Span.Start.Offset < children[j].Info().Span.Start.Offset
		})
		var b strings.Builder
		cursor := span.Start.Offset
		for _, child := range children {
			cs := child.Info().Span
			b.WriteString(source[cursor:cs.Start.Offset])
			b.WriteString(rewrite(child))
			cursor = cs.End.Offset
		}
		b.WriteString(source[cursor:span.End.Offset])
		return b.String()
	}
	for _, decl := range file.Declarations {
		switch d := decl.(type) {
		case *syntax.ValueDecl:
			body := rewrite(d.Body)
			bind(d.Name, body)
			if strings.HasPrefix(body, "pMake(") {
				states[d.Name] = d.Name
			}
		case *syntax.BuildStepDecl:
			// A step builds fixture state, such as a shared Ref of arguments, inside a
			// lambda that rewrite cannot thread, so it is kept as written and may not
			// call the unifier.
			span := d.Body.Info().Span
			body := source[span.Start.Offset:span.End.Offset]
			for _, operation := range []string{"makeUnifier(", "unifyAll(", "resolve(", "errorText("} {
				if strings.Contains(body, operation) {
					t.Fatalf("build step %s calls %s and needs explicit threading", d.Name, operation)
				}
			}
			steps[d.Name] = true
			fmt.Fprintf(&out, "%s <- %s\n", d.Name, body)
		case *syntax.MainDecl:
			body := rewrite(d.Body)
			fmt.Fprintf(&out, "main = %s\n", body)
		default:
			t.Fatalf("stateful fixture declaration %T needs explicit threading", decl)
		}
	}
	return out.String()
}

// oracleIdentifier matches a lower-case name in fixture text.
var oracleIdentifier = regexp.MustCompile(`\b[a-z]\w*\b`)

func oracleExprChildren(expr syntax.Expr) []syntax.Expr {
	var out []syntax.Expr
	switch e := expr.(type) {
	case *syntax.Call:
		out = append(out, e.Function)
		out = append(out, e.Arguments...)
	case *syntax.Construct:
		out = append(out, e.Constructor)
		for _, f := range e.Fields {
			out = append(out, f.Value)
		}
	case *syntax.Binary:
		out = []syntax.Expr{e.Left, e.Right}
	case *syntax.Unary:
		out = []syntax.Expr{e.Operand}
	case *syntax.Select:
		out = []syntax.Expr{e.Value}
	case *syntax.Array:
		for _, v := range e.Elements {
			out = append(out, v.Value)
		}
	case *syntax.Name, *syntax.Literal:
	default:
		panic(fmt.Sprintf("oracle expression %T needs explicit threading", expr))
	}
	return out
}

type unifierMeasurement struct {
	result       map[string]any
	milliseconds float64
	bytes        int
	gzipBytes    int
}

// Time module evaluation and execution after Node has started. Compilation and
// process startup must not hide the cost of small unifier cases.
func measureUnifierSource(t *testing.T, source string) (unifierMeasurement, error) {
	t.Helper()
	return prepareUnifierSource(t, source)()
}

func prepareUnifierSource(t *testing.T, source string) func() (unifierMeasurement, error) {
	t.Helper()
	js := emitCompilerTypesSource(t, "oracle.quill", source)
	var compressed bytes.Buffer
	w := gzip.NewWriter(&compressed)
	if _, err := w.Write([]byte(js)); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "program.mjs"), []byte(js), 0600); err != nil {
		t.Fatal(err)
	}
	runner := filepath.Join(dir, "run.mjs")
	if err := os.WriteFile(runner, []byte(`const start = performance.now();
const {$run} = await import('./program.mjs');
const exit = await $run();
const [result, ok] = exit.value();
if (!ok) process.exit(1);
console.log(JSON.stringify({result, milliseconds: performance.now() - start}));
`), 0600); err != nil {
		t.Fatal(err)
	}
	return func() (unifierMeasurement, error) {
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		output, err := exec.CommandContext(ctx, "node", runner).CombinedOutput()
		if err != nil {
			return unifierMeasurement{}, fmt.Errorf("node: %w\n%s", err, output)
		}
		var value struct {
			Result       map[string]any `json:"result"`
			Milliseconds float64        `json:"milliseconds"`
		}
		if err := json.Unmarshal(output, &value); err != nil {
			return unifierMeasurement{}, fmt.Errorf("json: %w\n%s", err, output)
		}
		return unifierMeasurement{result: value.Result, milliseconds: value.Milliseconds, bytes: len(js), gzipBytes: compressed.Len()}, nil
	}
}

// Probe the original shape on the default Node stack, then measure all three
// implementations at each passing size. Depth and binding count grow together;
// the shared-branch depth remains the original 60.
func TestPureUnifierPathologicalFamily(t *testing.T) {
	libraries := unifierLibraries(t)
	sizes := []int{64, 128, 256, 512, 1024, 1216, 2048, 4096}
	if *unifierDepth > 0 {
		sizes = []int{*unifierDepth}
	}
	largest := 0
	for _, size := range sizes {
		body := pathologicalBody(t, size)
		refSource := libraries["Ref"] + "\n" + unifierCasePrelude + "\n" + body
		ref, err := measureUnifierSource(t, refSource)
		if err != nil {
			if *unifierDepth > 0 || !strings.Contains(err.Error(), "Maximum call stack size exceeded") {
				t.Fatal(err)
			}
			t.Logf("Ref default-stack boundary: size=%d fails with RangeError; largest tested passing size=%d", size, largest)
			// Locate the largest passing size on a grid of 64, without pretending
			// that a host-stack boundary is a portable language guarantee.
			low, high := largest, size
			for high-low > 64 {
				middle := ((low + high) / 128) * 64
				if middle <= low {
					break
				}
				candidate := libraries["Ref"] + "\n" + unifierCasePrelude + "\n" + pathologicalBody(t, middle)
				result, probeError := measureUnifierSource(t, candidate)
				if probeError != nil {
					if !strings.Contains(probeError.Error(), "Maximum call stack size exceeded") {
						t.Fatal(probeError)
					}
					high = middle
				} else {
					if result.result["pass"] != true {
						t.Fatalf("Ref assertion at size %d: %s", middle, mustJSON(t, result.result))
					}
					low = middle
				}
			}
			if low > largest {
				measurePathologicalPair(t, libraries, low)
				largest = low
			}
			t.Logf("Ref boundary bracket on this run: %d passes, %d fails; grid=64", low, high)
			break
		}
		if ref.result["pass"] != true {
			t.Fatalf("Ref assertion at size %d: %s", size, mustJSON(t, ref.result))
		}
		measurePathologicalPair(t, libraries, size)
		largest = size
	}
}

func measurePathologicalPair(t *testing.T, libraries map[string]string, size int) {
	t.Helper()
	if *unifierSamples < 1 {
		t.Fatal("unifier-samples must be positive")
	}
	sources := map[string]string{
		"Ref":  libraries["Ref"] + "\n" + unifierCasePrelude + "\n" + pathologicalBody(t, size),
		"list": libraries["list"] + "\n" + pureOraclePrelude() + "\n" + purePathologicalBody(size),
		"tree": libraries["tree"] + "\n" + pureOraclePrelude() + "\n" + purePathologicalBody(size),
	}
	times := map[string][]float64{}
	measure := map[string]func() (unifierMeasurement, error){}
	for _, version := range []string{"Ref", "list", "tree"} {
		measure[version] = prepareUnifierSource(t, sources[version])
	}
	sizes := map[string]unifierMeasurement{}
	for i := 0; i < *unifierSamples; i++ {
		// Rotate order so each implementation gets each position.
		versions := []string{"Ref", "list", "tree"}
		for j := range versions {
			version := versions[(i+j)%len(versions)]
			measurement, err := measure[version]()
			if err != nil {
				t.Fatalf("%s size=%d: %v", version, size, err)
			}
			if measurement.result["pass"] != true {
				t.Fatalf("%s size=%d assertion: %s", version, size, mustJSON(t, measurement.result))
			}
			times[version] = append(times[version], measurement.milliseconds)
			sizes[version] = measurement
		}
	}
	ref, list, tree := timingMedian(times["Ref"]), timingMedian(times["list"]), timingMedian(times["tree"])
	t.Logf("family depth=%d bindings=%d branch=60 samples=%d Ref=%.3fms list=%.3fms tree=%.3fms tree/Ref=%.3f tree/list=%.3f emitted bytes Ref=%d list=%d tree=%d", size, size, *unifierSamples, ref, list, tree, tree/ref, tree/list, sizes["Ref"].bytes, sizes["list"].bytes, sizes["tree"].bytes)
	for _, version := range []string{"Ref", "list", "tree"} {
		v := times[version]
		t.Logf("sample depth=%d version=%s median=%.3fms min=%.3fms max=%.3fms raw=%d gzip=%d times=%v", size, version, timingMedian(v), v[0], v[len(v)-1], sizes[version].bytes, sizes[version].gzipBytes, v)
	}
}

func timingMedian(values []float64) float64 {
	sort.Float64s(values)
	middle := len(values) / 2
	if len(values)%2 == 0 {
		return (values[middle-1] + values[middle]) / 2
	}
	return values[middle]
}

func pathologicalBody(t *testing.T, size int) string {
	t.Helper()
	for _, c := range compilerTypesOracleCases() {
		if c.name == "TestPathologicalDoesNotHang" {
			body := strings.Replace(c.body, "deepType(20000)", fmt.Sprintf("deepType(%d)", size), 1)
			return strings.Replace(body, "manyBindings(2000)", fmt.Sprintf("manyBindings(%d)", size), 1)
		}
	}
	t.Fatal("pathological oracle case missing")
	return ""
}

// These are the same input builders, binding operations and assertions as the
// pathological oracle, with returned states named at each operation.
func purePathologicalBody(size int) string {
	return fmt.Sprintf(`
type FamilyResult = FamilyValue { state: PUnifier, pass: bool }
let rec familyBranches = (depth, state, pass) ->
 if depth == 0 then
  let result = pUnifyAll(state, v("v"), sharedChain(60, tyInt)) in
  FamilyValue { state: pStateOf(result), pass: both(pass, unified(result)) }
 else
  let result = pUnifyAll(state, v("v" ++ stones(depth - 1)), duplicate(v("v" ++ stones(depth)))) in
  familyBranches(depth - 1, pStateOf(result), both(pass, unified(result)))
bottom = pUnifyAll(pMake(0), v("v" ++ stones(60)), tyInt)
branchPass = match familyBranches(60, pStateOf(bottom), unified(bottom)) { FamilyValue { pass: pass } -> pass }
outer = TyVar { name: "outer", level: 1 }
bottomVar = TyVar { name: "bottom", level: 1 }
let rec deepType = depth -> match depth == 0 { true -> bottomVar, false -> arrow(tyBool, deepType(depth - 1)) }
outerType = deepType(%d)
outerBinding = pUnifyAll(pMake(0), outer, outerType)
let rec familyBindings = (count, state, pass) ->
 if count == 0 then FamilyValue { state: state, pass: pass }
 else
  let x = pUnifyAll(state, TyVar { name: "x" ++ stones(count - 1), level: 2 }, arrow(outer, tyBool)) in
  let y = pUnifyAll(pStateOf(x), outer, TyVar { name: "y" ++ stones(count - 1), level: 2 }) in
  familyBindings(count - 1, pStateOf(y), both(pass, both(unified(x), unified(y))))
many = familyBindings(%d, pStateOf(outerBinding), yes)
main = match many { FamilyValue { state: state, pass: manyPass } ->
 ok(TestResult { pass: both(branchPass, both(unified(outerBinding), both(manyPass, both(equal(pResolve(state, bottomVar), bottomVar), both(equal(pResolve(state, TyVar { name: "x", level: 2 }), arrow(outerType, tyBool)), equal(pResolve(state, TyVar { name: "y", level: 2 }), outerType)))))), message: "" })
}
`, size, size)
}

func TestPureUnifierStructuralCycle(t *testing.T) {
	for _, version := range []string{"list", "tree"} {
		t.Run(version, func(t *testing.T) {
			source := unifierLibraries(t)[version] + "\n" + pureOraclePrelude() + `
args <- sync(() -> Ref.new([]))
cyclic <- sync(() -> TyApply { con: boxCon, args: args })
cycleSet <- sync(() -> Ref.set(args, one(cyclic)))
cyclicResult <- sync(() -> seq(cycleSet, pUnifyAll(pMake(0), v("cycle"), cyclic)))
validResult = pUnifyAll(pMake(0), v("acyclic"), applyOf(boxCon, one(tyInt)))
main = ok(TestResult { pass: both(refused(cyclicResult), both(equal(pResolve(pStateOf(cyclicResult), v("cycle")), v("cycle")), unified(validResult))), message: pErrorText(cyclicResult) })
`
			got := runCompilerTypesSource(t, "pure-cycle.quill", source)
			if got["pass"] != true {
				t.Fatalf("cycle rejection or saved-state restoration: %s", mustJSON(t, got))
			}
			if message, _ := got["message"].(string); !strings.Contains(message, "structural cycle") {
				t.Fatalf("diagnostic: %s", mustJSON(t, got))
			}
		})
	}
}

// The host map supplies expected contents after every update. The guest also
// checks order, cached heights, balance, and the retained previous version.
func TestOrderedMapOperations(t *testing.T) {
	library, err := os.ReadFile("../stdlib/ordered_map.quill")
	if err != nil {
		t.Fatal(err)
	}
	var commands strings.Builder
	commandCount := 0
	model := map[int]int{}
	add := func(key, value int, drop bool) {
		commandCount++
		operation := fmt.Sprintf("Put { key: %d, value: %d }", key, value)
		if drop {
			operation = fmt.Sprintf("Drop { key: %d }", key)
			delete(model, key)
		} else {
			model[key] = value
		}
		keys := make([]int, 0, len(model))
		for key := range model {
			keys = append(keys, key)
		}
		sort.Ints(keys)
		entries := make([]string, 0, len(keys))
		for _, key := range keys {
			entries = append(entries, fmt.Sprintf("Entry { key: %d, value: %d }", key, model[key]))
		}
		fmt.Fprintf(&commands, "Command { operation: %s, expected: [%s] },\n", operation, strings.Join(entries, ","))
	}
	// Extreme keys must compare correctly without subtracting them, since their
	// difference exceeds the safe integer range. Replacement and repeated removal
	// must preserve the other entries and each preceding version.
	for _, key := range []int{-9007199254740991, 0, 9007199254740991} {
		add(key, 1, false)
		add(key, 2, false)
	}
	for _, key := range []int{0, -9007199254740991, 9007199254740991} {
		add(key, 0, true)
		add(key, 0, true)
	}
	// Ascending and descending runs force both single rotations; this permutation
	// and mixed updates also exercise the inner-child rotations and root removal.
	for i := -24; i <= 24; i++ {
		add(i, i*7, false)
	}
	for i := 24; i >= -24; i-- {
		add(i, 0, true)
	}
	rng := rand.New(rand.NewSource(1))
	for _, i := range rng.Perm(49) {
		add(i-24, i, false)
	}
	for i := 0; i < 120; i++ {
		add(rng.Intn(61)-30, rng.Intn(1000), rng.Intn(3) == 0)
	}
	for i := -30; i <= 30; i++ {
		add(i, 0, true)
	}
	source := string(library) + `
type Entry = { key: int, value: int }
type Operation = Put { key: int, value: int } | Drop { key: int }
type Command = { operation: Operation, expected: Array<Entry> }
type Bounds = NoBound | Bound { value: int }
type Check = { valid: bool, height: int, count: int }
type MapTestResult = { pass: bool, commands: int }
nonnegative : (n: int) -> unit requires n >= 0
nonnegative = n -> ()
below = (limit, key) -> match limit { NoBound -> true, Bound { value: value } -> key < value }
above = (limit, key) -> match limit { NoBound -> true, Bound { value: value } -> value < key }
verify : (map: OrderedMap<int>, low: Bounds, high: Bounds) -> Check
let rec verify = (map, low, high) -> match map {
 MapEmpty -> Check { valid: true, height: 0, count: 0 },
 MapNode { left: left, key: key, right: right, height: stored } ->
  let lc = verify(left, low, Bound { value: key }) in
  let rc = verify(right, Bound { value: key }, high) in
  Check { valid: lc.valid and rc.valid and above(low, key) and below(high, key) and stored == maximum(lc.height, rc.height) + 1 and lc.height <= rc.height + 1 and rc.height <= lc.height + 1, height: maximum(lc.height, rc.height) + 1, count: lc.count + rc.count + 1 }
}
contents : OrderedMap<int> -> Array<Entry>
contents = map -> fold(map, [], (entries, key, value) -> [...entries, Entry { key: key, value: value }])
sameEntries : (left: Array<Entry>, right: Array<Entry>) -> bool
let rec sameEntries = (left, right) -> match left {
 [] -> match right { [] -> true, [h, ...t] -> false },
 [h, ...t] -> match right { [] -> false, [rh, ...rt] -> h.key == rh.key and h.value == rh.value and sameEntries(t, rt) }
}
reads : (map: OrderedMap<int>, entries: Array<Entry>) -> bool
let rec reads = (map, entries) -> match entries {
 [] -> true,
 [head, ...rest] -> match lookup(map, head.key) { Missing -> false, Found { value: value } -> value == head.value and reads(map, rest) }
}
execute : (commands: Array<Command>, map: OrderedMap<int>, previous: Array<Entry>, pass: bool, count: int) -> MapTestResult
let rec execute = (commands, map, previous, pass, count) -> match commands {
 [] -> let finalSize = size(map) in MapTestResult { pass: pass and finalSize == 0 and nonnegative(finalSize) == (), commands: count },
 [command, ...rest] ->
  let next = match command.operation { Put { key: key, value: value } -> insert(map, key, value), Drop { key: key } -> remove(map, key) } in
  let check = verify(next, NoBound, NoBound) in
  let nextSize = size(next) in
  let sizeCheck = nonnegative(nextSize) == () in
  execute(rest, next, command.expected, pass and check.valid and sizeCheck and nextSize == check.count and sameEntries(contents(next), command.expected) and reads(next, command.expected) and sameEntries(contents(map), previous), count + 1)
}
commands : Array<Command>
commands = [
` + strings.TrimSuffix(commands.String(), ",\n") + `
]
main = ok(execute(commands, MapEmpty, [], true, 0))
`
	got := runCompilerTypesSource(t, "map-operations.quill", source)
	if got["pass"] != true || got["commands"] != float64(commandCount) {
		t.Fatalf("ordered-map updates: %s", mustJSON(t, got))
	}
}

// These measurements call the emitted indexes directly. Setup, module loading,
// and name construction are outside the timer, so they separate scan cost from
// the full fixture's graph traversal, updates, and unary name generation.
func TestPureUnifierIndexMeasurements(t *testing.T) {
	libraries := unifierLibraries(t)
	dir := t.TempDir()
	for _, version := range []string{"Ref", "list", "tree"} {
		fixture := pureIndexFixture(version)
		js := emitCompilerTypesSource(t, "indexes.quill", libraries[version]+"\n"+fixture)
		if err := os.WriteFile(filepath.Join(dir, version+".mjs"), []byte(js), 0600); err != nil {
			t.Fatal(err)
		}
	}
	runner := filepath.Join(dir, "indexes.mjs")
	if err := os.WriteFile(runner, []byte(indexMeasurementRunner), 0600); err != nil {
		t.Fatal(err)
	}
	for _, size := range []int{64, 128, 256, 512, 1024, 1216} {
		times := map[string]map[string][]float64{}
		for sample := 0; sample < *unifierSamples; sample++ {
			versions := []string{"Ref", "list", "tree"}
			for offset := range versions {
				version := versions[(sample+offset)%len(versions)]
				ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
				output, err := exec.CommandContext(ctx, "node", runner, version, fmt.Sprint(size)).CombinedOutput()
				cancel()
				if err != nil {
					t.Fatalf("%s indexes size=%d: %v\n%s", version, size, err, output)
				}
				var result map[string]float64
				if err := json.Unmarshal(output, &result); err != nil {
					t.Fatal(err)
				}
				if times[version] == nil {
					times[version] = map[string][]float64{}
				}
				for index, duration := range result {
					times[version][index] = append(times[version][index], duration)
				}
			}
		}
		for _, version := range []string{"Ref", "list", "tree"} {
			for _, index := range []string{"names", "keys", "pairs", "memo", "ids"} {
				values := times[version][index]
				if len(values) == 0 {
					continue
				}
				t.Logf("index size=%d version=%s kind=%s samples=%d queries=%d median=%.3fms min=%.3fms max=%.3fms times=%v", size, version, index, len(values), 16*(size+1), timingMedian(values), values[0], values[len(values)-1], values)
			}
		}
	}
}

func pureIndexFixture(version string) string {
	if version == "Ref" {
		return `
measureCellEmpty : int -> Map<string, VarSlot>
measureCellEmpty = ignored -> Map.new(())
measureCellAdd : (Map<string, VarSlot>, int, string) -> Map<string, VarSlot>
measureCellAdd = (cells, id, name) -> seq(Map.set(cells, name, SomeVar { cell: mkFreshVar(name, no, 0, []) }), cells)
measureName = (cells, name) -> match getVar(cells, name) { NoVar -> no, SomeVar { cell: cell } -> yes }
measureKeyEmpty : int -> Map<NodeKey, int>
measureKeyEmpty = ignored -> Map.new(())
measureKeyAdd : (Map<NodeKey, int>, NodeKey) -> Map<NodeKey, int>
measureKeyAdd = (keys, key) -> seq(Map.set(keys, key, 1), keys)
measureKeyHas : (Map<NodeKey, int>, NodeKey) -> bool
measureKeyHas = (keys, key) -> Map.has(keys, key)
measurePairEmpty : int -> Map<SeenPair, bool>
measurePairEmpty = ignored -> Map.new(())
measurePairAdd = (pairs, key) -> seq(Map.set(pairs, seenPairKey(key, key), yes), pairs)
measurePairHas = (pairs, typ) -> pairSeen(pairs, typ, typ)
measureMemoEmpty : int -> Map<NodeKey, OptionType>
measureMemoEmpty = ignored -> Map.new(())
measureMemoAdd = (memo, key) -> memoRemember(memo, key, tyInt)
measureMemoHas = (memo, key) -> match memoLookup(memo, key) { NoType -> no, SomeType { typ: typ } -> yes }
`
	}
	cells := `measureCellEmpty = ignored -> PNoCells
measureCellAdd = (cells, id, name) -> PCellEntry { cell: PCellValue { id: id, name: name, row: no, level: 0, lacks: [], bound: NoType }, rest: cells }
`
	if version == "tree" {
		cells = `measureCellEmpty = ignored -> PCellIndex { entries: MapEmpty, names: PNoNames }
measureCellAdd = (cells, id, name) -> match cells { PCellIndex { entries: entries, names: names } -> PCellIndex { entries: insert(entries, id, PCellValue { id: id, name: name, row: no, level: 0, lacks: [], bound: NoType }), names: PName { name: name, id: id, rest: names } } }
`
	}
	return cells + `
measureName = (cells, name) -> match pByName(cells, name) { PMissing -> no, PPresent { cell: cell } -> yes }
measureId = (cells, id) -> match pById(cells, id) { PMissing -> no, PPresent { cell: cell } -> yes }
measureKeyEmpty = ignored -> PNoKeys
measureKeyAdd = (keys, key) -> PKey { key: key, rest: keys }
measureKeyHas = (keys, key) -> pKeyIn(keys, key)
measurePairEmpty = ignored -> PNoPairs
measurePairAdd = (pairs, key) -> PPair { left: key, right: key, rest: pairs }
measurePairHas = (pairs, typ) -> pSeenPair(pairs, nodeKey(typ), nodeKey(typ))
measureMemoEmpty = ignored -> PNoMemo
measureMemoAdd = (memo, key) -> PMemoEntry { key: key, typ: tyInt, rest: memo }
measureMemoHas = (memo, key) -> match pMemoFind(memo, key) { NoType -> no, SomeType { typ: typ } -> yes }
`
}

const indexMeasurementRunner = `
const [version, text] = process.argv.slice(2);
const size = Number(text);
const q = await import('./' + version + '.mjs');
const names = Array.from({length: size}, (_, i) => 'n' + String(i).padStart(6, '0'));
const types = names.map(() => q.arrow(q.tyInt, q.tyBool));
const keys = types.map(q.nodeKey);
let cells = q.measureCellEmpty(0), visited = q.measureKeyEmpty(0);
let pairs = q.measurePairEmpty(0), memo = q.measureMemoEmpty(0);
for (let i = 0; i < size; i++) {
  cells = q.measureCellAdd(cells, i, names[i]);
  visited = q.measureKeyAdd(visited, keys[i]);
  pairs = q.measurePairAdd(pairs, keys[i]);
  memo = q.measureMemoAdd(memo, keys[i]);
}
const missing = q.arrow(q.tyInt, q.tyBool);
names.push('absent'); types.push(missing); keys.push(q.nodeKey(missing));
const queries = {
  names: i => q.measureName(cells, names[i]),
  keys: i => q.measureKeyHas(visited, keys[i]),
  pairs: i => q.measurePairHas(pairs, types[i]),
  memo: i => q.measureMemoHas(memo, keys[i]),
};
if (version !== 'Ref') queries.ids = i => q.measureId(cells, i);
const durations = {};
for (const [kind, query] of Object.entries(queries)) {
  // Check every hit and the absent key, then warm the same operation.
  for (let i = 0; i <= size; i++) {
    if (query(i) !== (i < size)) throw new Error(kind + ' incorrect at ' + i);
  }
  for (let round = 0; round < 16; round++) for (let i = 0; i <= size; i++) query(i);
  let hits = 0;
  const start = performance.now();
  for (let round = 0; round < 16; round++) for (let i = 0; i <= size; i++) hits += Number(query(i));
  durations[kind] = performance.now() - start;
  if (hits !== 16 * size) throw new Error(kind + ' timed checksum');
}
console.log(JSON.stringify(durations));
`
