package emit

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"quill/internal/testutil"
)

// The conversions between int and float (design.md#float-int-conversion) run under
// node and each answer is read as a JavaScript consumer would. The runner prints a
// negative zero as the string "-0", because JSON writes it as 0: no int may be
// -0, so every int field below must read as a plain number.
func TestFloatIntConversionsUnderNode(t *testing.T) {
	program := checkSource(t, "float-int-run.quill", `
import "quill/prelude"

truncated : (x: float) -> int
truncated = x -> if x >= -100.0 and x <= 100.0 then Float.trunc(x) else 0

type Out = Report {
  half: float,
  truncPositive: int, truncNegative: int, truncSmallNegative: int,
  roundHalfUp: int, roundHalfDown: int, roundNegativeHalf: int, roundSmallNegativeHalf: int,
  roundBelowHalf: int, roundOneAndHalf: int, roundJustBelowHalf: int,
  floorNegativeHalf: int, floorSmallNegative: int,
  ceilNegativeHalf: int, ceilSmallNegative: int,
  narrowed: int, narrowedOutside: int,
  fromFloat: Option<int>, fromNegative: Option<int>, fromSmallNegative: Option<int>,
  fromNaN: Option<int>, fromInfinity: Option<int>, fromNegativeInfinity: Option<int>,
  fromLargest: Option<int>, fromBeyond: Option<int>, fromBeyondNegative: Option<int>,
  parsed: Option<float>, parsedNegative: Option<float>, parsedExponent: Option<float>,
  parsedWhole: Option<float>, parsedNegativeZero: Option<float>,
  parsedBare: Option<float>, parsedWord: Option<float>, parsedOverflow: Option<float>,
  parsedEmpty: Option<float>, parsedSign: Option<float>
}
main = ok(Report {
  half: Int.toFloat(7) / Int.toFloat(2),
  truncPositive: Float.trunc(2.7),
  truncNegative: Float.trunc(-2.7),
  truncSmallNegative: Float.trunc(-0.5),
  roundHalfUp: Float.round(2.5),
  roundHalfDown: Float.round(-2.5),
  roundNegativeHalf: Float.round(-1.5),
  roundSmallNegativeHalf: Float.round(-0.5),
  roundBelowHalf: Float.round(-0.4),
  roundOneAndHalf: Float.round(0.5),
  roundJustBelowHalf: Float.round(0.49999999999999994),
  floorNegativeHalf: Float.floor(-2.5),
  floorSmallNegative: Float.floor(0.5),
  ceilNegativeHalf: Float.ceil(-2.5),
  ceilSmallNegative: Float.ceil(-0.5),
  narrowed: truncated(-7.9),
  narrowedOutside: truncated(1000.5),
  fromFloat: Int.fromFloat(2.9),
  fromNegative: Int.fromFloat(-2.9),
  fromSmallNegative: Int.fromFloat(-0.5),
  fromNaN: Int.fromFloat(0.0 / 0.0),
  fromInfinity: Int.fromFloat(1.0 / 0.0),
  fromNegativeInfinity: Int.fromFloat(-1.0 / 0.0),
  fromLargest: Int.fromFloat(9007199254740991.0),
  fromBeyond: Int.fromFloat(9007199254740992.0),
  fromBeyondNegative: Int.fromFloat(-9007199254740992.0),
  parsed: Float.parse("3.5"),
  parsedNegative: Float.parse("-0.25"),
  parsedExponent: Float.parse("1.5e3"),
  parsedWhole: Float.parse("42"),
  parsedNegativeZero: Float.parse("-0"),
  parsedBare: Float.parse(".5"),
  parsedWord: Float.parse("NaN"),
  parsedOverflow: Float.parse("1e999"),
  parsedEmpty: Float.parse(""),
  parsedSign: Float.parse("+1.5")
})
`)
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "program.mjs"), []byte(Emit(program, absRuntime(t))), 0o600); err != nil {
		t.Fatal(err)
	}
	runner := filepath.Join(dir, "run.mjs")
	if err := os.WriteFile(runner, []byte(`import { $run } from './program.mjs';
const [value, ok] = (await $run()).value();
if (!ok) throw new Error('conversion program failed');
process.stdout.write(JSON.stringify(value, (_, v) => Object.is(v, -0) ? '-0' : v));`), 0o600); err != nil {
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
	some := func(v any) map[string]any { return map[string]any{"_tag": "Some", "value": v} }
	none := map[string]any{"_tag": "None"}
	want := map[string]any{
		"half":                   3.5,
		"truncPositive":          2.0,
		"truncNegative":          -2.0,
		"truncSmallNegative":     0.0,
		"roundHalfUp":            3.0,
		"roundHalfDown":          -3.0,
		"roundNegativeHalf":      -2.0,
		"roundSmallNegativeHalf": -1.0,
		"roundBelowHalf":         0.0,
		"roundOneAndHalf":        1.0,
		"roundJustBelowHalf":     0.0,
		"floorNegativeHalf":      -3.0,
		"floorSmallNegative":     0.0,
		"ceilNegativeHalf":       -2.0,
		"ceilSmallNegative":      0.0,
		"narrowed":               -7.0,
		"narrowedOutside":        0.0,
		"fromFloat":              some(2.0),
		"fromNegative":           some(-2.0),
		"fromSmallNegative":      some(0.0),
		"fromNaN":                none,
		"fromInfinity":           none,
		"fromNegativeInfinity":   none,
		"fromLargest":            some(9007199254740991.0),
		"fromBeyond":             none,
		"fromBeyondNegative":     none,
		"parsed":                 some(3.5),
		"parsedNegative":         some(-0.25),
		"parsedExponent":         some(1500.0),
		"parsedWhole":            some(42.0),
		"parsedNegativeZero":     some("-0"),
		"parsedBare":             none,
		"parsedWord":             none,
		"parsedOverflow":         none,
		"parsedEmpty":            none,
		"parsedSign":             none,
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v\nwant %v", got, want)
	}
}
