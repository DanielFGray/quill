package emit

import (
	"encoding/json"
	"os"
	"path/filepath"
	"quill/internal/testutil"
	"reflect"
	"regexp"
	"strings"
	"testing"
)

// A core kernel is the JavaScript its declaration names, written where the call
// is. Reading the emitted module is the claim: a method kernel is that method
// call on the receiver, Int names the global its target is, and no runtime helper
// stands between (design.md#core-kernels). The other half of the claim is that a
// kernel is a FUNCTION, so a kernel that is only referenced is the same call
// lifted to a function of its arity rather than a read of the namespace name.
func TestCoreKernelsEmitAsTheirJavaScript(t *testing.T) {
	program := checkSource(t, "kernels.quill", `
sizeOf = String.length
counted : (s: string) -> int
counted = s -> String.length(s)
padded : (s: string) -> string
padded = s -> String.padStart(s, 2, "0")
widest : (a: int, b: int) -> int
widest = (a, b) -> Int.max(a, b)
main = ok(counted(String.replace(String.toUpper("ab"), "A", "a")))
`)
	src := Emit(program, absRuntime(t))
	for _, want := range []string{
		`s.padStart(2, "0")`,
		`(Math.max(a, b) + 0)`,
		`"ab".toUpperCase().replaceAll("A", "a")`,
	} {
		if !strings.Contains(src, want) {
			t.Errorf("emitted module lacks %s:\n%s", want, src)
		}
	}
	// The namespace names are JavaScript globals of the same spelling, and a read
	// of one is a call that silently does something else.
	if strings.Contains(src, "String.") || strings.Contains(src, "Int.") {
		t.Errorf("a kernel reads the JavaScript global of its namespace name:\n%s", src)
	}
	reference := regexp.MustCompile(`\(\$k\d+\) => \$k\d+\.length`)
	if !reference.MatchString(src) {
		t.Errorf("a referenced kernel is not its call lifted to a function:\n%s", src)
	}
}

// Every core kernel is total on every string, and the edges are where one could
// be wrong: a count past the end of the string, a count of nothing, a final
// newline, a string of nothing but spaces, and a character above the basic
// plane, which the language counts as the two code units it is. This runs the
// emitted program under node and reads each answer as a JavaScript consumer
// would.
func TestCoreKernelsUnderNode(t *testing.T) {
	program := checkSource(t, "kernels-run.quill", `
type Out = | Report {
  length: int, emptyLength: int, astralLength: int,
  contains: bool, absent: bool, caseSensitive: bool,
  startsWith: bool, notStartsWith: bool, startsWithEmpty: bool,
  take: string, takeZero: string, takePast: string,
  drop: string, dropZero: string, dropPast: string,
  dropEnd: string, dropEndZero: string, dropEndPast: string,
  chars: int, charsEmpty: int,
  words: Array<string>, wordsOfSpaces: int,
  lines: int, linesOfNone: int, linesWithBlankLine: int,
  split: Array<string>, splitKeepsEmpty: int, joined: string, joinedEmpty: string,
  repeated: string, repeatZero: string,
  padStart: string, padEnd: string, padAtWidth: string, padWideFill: string, padZeroWidth: string,
  trimmed: string, trimmedInner: string, trimmedBlank: string,
  upper: string, upperDigits: string,
  replaced: string, replacedAbsent: string,
  max: int, min: int, minOfMax: int, widestOf: int
}
main = ok(Report {
  length: String.length("abc"),
  emptyLength: String.length(""),
  astralLength: String.length("😀"),
  contains: String.contains("abc", "b"),
  absent: String.contains("abc", "z"),
  caseSensitive: String.contains("abc", "B"),
  startsWith: String.startsWith("abc", "ab"),
  notStartsWith: String.startsWith("abc", "bc"),
  startsWithEmpty: String.startsWith("abc", ""),
  take: String.take("abcdef", 3),
  takeZero: String.take("abc", 0),
  takePast: String.take("ab", 5),
  drop: String.drop("abcdef", 3),
  dropZero: String.drop("abc", 0),
  dropPast: String.drop("ab", 5),
  dropEnd: String.dropEnd("abcdef", 3),
  dropEndZero: String.dropEnd("abc", 0),
  dropEndPast: String.dropEnd("abc", 5),
  chars: Array.length(String.chars("abc")),
  charsEmpty: Array.length(String.chars("")),
  words: String.words(" a  b "),
  wordsOfSpaces: Array.length(String.words("   ")),
  lines: Array.length(String.lines("a\nb\n")),
  linesOfNone: Array.length(String.lines("a\nb")),
  linesWithBlankLine: Array.length(String.lines("a\n\nb")),
  split: String.split("a,b,c", ","),
  splitKeepsEmpty: Array.length(String.split("a,,b", ",")),
  joined: String.join(["a", "b"], "-"),
  joinedEmpty: String.join([], "-"),
  repeated: String.repeat("ab", 3),
  repeatZero: String.repeat("ab", 0),
  padStart: String.padStart("7", 3, "0"),
  padEnd: String.padEnd("7", 3, "."),
  padAtWidth: String.padEnd("abc", 3, "."),
  padWideFill: String.padEnd("7", 5, "ab"),
  padZeroWidth: String.padStart("abc", 0, "0"),
  trimmed: String.trim("  a b  "),
  trimmedInner: String.trim(" a  b "),
  trimmedBlank: String.trim(" \t "),
  upper: String.toUpper("aBc"),
  upperDigits: String.toUpper("a1-b"),
  replaced: String.replace("a-b-a", "-", "+"),
  replacedAbsent: String.replace("abc", "-", "+"),
  max: Int.max(2, 7),
  min: Int.min(2, 7),
  minOfMax: Int.max(0, Int.min(4, 9)),
  widestOf: Int.min(-1, 0)
})
`)
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "program.mjs"), []byte(Emit(program, absRuntime(t))), 0o600); err != nil {
		t.Fatal(err)
	}
	runner := filepath.Join(dir, "run.mjs")
	if err := os.WriteFile(runner, []byte(`import { run } from './program.mjs';
const [value, ok] = (await run()).value();
if (!ok) throw new Error('the kernel program failed');
process.stdout.write(JSON.stringify(value));`), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := testutil.NodeCommand(nil, "node", runner).CombinedOutput()
	if err != nil {
		t.Fatalf("node: %v\n%s", err, out)
	}
	var got map[string]any
	if err := json.Unmarshal(out, &got); err != nil {
		t.Fatal(err)
	}
	delete(got, "_tag")
	want := map[string]any{
		"length": float64(3), "emptyLength": float64(0), "astralLength": float64(2),
		"contains": true, "absent": false, "caseSensitive": false,
		"startsWith": true, "notStartsWith": false, "startsWithEmpty": true,
		"take": "abc", "takeZero": "", "takePast": "ab",
		"drop": "def", "dropZero": "abc", "dropPast": "",
		"dropEnd": "abc", "dropEndZero": "abc", "dropEndPast": "",
		"chars": float64(3), "charsEmpty": float64(0),
		"words": []any{"a", "b"}, "wordsOfSpaces": float64(0),
		"lines": float64(2), "linesOfNone": float64(2), "linesWithBlankLine": float64(3),
		"split": []any{"a", "b", "c"}, "splitKeepsEmpty": float64(3),
		"joined": "a-b", "joinedEmpty": "",
		"repeated": "ababab", "repeatZero": "",
		"padStart": "007", "padEnd": "7..", "padAtWidth": "abc",
		"padWideFill": "7abab", "padZeroWidth": "abc",
		"trimmed": "a b", "trimmedInner": "a  b", "trimmedBlank": "",
		"upper": "ABC", "upperDigits": "A1-B",
		"replaced": "a+b+a", "replacedAbsent": "abc",
		"max": float64(7), "min": float64(2), "minOfMax": float64(4), "widestOf": float64(-1),
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v\nwant %v", got, want)
	}
}
