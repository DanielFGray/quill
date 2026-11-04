package emit

import "testing"

// The derived decoders run in Node. A valid nested payload decodes, with an unknown key
// stripped and an absent and a null Option read as None. A payload with three errors
// reports each one with its path. Each derived encoder's output decodes back to the same
// value. A field whose type has a hand-written decoder reads it through the adapters.
func TestDerivedDecodeRunsInNode(t *testing.T) {
	js := emitSource(t, `import "quill/prelude"
type Inner = { n: int, label: Option<string> } derive (Decode, Encode)
type Shape = Circle { radius: int } | Empty derive (Decode, Encode)
type Outer = { inner: Inner, tags: Array<Inner>, shape: Shape } derive (Decode, Encode)
type List = Nil | Cons { head: int, tail: List } derive (Decode, Encode)
type Flag = On | Off derive (Decode, Encode)
type Stamp = Fixed | Other
implement Decode<Stamp> {
  decode = u -> Ok { value: Fixed }
}
type Refused = Nope
implement Decode<Refused> {
  decode = u -> Err { cause: DecodeFailed { failures: [FailedAt { path: "$", expected: "Refused", found: "other" }] } }
}
type Gate = { stamp: Stamp } derive (Decode)
type Closed = { refused: Refused } derive (Decode)
pub readOuter : Unknown -> Result<DecodeError, Outer>
readOuter = u -> Decode.decode(u)
pub writeOuter : Outer -> Unknown
writeOuter = o -> Encode.encode(o)
pub readList : Unknown -> Result<DecodeError, List>
readList = u -> Decode.decode(u)
pub writeList : List -> Unknown
writeList = l -> Encode.encode(l)
pub readFlag : Unknown -> Result<DecodeError, Flag>
readFlag = u -> Decode.decode(u)
pub writeFlag : Flag -> Unknown
writeFlag = f -> Encode.encode(f)
pub readGate : Unknown -> Result<DecodeError, Gate>
readGate = u -> Decode.decode(u)
pub readClosed : Unknown -> Result<DecodeError, Closed>
readClosed = u -> Decode.decode(u)
`)
	runner := `import * as m from "./program.mjs";
const valid = { inner: { n: 1, label: "a", extra: 9 }, tags: [{ n: 2 }], shape: { _tag: "Circle", radius: 3 } };
const bad = { inner: { n: "x" }, tags: [{ n: 1 }, { n: 2.5 }], shape: { _tag: "Square" } };
const absent = { inner: { n: 0 }, tags: [], shape: { _tag: "Empty" } };
const nulled = { inner: { n: 0, label: null }, tags: [], shape: { _tag: "Empty" } };
const decoded = m.readOuter(valid);
console.log(JSON.stringify([
  decoded,
  m.readOuter(bad),
  m.readOuter(absent),
  m.readOuter(nulled),
  m.readOuter(m.writeOuter(decoded.value)),
  m.readList(m.writeList({ _tag: "Cons", head: 1, tail: { _tag: "Cons", head: 2, tail: { _tag: "Nil" } } })),
  m.readFlag(m.writeFlag("Off")),
  m.readGate({ stamp: "anything" }),
  m.readClosed({ refused: 1 }),
]));
`
	out, err := runNodeOn(t, js, runner)
	if err != nil {
		t.Fatalf("node: %v\n%s", err, out)
	}
	want := `[{"_tag":"Ok","value":{"inner":{"n":1,"label":{"_tag":"Some","value":"a"}},"tags":[{"n":2,"label":{"_tag":"None"}}],"shape":{"_tag":"Circle","radius":3}}},` +
		`{"_tag":"Err","cause":{"failures":[{"path":"$.inner.n","expected":"int","found":"\"x\""},{"path":"$.tags[1].n","expected":"int","found":"2.5"},{"path":"$.shape","expected":"one of \"Circle\", \"Empty\"","found":"\"Square\""}]}},` +
		`{"_tag":"Ok","value":{"inner":{"n":0,"label":{"_tag":"None"}},"tags":[],"shape":{"_tag":"Empty"}}},` +
		`{"_tag":"Ok","value":{"inner":{"n":0,"label":{"_tag":"None"}},"tags":[],"shape":{"_tag":"Empty"}}},` +
		`{"_tag":"Ok","value":{"inner":{"n":1,"label":{"_tag":"Some","value":"a"}},"tags":[{"n":2,"label":{"_tag":"None"}}],"shape":{"_tag":"Circle","radius":3}}},` +
		`{"_tag":"Ok","value":{"_tag":"Cons","head":1,"tail":{"_tag":"Cons","head":2,"tail":{"_tag":"Nil"}}}},` +
		`{"_tag":"Ok","value":"Off"},` +
		`{"_tag":"Ok","value":{"stamp":"Fixed"}},` +
		`{"_tag":"Err","cause":{"failures":[{"path":"$.refused","expected":"Refused","found":"other"}]}}]` + "\n"
	if string(out) != want {
		t.Errorf("decoded output:\n%s\nwant:\n%s", out, want)
	}
}

// An inline record refinement runs the same rule-after-fields path as a named one: a
// bad field skips the rule, and a broken rule reports at the record path with expected
// text `{ start: int, end: int } (r.start < r.end)`. Encode writes the base unchanged.
func TestDerivedDecodeChecksAnInlineRecordRefinementInNode(t *testing.T) {
	js := emitSource(t, `import "quill/prelude"
type Packet = { range: { start: int, end: int } where r -> r.start < r.end } derive (Decode, Encode)
pub readPacket : Unknown -> Result<DecodeError, Packet>
readPacket = u -> Decode.decode(u)
pub writePacket : Packet -> Unknown
writePacket = p -> Encode.encode(p)
`)
	runner := `import * as m from "./program.mjs";
const valid = { range: { start: 1, end: 4 } };
const decoded = m.readPacket(valid);
console.log(JSON.stringify([
  decoded,
  m.readPacket({ range: { start: 4, end: 1 } }),
  m.readPacket({ range: { start: "x", end: 1 } }),
  m.readPacket(m.writePacket(decoded.value)),
]));
`
	out, err := runNodeOn(t, js, runner)
	if err != nil {
		t.Fatalf("node: %v\n%s", err, out)
	}
	want := `[{"_tag":"Ok","value":{"range":{"start":1,"end":4}}},` +
		`{"_tag":"Err","cause":{"failures":[{"path":"$.range","expected":"{ start: int, end: int } (r.start < r.end)","found":"{\"start\":4,\"end\":1}"}]}},` +
		`{"_tag":"Err","cause":{"failures":[{"path":"$.range.start","expected":"int","found":"\"x\""}]}},` +
		`{"_tag":"Ok","value":{"range":{"start":1,"end":4}}}]` + "\n"
	if string(out) != want {
		t.Errorf("decoded output:\n%s\nwant:\n%s", out, want)
	}
}

// A named refinement over a record runs its rule after the fields decode: a bad field
// skips the rule, and a broken rule reports at the record path with expected text
// `Range (r.start < r.end)`. Encode writes the base record unchanged.
func TestDerivedDecodeChecksANamedRecordRefinementInNode(t *testing.T) {
	js := emitSource(t, `import "quill/prelude"
type Range = { start: int, end: int } where r -> r.start < r.end
type Packet = { range: Range } derive (Decode, Encode)
pub readPacket : Unknown -> Result<DecodeError, Packet>
readPacket = u -> Decode.decode(u)
pub writePacket : Packet -> Unknown
writePacket = p -> Encode.encode(p)
`)
	runner := `import * as m from "./program.mjs";
const valid = { range: { start: 1, end: 4 } };
const decoded = m.readPacket(valid);
console.log(JSON.stringify([
  decoded,
  m.readPacket({ range: { start: 4, end: 1 } }),
  m.readPacket({ range: { start: "x", end: 1 } }),
  m.readPacket(m.writePacket(decoded.value)),
]));
`
	out, err := runNodeOn(t, js, runner)
	if err != nil {
		t.Fatalf("node: %v\n%s", err, out)
	}
	want := `[{"_tag":"Ok","value":{"range":{"start":1,"end":4}}},` +
		`{"_tag":"Err","cause":{"failures":[{"path":"$.range","expected":"Range (r.start < r.end)","found":"{\"start\":4,\"end\":1}"}]}},` +
		`{"_tag":"Err","cause":{"failures":[{"path":"$.range.start","expected":"int","found":"\"x\""}]}},` +
		`{"_tag":"Ok","value":{"range":{"start":1,"end":4}}}]` + "\n"
	if string(out) != want {
		t.Errorf("decoded output:\n%s\nwant:\n%s", out, want)
	}
}

// A named refinement's predicate runs after its base check, so a value of the wrong base
// type reports the base, and a value of the right base that breaks the predicate reports the
// refined type with its predicate text. A refinement inside a recursive type reports at the
// path of its field.
func TestDerivedDecodeChecksANamedRefinementInNode(t *testing.T) {
	js := emitSource(t, `import "quill/prelude"
type Port = int where p -> p >= 0 and p < 65536
type Name = string where s -> s != ""
type Listener = { port: Port, name: Name } derive (Decode)
type Hop = End | Next { port: Port, rest: Hop } derive (Decode)
pub readListener : Unknown -> Result<DecodeError, Listener>
readListener = u -> Decode.decode(u)
pub readHop : Unknown -> Result<DecodeError, Hop>
readHop = u -> Decode.decode(u)
`)
	runner := `import * as m from "./program.mjs";
console.log(JSON.stringify([
  m.readListener({ port: 80, name: "a" }),
  m.readListener({ port: 70000, name: "" }),
  m.readListener({ port: -1, name: "a" }),
  m.readListener({ port: "x", name: "a" }),
  m.readHop({ _tag: "Next", port: 70000, rest: { _tag: "End" } }),
  m.readHop({ _tag: "Next", port: 1, rest: { _tag: "Next", port: 2, rest: { _tag: "End" } } }),
]));
`
	out, err := runNodeOn(t, js, runner)
	if err != nil {
		t.Fatalf("node: %v\n%s", err, out)
	}
	want := `[{"_tag":"Ok","value":{"port":80,"name":"a"}},` +
		`{"_tag":"Err","cause":{"failures":[{"path":"$.port","expected":"Port (p >= 0 and p < 65536)","found":"70000"},{"path":"$.name","expected":"Name (s != \"\")","found":"\"\""}]}},` +
		`{"_tag":"Err","cause":{"failures":[{"path":"$.port","expected":"Port (p >= 0 and p < 65536)","found":"-1"}]}},` +
		`{"_tag":"Err","cause":{"failures":[{"path":"$.port","expected":"int","found":"\"x\""}]}},` +
		`{"_tag":"Err","cause":{"failures":[{"path":"$.port","expected":"Port (p >= 0 and p < 65536)","found":"70000"}]}},` +
		`{"_tag":"Ok","value":{"_tag":"Next","port":1,"rest":{"_tag":"Next","port":2,"rest":{"_tag":"End"}}}}]` + "\n"
	if string(out) != want {
		t.Errorf("decoded output:\n%s\nwant:\n%s", out, want)
	}
}

// An inline refinement whose predicate is a disjunction sits on the right of the
// check's `&&` and in the condition of the collect's conditional. Without parentheses
// around it, JavaScript would group `check && p < 0 || p > 10` as `(check && p < 0) || p > 10`.
func TestDerivedDecodeDisjunctionRefinementRunsInNode(t *testing.T) {
	js := emitSource(t, `import "quill/prelude"
type Gauge = { level: int where p -> p < 0 or p > 10 } derive (Decode)
pub readGauge : Unknown -> Result<DecodeError, Gauge>
readGauge = u -> Decode.decode(u)
`)
	runner := `import * as m from "./program.mjs";
console.log(JSON.stringify([
  m.readGauge({ level: 5 }),
  m.readGauge({ level: 11 }),
  m.readGauge({ level: -1 }),
  m.readGauge({ level: "x" }),
  m.readGauge({ level: 11.5 }),
]));
`
	out, err := runNodeOn(t, js, runner)
	if err != nil {
		t.Fatalf("node: %v\n%s", err, out)
	}
	want := `[{"_tag":"Err","cause":{"failures":[{"path":"$.level","expected":"int (p < 0 or p > 10)","found":"5"}]}},` +
		`{"_tag":"Ok","value":{"level":11}},` +
		`{"_tag":"Ok","value":{"level":-1}},` +
		`{"_tag":"Err","cause":{"failures":[{"path":"$.level","expected":"int","found":"\"x\""}]}},` +
		`{"_tag":"Err","cause":{"failures":[{"path":"$.level","expected":"int","found":"11.5"}]}}]` + "\n"
	if string(out) != want {
		t.Errorf("decoded output:\n%s\nwant:\n%s", out, want)
	}
}

// A field named like a member of Object.prototype is read only as an own property of
// the input. An absent Option field decodes to None, not to the inherited function; an
// absent required field reports undefined as the value found; a present one decodes.
func TestDerivedDecodeReadsObjectMemberNamesAsOwnProperties(t *testing.T) {
	js := emitSource(t, `import "quill/prelude"
type Loose = { constructor: Option<int>, toString: Option<string> } derive (Decode)
type Strict = { constructor: int } derive (Decode)
type Tagged = Item { valueOf: Option<bool> } | Bare derive (Decode)
pub readLoose : Unknown -> Result<DecodeError, Loose>
readLoose = u -> Decode.decode(u)
pub readStrict : Unknown -> Result<DecodeError, Strict>
readStrict = u -> Decode.decode(u)
pub readTagged : Unknown -> Result<DecodeError, Tagged>
readTagged = u -> Decode.decode(u)
`)
	runner := `import * as m from "./program.mjs";
console.log(JSON.stringify([
  m.readLoose({}),
  m.readLoose({ constructor: 3, toString: "s" }),
  m.readStrict({}),
  m.readStrict({ constructor: 3 }),
  m.readTagged({ _tag: "Item" }),
  m.readTagged({ _tag: "Item", valueOf: true }),
]));
`
	out, err := runNodeOn(t, js, runner)
	if err != nil {
		t.Fatalf("node: %v\n%s", err, out)
	}
	want := `[{"_tag":"Ok","value":{"constructor":{"_tag":"None"},"toString":{"_tag":"None"}}},` +
		`{"_tag":"Ok","value":{"constructor":{"_tag":"Some","value":3},"toString":{"_tag":"Some","value":"s"}}},` +
		`{"_tag":"Err","cause":{"failures":[{"path":"$.constructor","expected":"int","found":"undefined"}]}},` +
		`{"_tag":"Ok","value":{"constructor":3}},` +
		`{"_tag":"Ok","value":{"_tag":"Item","valueOf":{"_tag":"None"}}},` +
		`{"_tag":"Ok","value":{"_tag":"Item","valueOf":{"_tag":"Some","value":true}}}]` + "\n"
	if string(out) != want {
		t.Errorf("decoded output:\n%s\nwant:\n%s", out, want)
	}
}

// Types that derive and refer to each other are not an initializer cycle: a derived
// function names its fields' dictionaries only inside its body. Module-level values that
// run the derived functions while the module loads still find every dictionary defined,
// whatever order the declarations are written in.
func TestDerivedMutuallyRecursiveTypesRunInNode(t *testing.T) {
	js := emitSource(t, `import "quill/prelude"
loaded : Unknown
loaded = Encode.encode(Node { kids: [Edge { label: "a", to: Leaf }] })
decodedAtLoad : Result<DecodeError, Tree>
decodedAtLoad = Decode.decode(loaded)
type Tree = Leaf | Node { kids: Array<Edge> } derive (Decode, Encode)
type Edge = { label: string, to: Tree } derive (Decode, Encode)
pub readTree : Unknown -> Result<DecodeError, Tree>
readTree = u -> Decode.decode(u)
pub writeTree : Tree -> Unknown
writeTree = t -> Encode.encode(t)
pub atLoad : unit -> Result<DecodeError, Tree>
atLoad = u -> decodedAtLoad
`)
	runner := `import * as m from "./program.mjs";
const json = { _tag: "Node", kids: [{ label: "a", to: { _tag: "Leaf" } }, { label: "b", to: { _tag: "Node", kids: [] } }] };
const read = m.readTree(json);
console.log(JSON.stringify([
  read._tag,
  JSON.stringify(m.writeTree(read.value)) === JSON.stringify(json),
  m.atLoad()._tag,
  m.readTree({ _tag: "Node", kids: [{ label: 1, to: { _tag: "Nope" } }] }),
]));
`
	out, err := runNodeOn(t, js, runner)
	if err != nil {
		t.Fatalf("node: %v\n%s", err, out)
	}
	want := `["Ok",true,"Ok",{"_tag":"Err","cause":{"failures":[{"path":"$.kids[0].label","expected":"string","found":"1"},` +
		`{"path":"$.kids[0].to","expected":"one of \"Leaf\", \"Node\"","found":"\"Nope\""}]}}]` + "\n"
	if string(out) != want {
		t.Errorf("output:\n%s\nwant:\n%s", out, want)
	}
}

// An int is never -0, and JSON reads "-0" as -0. A payload with no -0 decodes to the
// array it was given, so the common path copies nothing; a payload with a -0 anywhere
// decodes to +0 (design.md#equality-and-identity).
func TestDerivedDecodeReadsIntMinusZeroAsZeroInNode(t *testing.T) {
	js := emitSource(t, `import "quill/prelude"
type Cell = { n: int } derive (Decode)
type Bag = { xs: Array<int> } derive (Decode)
pub readInts : Unknown -> Result<DecodeError, Bag>
readInts = u -> Decode.decode(u)
pub readCell : Unknown -> Result<DecodeError, Cell>
readCell = u -> Decode.decode(u)
`)
	runner := `import * as m from "./program.mjs";
const clean = { xs: [1, 0, -2] };
const dirty = JSON.parse('{"xs": [1, -0, 3]}');
const cell = JSON.parse('{"n": -0}');
console.log(JSON.stringify([
  m.readInts(clean).value.xs === clean.xs,
  Object.is(dirty.xs[1], -0),
  m.readInts(dirty).value.xs.map((x) => Object.is(x, 0)),
  m.readInts(dirty).value.xs !== dirty.xs,
  Object.is(m.readCell(cell).value.n, 0),
]));
`
	out, err := runNodeOn(t, js, runner)
	if err != nil {
		t.Fatalf("node: %v\n%s", err, out)
	}
	if want := "[true,true,[false,true,false],true,true]\n"; string(out) != want {
		t.Errorf("decoded output:\n%s\nwant:\n%s", out, want)
	}
}
