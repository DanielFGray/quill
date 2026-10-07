package emit

import (
	"testing"

	"quill/internal/checker"
	"quill/internal/syntax"
)

// rewriteAt must copy every list it walks. A rewrite that writes a child into a
// slice it shares with its input mutates the caller's checked tree, and the
// emitter may run over one program more than once: hoistLet rewrites a binding's
// value, the body, and each argument, and a shared slice would let an earlier
// rewrite be seen as the original by a later one.
//
// The corpus cannot see this. No two bindings in any module of the emit corpus
// share an Expr, so a second Emit over a program reads a tree the first already
// rewrote, and the rewrite is idempotent. These tests are at the helper instead,
// where the defect is.
func TestRewriteAtDoesNotMutateItsInput(t *testing.T) {
	name := func(text string) checker.Expr {
		return &checker.Name{Text: text}
	}
	tests := []struct {
		what string
		// read returns the child list straight out of the input node, with no
		// copy, so a rewrite that writes through the input's own backing array
		// is visible here.
		read func(checker.Expr) checker.Expr
		hold func(checker.Expr) checker.Expr
	}{
		{
			what: "a call's arguments",
			hold: func(x checker.Expr) checker.Expr { return x.(*checker.Call).Arguments[0] },
			read: func(x checker.Expr) checker.Expr { return x.(*checker.Call).Arguments[0] },
		},
		{
			what: "a constructor's fields",
			hold: func(x checker.Expr) checker.Expr { return x.(*checker.Construct).Fields[0].Value },
			read: func(x checker.Expr) checker.Expr { return x.(*checker.Construct).Fields[0].Value },
		},
		{
			what: "a record's fields",
			hold: func(x checker.Expr) checker.Expr { return x.(*checker.Record).Fields[0].Value },
			read: func(x checker.Expr) checker.Expr { return x.(*checker.Record).Fields[0].Value },
		},
		{
			what: "an update's fields",
			hold: func(x checker.Expr) checker.Expr { return x.(*checker.Update).Fields[0].Value },
			read: func(x checker.Expr) checker.Expr { return x.(*checker.Update).Fields[0].Value },
		},
		{
			what: "a let's bindings",
			hold: func(x checker.Expr) checker.Expr { return x.(*checker.Let).Bindings[0].Value },
			read: func(x checker.Expr) checker.Expr { return x.(*checker.Let).Bindings[0].Value },
		},
	}
	_ = name
	for _, test := range tests {
		t.Run(test.what, func(t *testing.T) {
			before := buildFor(test.what)
			first := test.hold(before)

			rewriteNames(before, map[string]string{"a": "obj.a"})

			if got := test.read(before); got != first {
				t.Errorf("%s: rewriteAt wrote through the input's own slice: the tree the caller handed it now holds the rewritten child", test.what)
			}
		})
	}
}

// buildFor builds the node a subtest above reads, one child deep, with a name
// the substitution claims.
func buildFor(what string) checker.Expr {
	a := &checker.Name{Text: "a"}
	keep := &checker.Name{Text: "keep"}
	field := []checker.RecordField{{Label: "x", Value: a}, {Label: "y", Value: keep}}
	switch what {
	case "a call's arguments":
		return &checker.Call{Arguments: []checker.Expr{a, keep}}
	case "a constructor's fields":
		return &checker.Construct{Constructor: "Some", Fields: field}
	case "a record's fields":
		return &checker.Record{Fields: field}
	case "an update's fields":
		return &checker.Update{Base: keep, Fields: field}
	case "a let's bindings":
		return &checker.Let{Bindings: []checker.LetBinding{{Name: "v", Value: a}}, Body: keep}
	}
	panic("unknown case " + what)
}

// TestRewriteAtRespectsLexicalScope pins the shadowing the copy must honor. A
// substitution is for free references: a name a nested binder rebinds is a
// different binding, wherever the binder stands.
func TestRewriteAtRespectsLexicalScope(t *testing.T) {
	name := func(text string) checker.Expr {
		return &checker.Name{Text: text}
	}
	add := func(left, right checker.Expr) checker.Expr {
		return &checker.Binary{Operator: syntax.Plus, Left: left, Right: right}
	}
	subst := map[string]string{"a": "obj.a", "b": "obj.b"}
	count := func(x checker.Expr) int {
		rewritten := 0
		walk(rewriteNames(x, subst), func(node checker.Expr) bool {
			if renamed, ok := node.(*rewrittenName); ok && (renamed.text == "obj.a" || renamed.text == "obj.b") {
				rewritten++
			}
			return true
		})
		return rewritten
	}
	tests := []struct {
		name string
		node checker.Expr
		want int
	}{
		// The parameter shadows, so its body keeps nothing.
		{"a lambda parameter shadows",
			&checker.Lambda{Parameters: []string{"a"}, Body: name("a")}, 0},
		// The shadowed parameter must not hide the free name beside it: b is
		// still the outside b.
		{"a lambda keeps the free names beside a shadowed parameter",
			&checker.Lambda{Parameters: []string{"a"}, Body: add(name("a"), name("b"))}, 1},
		// Every name the pattern binds participates, not just the first.
		{"a match arm binds every name it names",
			&checker.Match{Value: name("v"), Arms: []checker.Arm{{Pattern: patternWith("a", "b"), Body: add(name("a"), name("b"))}}}, 0},
		// The first step's value reads the outside a; the second reads the
		// step above it.
		{"a do step sees the steps before it",
			&checker.Do{Steps: []checker.Step{{Name: "a", Value: name("a")}, {Name: "b", Value: name("a")}}}, 1},
		// The first initializer reads the outside a; the second reads the
		// binding above it, never its own.
		{"a let initializer sees the bindings before it",
			&checker.Let{Bindings: []checker.LetBinding{{Name: "a", Value: name("a")}, {Name: "b", Value: name("a")}}, Body: name("b")}, 1},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := count(test.node); got != test.want {
				t.Errorf("rewriteNames claimed %d references, want %d", got, test.want)
			}
		})
	}
}

// patternWith builds a constructor pattern binding the given field names.
func patternWith(names ...string) syntax.Pattern {
	pattern := syntax.Pattern{Kind: syntax.ConstructorPattern, Name: "Make"}
	for _, name := range names {
		pattern.Fields = append(pattern.Fields, syntax.PatternField{Name: name, Binding: syntax.Binding{Name: name}})
	}
	return pattern
}

// TestRewriteAtReachesEveryChild is the other half: the copy must still rewrite
// everything. A fix that copied the list but forgot a child would pass the
// mutation test and emit the wrong code.
func TestRewriteAtReachesEveryChild(t *testing.T) {
	name := func(text string) checker.Expr {
		return &checker.Name{Text: text}
	}
	original := &checker.Construct{
		Constructor: "Some",
		Fields: []checker.RecordField{
			{Label: "kept", Value: name("keep")},
			{Label: "moved", Value: name("a")},
		},
	}
	rewritten, ok := rewriteNames(original, map[string]string{"a": "obj.a"}).(*checker.Construct)
	if !ok {
		t.Fatalf("a rewritten constructor is a constructor, got %T", rewritten)
	}
	if got := rewritten.Fields[1].Value; !isRewritten(got, "obj.a") {
		t.Errorf("the rewritten field is %v, want the substitution obj.a", got)
	}
	if got := rewritten.Fields[0].Value; !isName(got, "keep") {
		t.Errorf("a name outside the substitution changed: %v", got)
	}
}

// isRewritten reports whether x is a Name whose emission text was replaced.
func isRewritten(x checker.Expr, text string) bool {
	name, ok := x.(*rewrittenName)
	return ok && name.text == text
}

// isName reports whether x is a Name with the given text.
func isName(x checker.Expr, text string) bool {
	name, ok := x.(*checker.Name)
	return ok && name.Text == text
}

func values(fields []checker.RecordField) []checker.Expr {
	out := make([]checker.Expr, 0, len(fields))
	for _, field := range fields {
		out = append(out, field.Value)
	}
	return out
}
