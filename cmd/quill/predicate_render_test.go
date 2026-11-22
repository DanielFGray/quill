package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"quill/internal/inspect"
	"strings"
	"testing"

	"quill/internal/testutil"
)

// The predicates a checked build tests outside a `requires` clause (an assume result guard,
// a derived Decode's refinement, an implementation's fact body) lower the checker's typed
// expression, as a clause does (design.md#checked-run item 4).

// TestCheckedRunAssumeLayerGuardFires runs the assume-layer program with a twin whose
// postStore.select returns a post that breaks canSee. The fact's body compares against a
// nullary constructor. The honest store passes the guard and the twin trips it.
func TestCheckedRunAssumeLayerGuardFires(t *testing.T) {
	honest := runStoresSelect(t, "")
	if honest != "ok" {
		t.Fatalf("honest select: %s; want ok", honest)
	}
	twin := runStoresSelect(t, "who + 1, privacy: Private")
	if !strings.HasPrefix(twin, "RefinementViolation: stores was assumed to return a value with canSee(who, p); result") {
		t.Fatalf("twin select: %s; want a RefinementViolation of canSee", twin)
	}
}

// runStoresSelect builds the assume-layer program with its `stores` exported, replacing the
// owner and privacy of the post that select returns when owner is not empty, and reports
// how running the Effect and calling postStore.select(1) ended.
func runStoresSelect(t *testing.T, owner string) string {
	t.Helper()
	replacements := []string{"\nassume stores :", "\npub assume stores :"}
	if owner != "" {
		replacements = append(replacements, "select: who -> [MkPst { owner: who, privacy: Public }]", "select: who -> [MkPst { owner: "+owner+" }]")
	}
	out := buildRegressChecked(t, "assume-layer-accepted", replacements...)
	runtime, err := filepath.Abs("../../runtime/js/index.js")
	if err != nil {
		t.Fatal(err)
	}
	writeDriveModule(t, out)
	driver := `import { Run } from ` + mustJSON(t, runtime) + `;
const { stores } = await import("./a.js");
const exit = await Run(stores, new Map());
const [layer] = exit.value();
let outcome = "ok";
try { layer.postStore.select(1); } catch (thrown) { outcome = thrown.name + ": " + thrown.message; }
console.log(JSON.stringify(outcome));
`
	writeFixture(t, filepath.Join(out, "drive.mjs"), driver)
	stdout, err := testutil.NodeCommand(nil, "node", filepath.Join(out, "drive.mjs")).Output()
	if err != nil {
		t.Fatalf("node: %v\n%s", err, stdout)
	}
	var outcome string
	if err := json.Unmarshal(stdout, &outcome); err != nil {
		t.Fatalf("driver output %q: %v", stdout, err)
	}
	return outcome
}

// TestCheckedRunDerivedDecodeCallsFact decodes through an inline refinement whose predicate
// calls a module fact. The decoder tests the fact's body: an ordered range decodes and a
// reversed one is rejected.
func TestCheckedRunDerivedDecodeCallsFact(t *testing.T) {
	src := t.TempDir()
	writeFixture(t, filepath.Join(src, "a.quill"), `import "quill/prelude"

fact ordered(r) = r.start < r.end
type Packet = { range: { start: int, end: int } where r -> ordered(r) } derive (Decode, Encode)

pub readPacket : Unknown -> Result<DecodeError, Packet>
readPacket = u -> Decode.decode(u)
`)
	out := buildChecked(t, filepath.Join(src, "a.quill"))
	accepted, _ := callUnderNode(t, out, "./a.js", "readPacket", "{ range: { start: 1, end: 2 } }")
	if !strings.Contains(accepted, `"_tag":"Ok"`) {
		t.Fatalf("ordered range decoded to %s; want Ok", accepted)
	}
	rejected, _ := callUnderNode(t, out, "./a.js", "readPacket", "{ range: { start: 2, end: 1 } }")
	if !strings.Contains(rejected, `"_tag":"Err"`) {
		t.Fatalf("reversed range decoded to %s; want Err", rejected)
	}
}

// TestCheckedRunFactBodyWithConstructor renders an implementation's fact whose body
// compares with a nullary constructor, and tests it through the dictionary.
func TestCheckedRunFactBodyWithConstructor(t *testing.T) {
	dir := t.TempDir()
	source := `type Tier = Free | Paid
type Account = Acct { tier: Tier, id: int }

protocol Gate<a> {
  fact open(y: a),
  pass: (x: a) -> a requires open(x)
}

implement Gate<Account> {
  fact open(y) = y.tier == Paid,
  pass = x -> x
}

pub wrap : Gate<a> => (x: a) -> a requires Gate.open(x)
wrap = x -> Gate.pass(x)

main = ok(())
`
	writeFixture(t, filepath.Join(dir, "fact.quill"), source)
	runtime, err := filepath.Abs("../../runtime/js/index.js")
	if err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(dir, "out")
	if err := build(filepath.Join(dir, "fact.quill"), inspect.Input{Runtime: runtime, Checked: true}, out); err != nil {
		t.Fatal(err)
	}
	probe := `import * as m from "./fact.js";
const key = Object.keys(m).find((name) => name.startsWith("__quill_dictionary_") && Buffer.from(name.slice(19), "hex").toString().includes("Account"));
const attempt = (run) => { try { run(); return "ok"; } catch (thrown) { return thrown.name + ": " + thrown.message; } };
const account = (tier) => ({ _tag: "Acct", tier, id: 1 });
console.log(JSON.stringify([
  attempt(() => m.wrap(m[key], account("Paid"))),
  attempt(() => m.wrap(m[key], account("Free"))),
]));
`
	if err := os.WriteFile(filepath.Join(out, "probe.mjs"), []byte(probe), 0o644); err != nil {
		t.Fatal(err)
	}
	stdout, err := testutil.NodeCommand(nil, "node", filepath.Join(out, "probe.mjs")).Output()
	if err != nil {
		t.Fatalf("node: %v", err)
	}
	var got []string
	if err := json.Unmarshal(stdout, &got); err != nil {
		t.Fatalf("probe output %q: %v", stdout, err)
	}
	if len(got) != 2 || got[0] != "ok" || !strings.HasPrefix(got[1], "RefinementViolation: wrap requires Gate.open(x); arguments") {
		t.Fatalf("outcomes %q: want ok for a paid account and a RefinementViolation for a free one", got)
	}
}

// TestCheckedRunGenericOperatorsUseTheInstance runs clauses whose terms apply `+` and `%`
// to a generic type: an inferred precondition (the unannotated wrapper's demand) and
// written ones. The instance for a record type defines both operations and a fact over
// their results, so a clause that applied JavaScript's operators to the records would
// compute a string or NaN and judge the fact wrongly (design.md#operator-protocols).
func TestCheckedRunGenericOperatorsUseTheInstance(t *testing.T) {
	dir := t.TempDir()
	source := `type Clock = Hours { value: int }

implement Add<Clock, Clock, Clock> {
  add = (x, y) -> Hours { value: x.value + y.value }
}

implement Rem<Clock, Clock, Clock> {
  fact remainable(x, y) = x.value < 100 and y.value != 0,
  rem = (x, y) -> Hours { value: x.value % y.value }
}

pub inferred = (n, m) -> (n + m) % m

pub written : Rem<a, a, a> => (n: a, m: a) -> a requires Rem.remainable(n, m)
written = (n, m) -> n % m

pub writtenTerm : Rem<a, a, a> => (n: a, m: a) -> a requires Rem.remainable(n, m) and Rem.remainable(n % m, m)
writtenTerm = (n, m) -> n % m

pub writtenChain : (Add<a, a, a>, Rem<a, a, a>) => (n: a, m: a) -> a requires Rem.remainable(n + m, m)
writtenChain = (n, m) -> (n + m) % m

main = ok(())
`
	writeFixture(t, filepath.Join(dir, "op.quill"), source)
	runtime, err := filepath.Abs("../../runtime/js/index.js")
	if err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(dir, "out")
	if err := build(filepath.Join(dir, "op.quill"), inspect.Input{Runtime: runtime, Checked: true}, out); err != nil {
		t.Fatal(err)
	}
	probe := `import * as m from "./op.js";
const dictionary = (protocol) => m[Object.keys(m).find((name) => name.startsWith("__quill_dictionary_") && Buffer.from(name.slice(19), "hex").toString().includes('"' + protocol + '"'))];
const add = dictionary("Add"), rem = dictionary("Rem");
const attempt = (run) => { try { run(); return "ok"; } catch (thrown) { return thrown.name + ": " + thrown.message.split(";")[0]; } };
const hours = (value) => ({ _tag: "Hours", value });
console.log(JSON.stringify([
  attempt(() => m.inferred(add, rem, hours(30), hours(30))),
  attempt(() => m.inferred(add, rem, hours(60), hours(60))),
  attempt(() => m.inferred(add, rem, hours(5), hours(0))),
  attempt(() => m.written(rem, hours(30), hours(7))),
  attempt(() => m.written(rem, hours(30), hours(0))),
  attempt(() => m.writtenTerm(rem, hours(50), hours(30))),
  attempt(() => m.writtenTerm(rem, hours(50), hours(0))),
  attempt(() => m.writtenChain(add, rem, hours(30), hours(30))),
  attempt(() => m.writtenChain(add, rem, hours(60), hours(60))),
]));
`
	writeFixture(t, filepath.Join(out, "probe.mjs"), probe)
	stdout, err := testutil.NodeCommand(nil, "node", filepath.Join(out, "probe.mjs")).Output()
	if err != nil {
		t.Fatalf("node: %v", err)
	}
	var got []string
	if err := json.Unmarshal(stdout, &got); err != nil {
		t.Fatalf("probe output %q: %v", stdout, err)
	}
	want := []string{
		"ok",
		"RefinementViolation: inferred requires Rem.remainable(n + m, m)",
		"RefinementViolation: inferred requires Rem.remainable(n + m, m)",
		"ok",
		"RefinementViolation: written requires Rem.remainable(n, m)",
		"ok",
		"RefinementViolation: writtenTerm requires Rem.remainable(n, m) and Rem.remainable(n % m, m)",
		"ok",
		"RefinementViolation: writtenChain requires Rem.remainable(n + m, m)",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("outcomes:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}
