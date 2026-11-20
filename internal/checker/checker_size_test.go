package checker

import (
	"bytes"
	"os"
	"reflect"
	"testing"
)

// The checker grew to one 7,214-line file and a Checker of 77 fields because each
// new kind of name added a table (design.md#checker-scope). These ceilings hold
// the split: a new fact about a declaration goes on its object, the progress of a
// check goes in checkState, and new code goes in the file of its concern. Lower a
// ceiling when a change shrinks below it; never raise one.
const (
	checkerFileLineCeiling   = 294
	checkerFieldCountCeiling = 43
)

func TestCheckerFileDoesNotGrow(t *testing.T) {
	source, err := os.ReadFile("checker.go")
	if err != nil {
		t.Fatal(err)
	}
	if lines := bytes.Count(source, []byte("\n")); lines > checkerFileLineCeiling {
		t.Errorf("checker.go has %d lines, above its ceiling of %d: put the new code in the file of its concern", lines, checkerFileLineCeiling)
	}
}

func TestCheckerFieldsDoNotGrow(t *testing.T) {
	if fields := reflect.TypeFor[Checker]().NumField(); fields > checkerFieldCountCeiling {
		t.Errorf("Checker has %d fields, above its ceiling of %d: a fact about a declaration goes on its object, and the progress of a check in checkState", fields, checkerFieldCountCeiling)
	}
}
