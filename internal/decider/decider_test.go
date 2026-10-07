package decider

import (
	"testing"

	"quill/internal/syntax"
)

// pred parses a predicate body `p -> BODY` and returns the body expression.
func pred(t *testing.T, body string) syntax.Expr {
	t.Helper()
	file, diagnostics := syntax.Parse("test.quill", "type T = int where p -> "+body+"\n")
	if len(diagnostics) != 0 {
		t.Fatalf("parse: %v", diagnostics)
	}
	for _, decl := range file.Declarations {
		if r, ok := decl.(*syntax.RefinedDecl); ok {
			return r.Predicate
		}
	}
	t.Fatal("no refined declaration in the parse")
	return nil
}

// val parses a value expression `x = EXPR` and returns its expression.
func val(t *testing.T, expr string) syntax.Expr {
	t.Helper()
	file, diagnostics := syntax.Parse("test.quill", "x = "+expr+"\n")
	if len(diagnostics) != 0 {
		t.Fatalf("parse: %v", diagnostics)
	}
	for _, decl := range file.Declarations {
		if v, ok := decl.(*syntax.ValueDecl); ok {
			return v.Body
		}
	}
	t.Fatal("no value declaration in the parse")
	return nil
}

func TestDecide(t *testing.T) {
	port := pred(t, "p >= 0 and p < 65536")
	tests := []struct {
		what  string
		value string
		want  Decision
	}{
		{"in range low", "80", True},
		{"in range bottom", "0", True},
		{"in range top", "65535", True},
		{"out of range", "70000", False},
		{"negative", "-1", False},
		{"arithmetic in range", "40 + 40", True},
		{"arithmetic out of range", "70000 - 100000", False},
	}
	for _, test := range tests {
		if got := Decide("p", port, val(t, test.value)); got != test.want {
			t.Errorf("%s: Decide(%s) = %v, want %v", test.what, test.value, got, test.want)
		}
	}
}

func TestDecideUnknown(t *testing.T) {
	tests := []struct {
		what  string
		pred  string
		value string
	}{
		{"value is a variable", "p >= 0", "n"},
		{"predicate reads another name", "p > n", "80"},
		{"predicate calls a function", "p < length(xs)", "80"},
		{"predicate is an if", "if p == 0 then p < 1 else p > 0", "80"},
		{"or with an unknown side stays unknown", "p > n or p < 0", "80"},
	}
	for _, test := range tests {
		if got := Decide("p", pred(t, test.pred), val(t, test.value)); got != Unknown {
			t.Errorf("%s: got %v, want Unknown", test.what, got)
		}
	}
}

// A predicate of a single comparison against a literal folds both to true and
// to false, with the binder on either side.
func TestComparisonSides(t *testing.T) {
	if got := Decide("p", pred(t, "0 <= p"), val(t, "3")); got != True {
		t.Errorf("0 <= 3: got %v, want True", got)
	}
	if got := Decide("p", pred(t, "0 <= p"), val(t, "-3")); got != False {
		t.Errorf("0 <= -3: got %v, want False", got)
	}
	if got := Decide("p", pred(t, "p != 0"), val(t, "0")); got != False {
		t.Errorf("0 != 0: got %v, want False", got)
	}
	if got := Decide("p", pred(t, "not (p < 0)"), val(t, "5")); got != True {
		t.Errorf("not (5 < 0): got %v, want True", got)
	}
}
