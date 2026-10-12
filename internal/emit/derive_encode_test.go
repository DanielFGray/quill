package emit

import (
	"regexp"
	"strconv"
	"strings"
	"testing"
	"unicode"

	"quill/internal/checker"
	"quill/internal/syntax"
)

// emitSource checks and emits one program, and returns its JavaScript.
func emitSource(t *testing.T, source string) string {
	t.Helper()
	file, parseErrors := syntax.Parse("encode.quill", source)
	if len(parseErrors) != 0 {
		t.Fatalf("parse errors: %v", parseErrors)
	}
	program, diagnostics := checker.Check(file)
	if len(diagnostics) != 0 {
		t.Fatalf("diagnostics: %v", diagnostics)
	}
	return Emit(program, absRuntime(t))
}

var freshName = regexp.MustCompile(`\$[a-zA-Z]+\d+`)

// normalizeFresh renumbers the compiler's fresh names in order of first appearance, so
// a golden string does not change when the emitter draws a different counter value.
func normalizeFresh(js string) string {
	numbered := map[string]string{}
	return freshName.ReplaceAllStringFunc(js, func(name string) string {
		if short, ok := numbered[name]; ok {
			return short
		}
		short := strings.TrimRightFunc(name, unicode.IsDigit) + strconv.Itoa(len(numbered))
		numbered[name] = short
		return short
	})
}

// derivedLines keeps the lines of the emitted module that start with one of the prefixes,
// in emitted order, so a golden test compares only the derived bodies.
func derivedLines(js string, prefixes ...string) string {
	var kept []string
	for _, line := range strings.Split(normalizeFresh(js), "\n") {
		for _, prefix := range prefixes {
			if strings.HasPrefix(line, prefix) {
				kept = append(kept, line)
				break
			}
		}
	}
	return strings.Join(kept, "\n")
}

func assertEncoders(t *testing.T, source, want string) {
	t.Helper()
	if got := derivedLines(emitSource(t, source), "const $encode", "const $dict"); got != want {
		t.Errorf("derived encoders:\n%s\n\nwant:\n%s", got, want)
	}
}

func TestDerivedEncodeNestsRecordsAndArrays(t *testing.T) {
	assertEncoders(t, `import "quill/prelude"
type Inner = { n: int } derive (Encode)
type Outer = { inner: Inner, tags: Array<Inner> } derive (Encode)
pub writeOuter : Outer -> Unknown
writeOuter = o -> Encode.encode(o)
`, `const $encode1 = ($value2) => ({ n: $value2.n });
const $dict3 = { encode: $encode1 };
const $encode4 = ($value5) => ({ inner: $dict3.encode($value5.inner), tags: $value5.tags.map(($item6) => $dict3.encode($item6)) });
const $dict0 = { encode: $encode4 };`)
}

func TestDerivedEncodeOmitsAnAbsentOptionField(t *testing.T) {
	assertEncoders(t, `import "quill/prelude"
type Labelled = { n: int, label: Option<string> } derive (Encode)
pub writeLabelled : Labelled -> Unknown
writeLabelled = l -> Encode.encode(l)
`, `const $encode1 = ($value2) => ({ n: $value2.n, ...($value2.label._tag === "Some" ? { label: $value2.label.value } : {}) });
const $dict0 = { encode: $encode1 };`)
}

func TestDerivedEncodeWritesNoneAsNullInAnArray(t *testing.T) {
	assertEncoders(t, `import "quill/prelude"
type Scores = { values: Array<Option<int>> } derive (Encode)
pub writeScores : Scores -> Unknown
writeScores = s -> Encode.encode(s)
`, `const $encode1 = ($value2) => ({ values: $value2.values.map(($item3) => ($item3._tag === "Some" ? $item3.value : null)) });
const $dict0 = { encode: $encode1 };`)
}

func TestDerivedEncodeKeepsTheTagOfAUnion(t *testing.T) {
	assertEncoders(t, `import "quill/prelude"
type Shape = | Circle { radius: int } | Empty derive (Encode)
type Flag = | On | Off derive (Encode)
pub writeShape : Shape -> Unknown
writeShape = s -> Encode.encode(s)
pub writeFlag : Flag -> Unknown
writeFlag = f -> Encode.encode(f)
`, `const $encode2 = ($value3) => ($value3._tag === "Circle" ? { _tag: "Circle", radius: $value3.radius } : { _tag: "Empty" });
const $dict0 = { encode: $encode2 };
const $encode4 = ($value5) => ($value5);
const $dict1 = { encode: $encode4 };`)
}

func TestDerivedEncodeCallsItselfForARecursiveType(t *testing.T) {
	assertEncoders(t, `import "quill/prelude"
type List = | Nil | Cons { head: int, tail: List } derive (Encode)
pub writeList : List -> Unknown
writeList = l -> Encode.encode(l)
`, `const $encode1 = ($value2) => ($value2._tag === "Nil" ? { _tag: "Nil" } : { _tag: "Cons", head: $value2.head, tail: $dict0.encode($value2.tail) });
const $dict0 = { encode: $encode1 };`)
}

// A type parameter needs the dictionary of its argument, which the encoder does not
// pass yet, so the emitter refuses by name.
func TestDerivedEncodeRefusesAGenericType(t *testing.T) {
	defer func() {
		refusal, ok := recover().(Unlowerable)
		if !ok {
			t.Fatal("emit accepted a generic Encode derivation")
		}
		if !strings.Contains(refusal.Error(), "takes a type parameter") {
			t.Fatalf("the refusal does not name the type parameter: %s", refusal)
		}
	}()
	emitSource(t, `import "quill/prelude"
type Box<a> = { value: a } derive (Encode)
`)
}
