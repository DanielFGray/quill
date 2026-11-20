package checker

import "testing"

// A signature variable that fills Effect's E slot is a row variable, and its
// occurrence in a value slot is the value union over that row, so the signed
// helper has the type the unsigned one infers (design.md#value-unions).
func TestSignedRowVariableIsTheInferredType(t *testing.T) {
	const source = `import "quill/prelude"
error Gone {}

signed : (Option<a>, e) -> Effect<never, e, a>
signed = (option, failure) -> match option {
  None -> err(failure),
  Some { value: v } -> ok(v)
}

inferred = (option, failure) -> match option {
  None -> err(failure),
  Some { value: v } -> ok(v)
}

-- An array holds one element type, so each of the two lists unifies the two types.
bothWays = [[signed, inferred], [inferred, signed]]

shown : int = signed
`
	_, diagnostics := checkSource(t, source)
	if len(diagnostics) != 1 {
		t.Fatalf("want only the one deliberate mismatch, got %v", diagnostics)
	}
	// The printer shows a union with only a tail as the bare variable.
	want := "signed has type (Option<?>, ?a) -> Effect<?b, ?a, ?>"
	if !checkDiagHas(diagnostics, want) {
		t.Fatalf("diagnostic %v does not print the signature as written: %s", diagnostics, want)
	}
}
