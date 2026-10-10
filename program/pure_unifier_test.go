package program_test

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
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
	library := pureUnifierLibrary(t)
	count := 0
	var refTotal, pureTotal float64
	for _, c := range compilerTypesOracleCases() {
		if overflowsPureStack[c.name] {
			continue
		}
		t.Run(c.name, func(t *testing.T) {
			ref, refTime, err := measureUnifierSource(t, library+"\n"+unifierCasePrelude+"\n"+c.body)
			if err != nil {
				t.Fatal(err)
			}
			pureBody := pureOracleBody(t, c.body)
			pure, pureTime, err := measureUnifierSource(t, library+"\n"+pureOraclePrelude()+"\n"+pureBody)
			if err != nil {
				t.Fatalf("%v\n%s", err, pureBody)
			}
			for version, got := range map[string]map[string]any{"Ref": ref, "persistent": pure} {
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
			}
			count++
			refTotal += refTime
			pureTotal += pureTime
			t.Logf("Ref=%.3fms persistent=%.3fms ratio=%.3f", refTime, pureTime, pureTime/refTime)
		})
	}
	t.Logf("oracle: %d cases; Ref=%.3fms persistent=%.3fms ratio=%.3f; excludes Node startup and compilation", count, refTotal, pureTotal, pureTotal/refTotal)
}

func pureUnifierLibrary(t *testing.T) string {
	t.Helper()
	prototype, err := os.ReadFile("compiler/types/pure_unifier.quill")
	if err != nil {
		t.Fatal(err)
	}
	return string(compilerTypesSource(t, "compiler/types/types.quill")) + "\n" + string(prototype)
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
					fmt.Fprintf(&out, "%s = pUnifyAll(%s, %s, %s)\n", result, state, args[1], args[2])
					if _, tracked := states[args[0]]; tracked {
						next := fmt.Sprintf("oracleState%d", serial)
						fmt.Fprintf(&out, "%s = pStateOf(%s)\n", next, result)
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
			fmt.Fprintf(&out, "%s = %s\n", d.Name, body)
			if strings.HasPrefix(body, "pMake(") {
				states[d.Name] = d.Name
			}
		case *syntax.MainDecl:
			body := rewrite(d.Body)
			fmt.Fprintf(&out, "main = %s\n", body)
		default:
			t.Fatalf("stateful fixture declaration %T needs explicit threading", decl)
		}
	}
	return out.String()
}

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

// Time module evaluation and execution after Node has started. Compilation and
// process startup must not hide the cost of small unifier cases.
func measureUnifierSource(t *testing.T, source string) (map[string]any, float64, error) {
	t.Helper()
	js := emitCompilerTypesSource(t, "oracle.quill", source)
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "program.mjs"), []byte(js), 0600); err != nil {
		t.Fatal(err)
	}
	runner := filepath.Join(dir, "run.mjs")
	if err := os.WriteFile(runner, []byte(`const start = performance.now();
const {run} = await import('./program.mjs');
const exit = await run();
const [result, ok] = exit.value();
if (!ok) process.exit(1);
console.log(JSON.stringify({result, milliseconds: performance.now() - start}));
`), 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	output, err := exec.CommandContext(ctx, "node", runner).CombinedOutput()
	if err != nil {
		return nil, 0, fmt.Errorf("node: %w\n%s", err, output)
	}
	var value struct {
		Result       map[string]any `json:"result"`
		Milliseconds float64        `json:"milliseconds"`
	}
	if err := json.Unmarshal(output, &value); err != nil {
		return nil, 0, fmt.Errorf("json: %w\n%s", err, output)
	}
	return value.Result, value.Milliseconds, nil
}

// Probe the original shape on the default Node stack, then measure both
// implementations at each passing size. Depth and binding count grow together;
// the shared-branch depth remains the original 60.
func TestPureUnifierPathologicalFamily(t *testing.T) {
	library := pureUnifierLibrary(t)
	sizes := []int{64, 128, 256, 512, 1024, 2048, 4096}
	if *unifierDepth > 0 {
		sizes = []int{*unifierDepth}
	}
	largest := 0
	for _, size := range sizes {
		body := pathologicalBody(t, size)
		refSource := library + "\n" + unifierCasePrelude + "\n" + body
		ref, _, err := measureUnifierSource(t, refSource)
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
				candidate := library + "\n" + unifierCasePrelude + "\n" + pathologicalBody(t, middle)
				result, _, probeError := measureUnifierSource(t, candidate)
				if probeError != nil {
					if !strings.Contains(probeError.Error(), "Maximum call stack size exceeded") {
						t.Fatal(probeError)
					}
					high = middle
				} else {
					if result["pass"] != true {
						t.Fatalf("Ref assertion at size %d: %s", middle, mustJSON(t, result))
					}
					low = middle
				}
			}
			if low > largest {
				measurePathologicalPair(t, library, low)
				largest = low
			}
			t.Logf("Ref boundary bracket on this run: %d passes, %d fails; grid=64", low, high)
			break
		}
		if ref["pass"] != true {
			t.Fatalf("Ref assertion at size %d: %s", size, mustJSON(t, ref))
		}
		measurePathologicalPair(t, library, size)
		largest = size
	}
}

func measurePathologicalPair(t *testing.T, library string, size int) {
	t.Helper()
	if *unifierSamples < 1 {
		t.Fatal("unifier-samples must be positive")
	}
	refSource := library + "\n" + unifierCasePrelude + "\n" + pathologicalBody(t, size)
	pureSource := library + "\n" + pureOraclePrelude() + "\n" + purePathologicalBody(size)
	refTimes, pureTimes := []float64{}, []float64{}
	for i := 0; i < *unifierSamples; i++ {
		// Alternate order to reduce a systematic warm-machine advantage.
		versions := []string{"Ref", "persistent"}
		if i%2 != 0 {
			versions = []string{"persistent", "Ref"}
		}
		for _, version := range versions {
			source := refSource
			if version == "persistent" {
				source = pureSource
			}
			result, duration, err := measureUnifierSource(t, source)
			if err != nil {
				t.Fatalf("%s size=%d: %v", version, size, err)
			}
			if result["pass"] != true {
				t.Fatalf("%s size=%d assertion: %s", version, size, mustJSON(t, result))
			}
			if version == "Ref" {
				refTimes = append(refTimes, duration)
			} else {
				pureTimes = append(pureTimes, duration)
			}
		}
	}
	ref, pure := timingMedian(refTimes), timingMedian(pureTimes)
	t.Logf("family depth=%d bindings=%d branch=60 samples=%d Ref=%.3fms persistent=%.3fms ratio=%.3f", size, size, *unifierSamples, ref, pure, pure/ref)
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
type FamilyResult = | FamilyValue { state: PUnifier, pass: bool }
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
	source := pureUnifierLibrary(t) + "\n" + pureOraclePrelude() + `
args = Ref.new([])
cyclic = TyApply { con: boxCon, args: args }
cycleSet = Ref.set(args, one(cyclic))
cyclicResult = seq(cycleSet, pUnifyAll(pMake(0), v("cycle"), cyclic))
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
}
