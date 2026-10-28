package syntax

import (
	"testing"

	"quill/internal/types"
)

// A bare upper-case name in a predicate is a nullary constructor, one PredRecord. The
// base of a member read (a module) and the callee of a call keep the name.
func TestPredicateFromExprReadsNullaryConstructorAsRecord(t *testing.T) {
	constructor := &Name{Text: "None", Kind: UpperName}
	got, ok := PredicateFromExpr(constructor)
	if !ok {
		t.Fatal("a nullary constructor must be a predicate term")
	}
	if record, isRecord := got.(types.PredRecord); !isRecord || record.Constructor != "None" || len(record.Fields) != 0 {
		t.Fatalf("got %#v, want a PredRecord for None", got)
	}

	module := &Select{Value: &Name{Text: "Array", Kind: UpperName}, Field: "length"}
	got, ok = PredicateFromExpr(module)
	if !ok {
		t.Fatal("a member read of a module must be a predicate term")
	}
	if name, isName := got.(types.PredSelect).Value.(types.PredName); !isName || name.Name != "Array" {
		t.Fatalf("got %#v, want the module name kept", got)
	}

	callee := &Call{Function: &Name{Text: "Some", Kind: UpperName}, Arguments: []Expr{&Literal{Kind: IntLit, Value: "1"}}}
	got, ok = PredicateFromExpr(callee)
	if !ok {
		t.Fatal("a constructor call must be a predicate term")
	}
	if name, isName := got.(types.PredCall).Function.(types.PredName); !isName || name.Name != "Some" {
		t.Fatalf("got %#v, want the callee kept as a name", got)
	}
}
