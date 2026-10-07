package checker

import "testing"

// TestRecursiveGroups separates the two questions the recursion measurement
// asks. Whether a group calls itself is a fact about the source; whether those
// calls became loops is a fact about the emitted text. Scoring every top-level
// group as recursive would report a program's constants and plain functions as
// groups saved from the stack.
func TestRecursiveGroups(t *testing.T) {
	program, diagnostics := checkSource(t, `
width = 41
double : int -> int = n -> n * 2
plain = n -> n + 1
let rec isEven = n -> if n == 0 then 1 else isOdd(n - 1)
let rec isOdd = n -> if n == 0 then 0 else isEven(n - 1)
`)
	if len(diagnostics) != 0 {
		t.Fatalf("unexpected diagnostics: %v", diagnostics)
	}

	groups := program.RecursiveGroups()
	want := map[string]bool{
		// None of these calls anything, so none is recursive.
		"width":  false,
		"double": false,
		"plain":  false,
		// Each calls the other, so the group is recursive and both members say so.
		"isEven": true,
		"isOdd":  true,
	}
	for name, recursive := range want {
		if got := groups[name]; got != recursive {
			t.Errorf("RecursiveGroups[%s] = %v, want %v", name, got, recursive)
		}
	}
	if len(groups) != len(want) {
		t.Errorf("RecursiveGroups covers %d names, want %d: %v", len(groups), len(want), groups)
	}
}

// TestRecursiveGroupsNeedsACycle covers the case that looks recursive and is
// not: f calls g, but nothing calls f, so f never re-enters itself and the two
// are separate groups of one member each.
func TestRecursiveGroupsNeedsACycle(t *testing.T) {
	program, diagnostics := checkSource(t, `
let rec f = n -> g(n)
let rec g = n -> 0
`)
	if len(diagnostics) != 0 {
		t.Fatalf("unexpected diagnostics: %v", diagnostics)
	}
	groups := program.RecursiveGroups()
	if groups["f"] || groups["g"] {
		t.Errorf("a one-way call is not recursion, got f=%v g=%v", groups["f"], groups["g"])
	}
}

// TestWalkExprReachesEveryChild guards the walker. A recursive group whose only
// self call sits under a node the walk skips reads as non-recursive, and a
// measurement built on it calls a still-recursive group saved.
//
// Each child is a distinct node, and each must be visited exactly once: one
// shared child only proves one visit, so omitting any other child still passes.
//
// Extend the table when an Expr kind is added: a kind with children and no case
// in walkExpr is silent, because the type switch has no exhaustiveness check.
func TestWalkExprReachesEveryChild(t *testing.T) {
	child := func(text string) *Name { return &Name{Text: text} }
	tests := []struct {
		kind string
		node Expr
		want []string
	}{
		{"Range", &Range{Lo: child("lo"), Hi: child("hi")}, []string{"lo", "hi"}},
		{"Lambda", &Lambda{Parameters: []string{"m"}, Body: child("body")}, []string{"body"}},
		{"Call", &Call{Function: child("callee"), Arguments: []Expr{child("first"), child("second")}}, []string{"callee", "first", "second"}},
		{"Construct", &Construct{Fields: []RecordField{{Label: "a", Value: child("field")}}}, []string{"field"}},
		{"Record", &Record{Fields: []RecordField{{Label: "a", Value: child("field")}}}, []string{"field"}},
		{"Update", &Update{Base: child("base"), Fields: []RecordField{{Label: "a", Value: child("field")}}}, []string{"base", "field"}},
		{"Select", &Select{Value: child("receiver"), Field: "field"}, []string{"receiver"}},
		{"Unary", &Unary{Operand: child("operand")}, []string{"operand"}},
		{"Binary", &Binary{Left: child("left"), Right: child("right")}, []string{"left", "right"}},
		{"If", &If{Condition: child("condition"), Then: child("then"), Else: child("otherwise")}, []string{"condition", "then", "otherwise"}},
		{"Match", &Match{Value: child("scrutinee"), Arms: []Arm{{Body: child("arm")}}}, []string{"scrutinee", "arm"}},
		{"Do", &Do{Steps: []Step{{Value: child("first")}, {Value: child("second")}}}, []string{"first", "second"}},
		{"Let", &Let{Bindings: []LetBinding{{Name: "y", Value: child("value")}}, Body: child("body")}, []string{"value", "body"}},
		{"Provide", &Provide{LayersExpr: child("layers"), Body: child("body")}, []string{"layers", "body"}},
		{"Array", &Array{Elements: []ArrayElement{{Value: child("first")}, {Value: child("second")}}}, []string{"first", "second"}},
	}
	for _, test := range tests {
		t.Run(test.kind, func(t *testing.T) {
			visits := map[string]int{}
			walkExpr(test.node, nil, func(node, _ Expr) {
				if name, ok := node.(*Name); ok {
					visits[name.Text]++
				}
			})
			for _, want := range test.want {
				if visits[want] != 1 {
					t.Errorf("walkExpr visited %q %d times, want 1 (all visits: %v)", want, visits[want], visits)
				}
			}
		})
	}
}

// TestRecursiveGroupsIgnoresShadowedCalls covers the scope half of recursion
// detection. A call to a local that shadows a member is a different function,
// so a group whose only same-named call is shadowed is not recursive.
func TestRecursiveGroupsIgnoresShadowedCalls(t *testing.T) {
	program, diagnostics := checkSource(t, `
let rec f = n -> let f = x -> x in f(n)
let rec g = n -> 0
`)
	if len(diagnostics) != 0 {
		t.Fatalf("unexpected diagnostics: %v", diagnostics)
	}
	groups := program.RecursiveGroups()
	if groups["f"] || groups["g"] {
		t.Errorf("a shadowed same-named call is not recursion, got f=%v g=%v", groups["f"], groups["g"])
	}
}

// TestRecursiveGroupsCountsCallsThroughAliases covers the other half: a call
// through a transparent local alias is the same call, so the group is
// recursive.
func TestRecursiveGroupsCountsCallsThroughAliases(t *testing.T) {
	program, diagnostics := checkSource(t, `
let rec f = n -> if n == 0 then 0 else let next = f in next(n - 1)
`)
	if len(diagnostics) != 0 {
		t.Fatalf("unexpected diagnostics: %v", diagnostics)
	}
	groups := program.RecursiveGroups()
	if !groups["f"] {
		t.Errorf("a call through a transparent alias is still recursion, got f=%v", groups["f"])
	}
}
