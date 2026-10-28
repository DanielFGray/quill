package types

import (
	"errors"
	"testing"
)

// A union registered inside a transaction that aborts leaves no constraint: its
// variables are free to take any type afterwards.
func TestAbortedUnionLeavesNoConstraint(t *testing.T) {
	u := New()
	v := Var{Name: "v"}
	err := u.Transact(func() error {
		if _, err := u.Union(Case("int", Int, Case("v", v, RowEmpty{}))); err != nil {
			return err
		}
		return errors.New("abort")
	})
	if err == nil {
		t.Fatal("the transaction did not abort")
	}
	if err := u.Unify(v, Float); err != nil {
		t.Fatalf("the aborted union still constrains v: %v", err)
	}
}
