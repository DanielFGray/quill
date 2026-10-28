package main

import (
	"path/filepath"
	"testing"
)

// TestCheckedRunArrayLiteralJoin builds array literals whose elements are of
// different types and takes each element apart with a match under node: the
// joined element type dispatches on the run-time test of each case
// (design.md#union-joins).
func TestCheckedRunArrayLiteralJoin(t *testing.T) {
	src := t.TempDir()
	writeFixture(t, filepath.Join(src, "a.quill"), `error A { x: int }
error B { y: int }

label : (int | string) -> string
label = v -> match v { n : int -> "int", s : string -> s }

tag : (A | B) -> string
tag = v -> match v { a : A -> "A", b : B -> "B" }

pub mixed : (n: int) -> string
mixed = n -> match [n, "s"] { [a, b] -> label(a) ++ "," ++ label(b), _ -> "" }

pub objs : (n: int) -> string
objs = n -> match [A { x: n }, B { y: n }] { [a, b] -> tag(a) ++ tag(b), _ -> "" }
`)
	out := buildChecked(t, filepath.Join(src, "a.quill"))
	for fn, want := range map[string]string{"mixed": `"int,s"`, "objs": `"AB"`} {
		result, violation := callUnderNode(t, out, "./a.js", fn, "1")
		if violation != "" || result != want {
			t.Errorf("%s(1) = %s, violation %q; want %s", fn, result, violation, want)
		}
	}
}
