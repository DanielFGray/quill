package emit

import (
	"encoding/json"
	"os"
	"path/filepath"
	"quill/internal/testutil"
	"reflect"
	"strings"
	"testing"

	"quill/internal/checker"
	"quill/internal/syntax"
)

// TestTailCallsOnly pins which positions a call to a group member may stand in.
// A call the driver turns into a jump must be the member's own result: any work
// after it (a negation, a field read, a binary operand) is still on the stack
// when the jump runs, so the frame was already pushed and the loop leaks.
//
// Calls resolve by scope, never by name: a call to a local that shadows a
// member is a different function, while the planner sees transparent aliases
// already resolved to the member they denote.
func TestTailCallsOnly(t *testing.T) {
	members := map[string]bool{"f": true}
	params := map[string][]string{"f": {"x"}}

	call := func(args ...string) checker.Expr {
		call := &checker.Call{Function: &checker.Name{Text: "f"}}
		for _, arg := range args {
			call.Arguments = append(call.Arguments, &checker.Name{Text: arg})
		}
		return call
	}
	localCall := func(args ...string) checker.Expr {
		call := &checker.Call{Function: &checker.Name{Text: "f"}}
		for _, arg := range args {
			call.Arguments = append(call.Arguments, &checker.Name{Text: arg})
		}
		return &checker.Let{
			Bindings: []checker.LetBinding{{Name: "f", Value: &checker.Lambda{Parameters: []string{"y"}, Body: &checker.Name{Text: "y"}}}},
			Body:     call,
		}
	}

	tests := []struct {
		name  string
		body  checker.Expr
		scope *checker.Scope
		want  bool
	}{
		{"the member's own result", call("x"), checker.NewScope(nil), true},
		{"the else's result", &checker.If{
			Condition: &checker.Name{Text: "c"},
			Then:      call("x"),
			Else:      call("x"),
		}, checker.NewScope(nil), true},
		{"a let body", &checker.Let{
			Bindings: []checker.LetBinding{{Name: "y", Value: &checker.Literal{Value: "1"}}},
			Body:     call("x"),
		}, checker.NewScope(nil), true},
		// Each of these leaves work after the call, so the call is not last.
		{"negated", &checker.Unary{Operator: syntax.Minus, Operand: call("x")}, checker.NewScope(nil), false},
		{"field read from", &checker.Select{Value: call("x"), Field: "field"}, checker.NewScope(nil), false},
		{"bound by a let", &checker.Let{
			Bindings: []checker.LetBinding{{Name: "y", Value: call("x")}},
			Body:     &checker.Name{Text: "y"},
		}, checker.NewScope(nil), false},
		{"a binary operand", &checker.Binary{
			Operator: syntax.Plus,
			Left:     call("x"),
			Right:    &checker.Literal{Value: "1"},
		}, checker.NewScope(nil), false},
		// A nested lambda is a value: the member returns the closure and the
		// call runs later, when the closure is invoked, in its own frame.
		{"a returned closure", &checker.Lambda{
			Parameters: []string{"y"},
			Body:       call("y"),
		}, checker.NewScope(nil), false},
		{"a callback argument", &checker.Call{
			Function:  &checker.Name{Text: "map"},
			Arguments: []checker.Expr{call("x"), &checker.Literal{Value: "1"}},
		}, checker.NewScope(nil), false},
		// A call to a local that shadows the member is a different function, so
		// the planner leaves it alone — even under work that would disqualify a
		// member call.
		{"a shadowing local in tail position", localCall("x"), checker.NewScope(nil), true},
		{"a shadowing local under work", &checker.Binary{
			Operator: syntax.Plus,
			Left:     localCall("x"),
			Right:    &checker.Literal{Value: "1"},
		}, checker.NewScope(nil), true},
		// A sequential let's later initializer sees the earlier bindings: the
		// call below is to the local f the first binding introduced, not to
		// the member, so a planner that matched names alone would refuse it.
		{"a later initializer calling an earlier sibling", &checker.Let{
			Bindings: []checker.LetBinding{
				{Name: "f", Value: &checker.Lambda{Parameters: []string{"y"}, Body: &checker.Name{Text: "y"}}},
				{Name: "z", Value: call("x")},
			},
			Body: &checker.Name{Text: "z"},
		}, checker.NewScope(nil), true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := tailCallsOnly(test.body, members, params, true, test.scope); got != test.want {
				t.Errorf("tailCallsOnly = %v, want %v", got, test.want)
			}
		})
	}
}

// TestMutualJumpSwapsEveryArgument covers the swap. A caller reads its own
// arguments through the slots the callee writes, so `other(b, a)` written in
// slot order gives both parameters b's value: the first write lands before the
// second argument reads a. Reading the generated statements' text cannot catch
// that, because the order that matters is the order the values are read at run
// time, so the jump is executed and its slots are read back.
func TestMutualJumpSwapsEveryArgument(t *testing.T) {
	e := &emitter{locals: map[string]bool{}, topLevel: map[string]bool{}, taken: map[string]bool{}, w: newWriter(nil)}
	// The caller is self(a, b) with a in $p0 and b in $p1; the callee is
	// other(x, y) with x in $p0 and y in $p1. So other(b, a) swaps them.
	plan := &mutualGroup{
		tags:        map[string]int{"other": 1},
		memberSlots: map[string][]string{"other": {"$p0", "$p1"}},
		tag:         "$tag",
	}
	for _, slot := range []string{"$p0", "$p1"} {
		e.locals[slot] = true
	}
	jump := strings.Join(e.mutualJump(plan, 1, "other", []checker.Expr{
		&checker.Name{Text: "$p1"},
		&checker.Name{Text: "$p0"},
	}, nil), "\n")

	// The driver loop stands in for the group's own loop: `go` makes it run the
	// jump once, and the jump's own `continue` is what ends the iteration. The
	// slots are read after the loop, which is what the callee would see.
	script := "let $tag = 0, $p0 = 1, $p1 = 2;\n" +
		"let go = true;\n" +
		"while (go) {\n  go = false;\n" + jump + "\n}\n" +
		"process.stdout.write(JSON.stringify([$p0, $p1, $tag]));\n"
	dir := t.TempDir()
	path := filepath.Join(dir, "swap.mjs")
	if err := os.WriteFile(path, []byte(script), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := testutil.NodeCommand(nil, "node", path).CombinedOutput()
	if err != nil {
		t.Fatalf("node: %v\n%s", err, out)
	}
	var got []int
	if err := json.Unmarshal(out, &got); err != nil {
		t.Fatalf("read slots: %v\n%s", err, out)
	}
	// $p0 is x, which took b (2); $p1 is y, which took a (1); the tag is the
	// callee's case.
	want := []int{2, 1, 1}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("after other(b, a) the slots are %v, want %v\njump:\n%s", got, want, jump)
	}
}
