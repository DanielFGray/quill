package emit

import "testing"

// The derived encoders run in Node on one value of each shape: a nested record with
// an Option field present and absent, an array of records, a union with a payload,
// a recursive list and an enumeration. The output is compared to literal JSON.
func TestDerivedEncodeRunsInNode(t *testing.T) {
	js := emitSource(t, `import "quill/prelude"
type Inner = { n: int, label: Option<string> } derive (Encode)
type Shape = | Circle { radius: int } | Empty derive (Encode)
type Outer = { inner: Inner, tags: Array<Inner>, shape: Shape } derive (Encode)
type List = | Nil | Cons { head: int, tail: List } derive (Encode)
type Flag = | On | Off derive (Encode)
pub writeOuter : Outer -> Unknown
writeOuter = o -> Encode.encode(o)
pub writeList : List -> Unknown
writeList = l -> Encode.encode(l)
pub writeFlag : Flag -> Unknown
writeFlag = f -> Encode.encode(f)
`)
	runner := `import * as m from "./program.mjs";
console.log(JSON.stringify([
  m.writeOuter({ inner: { n: 1, label: { _tag: "Some", value: "a" } }, tags: [{ n: 2, label: { _tag: "None" } }], shape: { _tag: "Circle", radius: 3 } }),
  m.writeOuter({ inner: { n: 0, label: { _tag: "None" } }, tags: [], shape: { _tag: "Empty" } }),
  m.writeList({ _tag: "Cons", head: 1, tail: { _tag: "Cons", head: 2, tail: { _tag: "Nil" } } }),
  m.writeFlag("On"),
]));
`
	out, err := runNodeOn(t, js, runner)
	if err != nil {
		t.Fatalf("node: %v\n%s", err, out)
	}
	want := `[{"inner":{"n":1,"label":"a"},"tags":[{"n":2}],"shape":{"_tag":"Circle","radius":3}},` +
		`{"inner":{"n":0},"tags":[],"shape":{"_tag":"Empty"}},` +
		`{"_tag":"Cons","head":1,"tail":{"_tag":"Cons","head":2,"tail":{"_tag":"Nil"}}},` +
		`"On"]` + "\n"
	if string(out) != want {
		t.Errorf("encoded output:\n%s\nwant:\n%s", out, want)
	}
}
