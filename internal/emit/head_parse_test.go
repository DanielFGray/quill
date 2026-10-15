package emit

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"quill/internal/testutil"
)

// String.head and Int.parse are prelude members whose result is Option. Their
// emission is inline, through the same kernel path the other String and Int
// members use (design.md#core-kernels). This runs them under node and reads each
// answer as a JavaScript consumer would: Some for a non-empty string or a
// numeral, None otherwise, with the numeral grammar of optional minus, decimal
// digits and the safe-integer range (design.md#int-parse).
func TestHeadAndParseUnderNode(t *testing.T) {
	program := checkSource(t, "head-parse-run.quill", `
import "quill/prelude"
type Out = Report {
  head: Option<string>, empty: Option<string>,
  num: Option<int>, neg: Option<int>, zero: Option<int>, leading: Option<int>,
  frac: Option<int>, word: Option<int>, emptyNum: Option<int>, huge: Option<int>
}
main = ok(Report {
  head: String.head("abc"),
  empty: String.head(""),
  num: Int.parse("42"),
  neg: Int.parse("-7"),
  zero: Int.parse("0"),
  leading: Int.parse("007"),
  frac: Int.parse("4.5"),
  word: Int.parse("x"),
  emptyNum: Int.parse(""),
  huge: Int.parse("9007199254740992")
})
`)
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "program.mjs"), []byte(Emit(program, absRuntime(t))), 0o600); err != nil {
		t.Fatal(err)
	}
	runner := filepath.Join(dir, "run.mjs")
	if err := os.WriteFile(runner, []byte(`import { $run } from './program.mjs';
const [value, ok] = (await $run()).value();
if (!ok) throw new Error('head/parse program failed');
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
		"head":     map[string]any{"_tag": "Some", "value": "a"},
		"empty":    map[string]any{"_tag": "None"},
		"num":      map[string]any{"_tag": "Some", "value": float64(42)},
		"neg":      map[string]any{"_tag": "Some", "value": float64(-7)},
		"zero":     map[string]any{"_tag": "Some", "value": float64(0)},
		"leading":  map[string]any{"_tag": "Some", "value": float64(7)},
		"frac":     map[string]any{"_tag": "None"},
		"word":     map[string]any{"_tag": "None"},
		"emptyNum": map[string]any{"_tag": "None"},
		"huge":     map[string]any{"_tag": "None"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v\nwant %v", got, want)
	}
}
