package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"quill/internal/testutil"
	"slices"
	"testing"
)

func TestBuildPreludeOperatorsRunWithSharedModule(t *testing.T) {
	src := t.TempDir()
	writeFixture(t, filepath.Join(src, "operations.quill"), `import "quill/prelude"
pub split = "str" / ""
f : int -> string = x -> if x == 6 then "six" else "other"
g : int -> int = x -> x * 2
pub composed = (f * g)(3)
`)
	writeFixture(t, filepath.Join(src, "main.quill"), `import "operations.quill" { split, composed }
import "quill/prelude"
type Vec2 = { x: float, y: float }
implement Mul<Vec2, float, Vec2> { mul = (v, s) -> Vec2 { x: v.x * s, y: v.y * s } }
implement Mul<float, Vec2, Vec2> { mul = (s, v) -> Vec2 { x: s * v.x, y: s * v.y } }
product = (a, b) -> a * b
main = ok({ split, composed, integer: product(2, 3), floating: product(1.5, 2.0), vector: product(Vec2 { x: 1.5, y: 2.0 }, 2.0), reversed: product(2.0, Vec2 { x: 1.5, y: 2.0 }) })`)
	out := buildChecked(t, filepath.Join(src, "main.quill"))
	writeDriveModule(t, out)
	writeFixture(t, filepath.Join(out, "drive.mjs"), `import { $run } from './main.js';
const [value, ok] = (await $run()).value();
if (!ok) throw new Error('program failed');
console.log(JSON.stringify(value));`)
	output, err := testutil.NodeCommand(nil, "node", filepath.Join(out, "drive.mjs")).CombinedOutput()
	if err != nil {
		t.Fatalf("node: %v, output %s", err, output)
	}
	var value struct {
		Composed string
		Integer  int
		Floating float64
		Split    []string
		Vector   struct{ X, Y float64 }
		Reversed struct{ X, Y float64 }
	}
	if err := json.Unmarshal(output, &value); err != nil {
		t.Fatal(err)
	}
	if value.Integer != 6 || value.Floating != 3 || value.Composed != "six" || !slices.Equal(value.Split, []string{"s", "t", "r"}) || value.Vector.X != 3 || value.Vector.Y != 4 || value.Reversed.X != 3 || value.Reversed.Y != 4 {
		t.Fatalf("wrong operator results: %+v", value)
	}
	entries, err := os.ReadDir(filepath.Join(out, "quill"))
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 2 {
		t.Fatalf("shared prelude has unexpected artifacts: %v", entries)
	}
}
