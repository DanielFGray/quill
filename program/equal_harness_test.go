package program_test

import (
	"testing"

	"quill/internal/types"
)

// TestQuillEqualAgreesWithGoEqual runs the Equal corpus on both sides in one
// process: Go types.Equal directly, and the Quill port via run_cases.quill
// fields that assert the same oracle outcomes. Pairwise Go results are checked
// here; Quill agreement is the matching fields from TestCompilerTypesRunCases
// (equalPrim, equalRowOrder, sharedOk) plus the Go table below.
//
// This file exists because dual comparison needs a Go test; owned *.quill paths
// alone cannot import internal/types.
func TestQuillEqualAgreesWithGoEqual(t *testing.T) {
	named := func(name string) types.Type { return types.Apply{Con: types.NewCon(name)} }
	rowsA := types.Row(
		types.Entry{Label: "log", Type: named("Log")},
		types.Entry{Label: "io", Type: named("Io")},
	)
	rowsB := types.Row(
		types.Entry{Label: "io", Type: named("Io")},
		types.Entry{Label: "log", Type: named("Log")},
	)
	sharedArgs := []types.Type{types.RowEmpty{}, types.RowEmpty{}, types.Int}
	sharedFn := types.Function(
		[]types.Type{types.Apply{Con: types.Effect, Args: sharedArgs}},
		types.Apply{Con: types.Effect, Args: sharedArgs},
	)

	corpus := []struct {
		name string
		a, b types.Type
		want bool
		// quillField names the run_cases.quill MkOut field that asserts the
		// same pair through the Quill Equal port (empty = Go-only pin).
		quillField string
	}{
		{"same primitive int", types.Int, types.Int, true, "equalPrim"},
		{"different primitives", types.Int, types.String, false, ""},
		{"row ignores member order", rowsA, rowsB, true, "equalRowOrder"},
		{"shared apply args function equals itself", sharedFn, sharedFn, true, "sharedOk"},
		{"closed row not open", rowsA, types.Member("io", named("Io"), types.Member("log", named("Log"), types.RowVar{Name: "r"})), false, ""},
		{"same named type", named("Io"), named("Io"), true, ""},
		{"different named types", named("Io"), named("Log"), false, ""},
		{"same function", types.Function([]types.Type{types.Int}, types.String), types.Function([]types.Type{types.Int}, types.String), true, ""},
		{"function domain/codomain swapped", types.Function([]types.Type{types.Int}, types.String), types.Function([]types.Type{types.String}, types.Int), false, ""},
	}

	quill := runQuillMain(t, "compiler/types/run_cases.quill")

	for _, c := range corpus {
		t.Run(c.name, func(t *testing.T) {
			if got := types.Equal(c.a, c.b); got != c.want {
				t.Fatalf("Go Equal = %v, want %v", got, c.want)
			}
			if got := types.Equal(c.b, c.a); got != c.want {
				t.Fatalf("Go Equal swapped = %v, want %v", got, c.want)
			}
			if c.quillField == "" {
				return
			}
			if quill[c.quillField] != true {
				t.Fatalf("Quill field %s = %#v, want true (must agree with Go want=%v)", c.quillField, quill[c.quillField], c.want)
			}
			// Quill reported true for a pair Go says should be equal.
			if !c.want {
				t.Fatalf("corpus entry links quillField %q to want=false; fix the table", c.quillField)
			}
		})
	}
}
