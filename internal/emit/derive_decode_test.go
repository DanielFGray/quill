package emit

import (
	"strings"
	"testing"
)

// assertDecoders compares the derived decoders of a program with the golden text. Each
// dictionary carries check, build, collect and decode, so the golden keeps all four.
func assertDecoders(t *testing.T, source, want string) {
	t.Helper()
	got := derivedLines(emitSource(t, source), "const $check", "const $build", "const $collect", "const $decode", "const $dict")
	if got != want {
		t.Errorf("derived decoders:\n%s\n\nwant:\n%s", got, want)
	}
}

func TestDerivedDecodeNestsRecordsAndArrays(t *testing.T) {
	assertDecoders(t, `import "quill/prelude"
type Inner = { n: int } derive (Decode)
type Outer = { inner: Inner, tags: Array<Inner> } derive (Decode)
pub readOuter : Unknown -> Result<DecodeError, Outer>
readOuter = u -> Decode.decode(u)
`, `const $check1 = ($value2) => ((typeof $value2 === "object" && $value2 !== null && !Array.isArray($value2) && Number.isSafeInteger($value2.n)));
const $build3 = ($value2) => ({ n: $value2.n });
const $collect4 = ($value2, $path5) => ((typeof $value2 === "object" && $value2 !== null && !Array.isArray($value2) ? [...(Number.isSafeInteger($value2.n) ? [] : [{ path: $path5 + ".n", expected: "int", found: (JSON.stringify($value2.n) ?? String($value2.n)) }])] : [{ path: $path5, expected: "object", found: (JSON.stringify($value2) ?? String($value2)) }]));
const $decode6 = ($value7) => ($check1($value7) ? { _tag: "Ok", value: $build3($value7) } : { _tag: "Err", cause: { failures: $collect4($value7, "$") } });
const $dict8 = { decode: $decode6, check: $check1, build: $build3, collect: $collect4 };
const $check9 = ($value10) => ((typeof $value10 === "object" && $value10 !== null && !Array.isArray($value10) && $dict8.check($value10.inner) && (Array.isArray($value10.tags) && $value10.tags.every(($item11) => ($dict8.check($item11))))));
const $build12 = ($value10) => ({ inner: $dict8.build($value10.inner), tags: $value10.tags.map(($item13) => ($dict8.build($item13))) });
const $collect14 = ($value10, $path15) => ((typeof $value10 === "object" && $value10 !== null && !Array.isArray($value10) ? [...$dict8.collect($value10.inner, $path15 + ".inner"), ...(!Array.isArray($value10.tags) ? [{ path: $path15 + ".tags", expected: "array", found: (JSON.stringify($value10.tags) ?? String($value10.tags)) }] : $value10.tags.flatMap(($item16, $index17) => ($dict8.collect($item16, $path15 + ".tags" + "[" + $index17 + "]"))))] : [{ path: $path15, expected: "object", found: (JSON.stringify($value10) ?? String($value10)) }]));
const $decode18 = ($value19) => ($check9($value19) ? { _tag: "Ok", value: $build12($value19) } : { _tag: "Err", cause: { failures: $collect14($value19, "$") } });
const $dict0 = { decode: $decode18, check: $check9, build: $build12, collect: $collect14 };`)
}

func TestDerivedDecodeDefaultsAnAbsentOptionToNone(t *testing.T) {
	assertDecoders(t, `import "quill/prelude"
type Labelled = { n: int, label: Option<string> } derive (Decode)
pub readLabelled : Unknown -> Result<DecodeError, Labelled>
readLabelled = u -> Decode.decode(u)
`, `const $check1 = ($value2) => ((typeof $value2 === "object" && $value2 !== null && !Array.isArray($value2) && Number.isSafeInteger($value2.n) && ($value2.label == null || (typeof $value2.label === "string"))));
const $build3 = ($value2) => ({ n: $value2.n, label: ($value2.label == null ? { _tag: "None" } : { _tag: "Some", value: $value2.label }) });
const $collect4 = ($value2, $path5) => ((typeof $value2 === "object" && $value2 !== null && !Array.isArray($value2) ? [...(Number.isSafeInteger($value2.n) ? [] : [{ path: $path5 + ".n", expected: "int", found: (JSON.stringify($value2.n) ?? String($value2.n)) }]), ...($value2.label == null ? [] : (typeof $value2.label === "string" ? [] : [{ path: $path5 + ".label", expected: "string", found: (JSON.stringify($value2.label) ?? String($value2.label)) }]))] : [{ path: $path5, expected: "object", found: (JSON.stringify($value2) ?? String($value2)) }]));
const $decode6 = ($value7) => ($check1($value7) ? { _tag: "Ok", value: $build3($value7) } : { _tag: "Err", cause: { failures: $collect4($value7, "$") } });
const $dict0 = { decode: $decode6, check: $check1, build: $build3, collect: $collect4 };`)
}

func TestDerivedDecodeReadsNullAsNoneInAnArray(t *testing.T) {
	assertDecoders(t, `import "quill/prelude"
type Scores = { values: Array<Option<int>> } derive (Decode)
pub readScores : Unknown -> Result<DecodeError, Scores>
readScores = u -> Decode.decode(u)
`, `const $check1 = ($value2) => ((typeof $value2 === "object" && $value2 !== null && !Array.isArray($value2) && (Array.isArray($value2.values) && $value2.values.every(($item3) => (($item3 == null || (Number.isSafeInteger($item3))))))));
const $build4 = ($value2) => ({ values: $value2.values.map(($item5) => (($item5 == null ? { _tag: "None" } : { _tag: "Some", value: $item5 }))) });
const $collect6 = ($value2, $path7) => ((typeof $value2 === "object" && $value2 !== null && !Array.isArray($value2) ? [...(!Array.isArray($value2.values) ? [{ path: $path7 + ".values", expected: "array", found: (JSON.stringify($value2.values) ?? String($value2.values)) }] : $value2.values.flatMap(($item8, $index9) => (($item8 == null ? [] : (Number.isSafeInteger($item8) ? [] : [{ path: $path7 + ".values" + "[" + $index9 + "]", expected: "int", found: (JSON.stringify($item8) ?? String($item8)) }])))))] : [{ path: $path7, expected: "object", found: (JSON.stringify($value2) ?? String($value2)) }]));
const $decode10 = ($value11) => ($check1($value11) ? { _tag: "Ok", value: $build4($value11) } : { _tag: "Err", cause: { failures: $collect6($value11, "$") } });
const $dict0 = { decode: $decode10, check: $check1, build: $build4, collect: $collect6 };`)
}

func TestDerivedDecodeChecksTheTagOfAUnion(t *testing.T) {
	assertDecoders(t, `import "quill/prelude"
type Shape = Circle { radius: int } | Empty derive (Decode)
type Flag = On | Off derive (Decode)
pub readShape : Unknown -> Result<DecodeError, Shape>
readShape = u -> Decode.decode(u)
pub readFlag : Unknown -> Result<DecodeError, Flag>
readFlag = u -> Decode.decode(u)
`, `const $check2 = ($value3) => ((typeof $value3 === "object" && $value3 !== null && ($value3._tag === "Circle" ? (Number.isSafeInteger($value3.radius)) : $value3._tag === "Empty" ? true : false)));
const $build4 = ($value3) => (($value3._tag === "Circle" ? { _tag: "Circle", radius: $value3.radius } : { _tag: "Empty" }));
const $collect5 = ($value3, $path6) => ((!(typeof $value3 === "object" && $value3 !== null) ? [{ path: $path6, expected: "object", found: (JSON.stringify($value3) ?? String($value3)) }] : $value3._tag === "Circle" ? [...(Number.isSafeInteger($value3.radius) ? [] : [{ path: $path6 + ".radius", expected: "int", found: (JSON.stringify($value3.radius) ?? String($value3.radius)) }])] : $value3._tag === "Empty" ? [] : [{ path: $path6, expected: "one of \"Circle\", \"Empty\"", found: (JSON.stringify($value3._tag) ?? String($value3._tag)) }]));
const $decode7 = ($value8) => ($check2($value8) ? { _tag: "Ok", value: $build4($value8) } : { _tag: "Err", cause: { failures: $collect5($value8, "$") } });
const $dict0 = { decode: $decode7, check: $check2, build: $build4, collect: $collect5 };
const $check9 = ($value10) => (($value10 === "On" || $value10 === "Off"));
const $build11 = ($value10) => ($value10);
const $collect12 = ($value10, $path13) => ((($value10 === "On" || $value10 === "Off") ? [] : [{ path: $path13, expected: "one of \"On\", \"Off\"", found: (JSON.stringify($value10) ?? String($value10)) }]));
const $decode14 = ($value15) => ($check9($value15) ? { _tag: "Ok", value: $build11($value15) } : { _tag: "Err", cause: { failures: $collect12($value15, "$") } });
const $dict1 = { decode: $decode14, check: $check9, build: $build11, collect: $collect12 };`)
}

func TestDerivedDecodeCallsItselfForARecursiveType(t *testing.T) {
	assertDecoders(t, `import "quill/prelude"
type List = Nil | Cons { head: int, tail: List } derive (Decode)
pub readList : Unknown -> Result<DecodeError, List>
readList = u -> Decode.decode(u)
`, `const $check1 = ($value2) => ((typeof $value2 === "object" && $value2 !== null && ($value2._tag === "Nil" ? true : $value2._tag === "Cons" ? (Number.isSafeInteger($value2.head) && $dict0.check($value2.tail)) : false)));
const $build3 = ($value2) => (($value2._tag === "Nil" ? { _tag: "Nil" } : { _tag: "Cons", head: $value2.head, tail: $dict0.build($value2.tail) }));
const $collect4 = ($value2, $path5) => ((!(typeof $value2 === "object" && $value2 !== null) ? [{ path: $path5, expected: "object", found: (JSON.stringify($value2) ?? String($value2)) }] : $value2._tag === "Nil" ? [] : $value2._tag === "Cons" ? [...(Number.isSafeInteger($value2.head) ? [] : [{ path: $path5 + ".head", expected: "int", found: (JSON.stringify($value2.head) ?? String($value2.head)) }]), ...$dict0.collect($value2.tail, $path5 + ".tail")] : [{ path: $path5, expected: "one of \"Nil\", \"Cons\"", found: (JSON.stringify($value2._tag) ?? String($value2._tag)) }]));
const $decode6 = ($value7) => ($check1($value7) ? { _tag: "Ok", value: $build3($value7) } : { _tag: "Err", cause: { failures: $collect4($value7, "$") } });
const $dict0 = { decode: $decode6, check: $check1, build: $build3, collect: $collect4 };`)
}

// A type parameter needs the dictionary of its argument, which a derived body does not
// receive yet, so the emitter refuses by name, as it does for Encode.
func TestDerivedDecodeRefusesAGenericType(t *testing.T) {
	defer func() {
		refusal, ok := recover().(Unlowerable)
		if !ok {
			t.Fatal("emit accepted a generic Decode derivation")
		}
		if !strings.Contains(refusal.Error(), "takes a type parameter") {
			t.Fatalf("the refusal does not name the type parameter: %s", refusal)
		}
	}()
	emitSource(t, `import "quill/prelude"
type Box<a> = { value: a } derive (Decode)
`)
}

// A named refinement is decoded by its own holds, after its base check. The expected text
// names the type and its predicate, so a failure reads as the rule that broke.
func TestDerivedDecodeChecksANamedRefinement(t *testing.T) {
	assertDecoders(t, `import "quill/prelude"
type Port = int where p -> p >= 0 and p < 65536
type Listener = { port: Port } derive (Decode)
pub readListener : Unknown -> Result<DecodeError, Listener>
readListener = u -> Decode.decode(u)
`, `const $check1 = ($value2) => ((typeof $value2 === "object" && $value2 !== null && !Array.isArray($value2) && (Number.isSafeInteger($value2.port) && Port.holds($value2.port))));
const $build3 = ($value2) => ({ port: $value2.port });
const $collect4 = ($value2, $path5) => ((typeof $value2 === "object" && $value2 !== null && !Array.isArray($value2) ? [...(Number.isSafeInteger($value2.port) ? (Port.holds($value2.port) ? [] : [{ path: $path5 + ".port", expected: "Port (p >= 0 and p < 65536)", found: (JSON.stringify($value2.port) ?? String($value2.port)) }]) : (Number.isSafeInteger($value2.port) ? [] : [{ path: $path5 + ".port", expected: "int", found: (JSON.stringify($value2.port) ?? String($value2.port)) }]))] : [{ path: $path5, expected: "object", found: (JSON.stringify($value2) ?? String($value2)) }]));
const $decode6 = ($value7) => ($check1($value7) ? { _tag: "Ok", value: $build3($value7) } : { _tag: "Err", cause: { failures: $collect4($value7, "$") } });
const $dict0 = { decode: $decode6, check: $check1, build: $build3, collect: $collect4 };`)
}

// Two written implementations whose eager methods read each other's dictionary are a
// real initializer cycle. The refusal names the members and points at a method of the
// cycle, not at :0:0.
func TestImplementationCycleIsRefusedAtASourcePosition(t *testing.T) {
	defer func() {
		refusal, ok := recover().(Unlowerable)
		if !ok {
			t.Fatal("emit accepted two implementations that read each other while initializing")
		}
		if !strings.Contains(refusal.Error(), "initializer dependency cycle: P<A> -> P<B> -> P<A>") {
			t.Fatalf("the refusal does not name the cycle: %s", refusal)
		}
		if refusal.Span.Start.Line == 0 {
			t.Fatalf("the refusal has no source position: %+v", refusal.Span)
		}
	}()
	emitSource(t, `type A = MkA { n: int }
type B = MkB { n: int }
protocol P<a> { get: a -> int }
viaB : (B -> int) -> A -> int
viaB = f -> a -> f(MkB { n: a.n })
viaA : (A -> int) -> B -> int
viaA = f -> b -> f(MkA { n: b.n })
implement P<A> { get = viaB(P.get) }
implement P<B> { get = viaA(P.get) }
`)
}
