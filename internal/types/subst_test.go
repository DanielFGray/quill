package types

import (
	"errors"
	"testing"
)

// levelsOf collects the level of every variable in a type. A variable prints under
// its name and not under its level, so this is how a test sees what level a
// variable was made at.
func levelsOf(t Type) []int {
	switch t := t.(type) {
	case Var:
		return []int{t.Level}
	case RowVar:
		return []int{t.Level}
	case RowExtend:
		return append(levelsOf(t.Value()), levelsOf(t.Tail())...)
	case RowCase:
		return append(levelsOf(t.Value()), levelsOf(t.Tail())...)
	case Apply:
		var levels []int
		for _, arg := range t.Args {
			levels = append(levels, levelsOf(arg)...)
		}
		return levels
	case Func:
		var levels []int
		for _, parameter := range t.Parameters() {
			levels = append(levels, levelsOf(parameter)...)
		}
		return append(levels, levelsOf(t.Result())...)
	}
	return nil
}

// TestResolveReplacesBoundVariables is the whole job of a substitution.
func TestResolveReplacesBoundVariables(t *testing.T) {
	u := New()
	if err := u.Unify(Var{Name: "a"}, Function([]Type{Int}, String)); err != nil {
		t.Fatalf("Unify = %v", err)
	}
	want := Function([]Type{Int}, String)
	if got := u.Resolve(Var{Name: "a"}); !Equal(got, want) {
		t.Errorf("Resolve(?a) = %s, want %s", Print(got), Print(want))
	}
}

// TestResolveLeavesAnUnboundVariable tests that a variable nobody has answered for
// is still a variable afterwards, carrying the level it stands at.
func TestResolveLeavesAnUnboundVariable(t *testing.T) {
	u := New()
	a := Var{Name: "a"}
	if got := u.Resolve(a); !Equal(got, a) {
		t.Errorf("Resolve(?a) = %s, want the variable itself", Print(got))
	}
}

// TestResolveFoldsAMemberBoundTailIntoItsRow checks that a row whose tail was
// bound to members comes back as the longer row it is, not as a row with a tail.
func TestResolveFoldsAMemberBoundTailIntoItsRow(t *testing.T) {
	u := New()
	tail := RowVar{Name: "t"}
	row := Member("io", named("Io"), tail)

	if err := u.Unify(tail, rec(member("log", named("Log")))); err != nil {
		t.Fatalf("Unify(t, { log: Log }) = %v", err)
	}
	want := rec(member("io", named("Io")), member("log", named("Log")))
	if got := u.Resolve(row); !Equal(got, want) {
		t.Errorf("Resolve(%s) = %s, want %s", Print(row), Print(got), Print(want))
	}
}

// TestResolveFollowsAChainOfVariables checks that a variable bound to a variable
// bound to a variable resolves all the way to the end in one call.
func TestResolveFollowsAChainOfVariables(t *testing.T) {
	u := New()
	if err := u.Unify(Var{Name: "a"}, Var{Name: "b"}); err != nil {
		t.Fatalf("Unify(?a, ?b) = %v", err)
	}
	if err := u.Unify(Var{Name: "b"}, Int); err != nil {
		t.Fatalf("Unify(?b, int) = %v", err)
	}
	if got := u.Resolve(Var{Name: "a"}); !Equal(got, Int) {
		t.Errorf("Resolve(?a) = %s, want int", Print(got))
	}
}

// TestHeadFollowsOnlyTheTop checks that Head follows a chain to its end and
// leaves the children of that end as they were bound, and that an ApplyVar whose
// head is bound reads as the Apply that Resolve gives.
func TestHeadFollowsOnlyTheTop(t *testing.T) {
	u := New()
	a, b := Var{Name: "a"}, Var{Name: "b"}
	if err := u.Unify(a, Function([]Type{b}, Int)); err != nil {
		t.Fatalf("Unify = %v", err)
	}
	if err := u.Unify(b, String); err != nil {
		t.Fatalf("Unify = %v", err)
	}
	head, ok := u.Head(a).(Func)
	if !ok || !Equal(head.Parameters()[0], b) {
		t.Errorf("Head(?a) = %s, want a function whose parameter is still ?b", Print(u.Head(a)))
	}

	f := Var{Name: "f"}
	pair := NewCon("Pair", Param{}, Param{})
	if err := u.Unify(f, Apply{Con: pair, Args: []Type{a}}); err != nil {
		t.Fatalf("Unify = %v", err)
	}
	got, ok := u.Head(ApplyVar{Head: f, Args: []Type{Int}}).(Apply)
	if !ok || got.Con.Name != pair.Name || len(got.Args) != 2 || !Equal(got.Args[0], a) {
		t.Errorf("Head(?f int) = %s, want Pair ?a int", Print(got))
	}
}

// TestResolveKeepsUnchangedNodes checks that Resolve hands back the nodes it was
// given where no variable below them is bound, and rebuilds only the path to a
// bound one: a resolved type shares every subtree that did not change.
func TestResolveKeepsUnchangedNodes(t *testing.T) {
	u := New()
	a := Var{Name: "a"}
	ground := Function([]Type{Apply{Con: Array, Args: []Type{String}}}, Int)
	whole := Function([]Type{ground, a}, String)
	if got := u.Resolve(whole); !same(got, whole) {
		t.Fatalf("Resolve of a type with nothing bound made a copy: %s", Print(got))
	}
	if err := u.Unify(a, Bool); err != nil {
		t.Fatalf("Unify(?a, bool) = %v", err)
	}
	got, ok := u.Resolve(whole).(Func)
	if !ok || same(got, whole) || !Equal(got, Function([]Type{ground, Bool}, String)) {
		t.Fatalf("Resolve after binding ?a = %s, want a new (%s, bool) -> string", Print(got), Print(ground))
	}
	if !same(got.Parameters()[0], ground) {
		t.Errorf("Resolve copied the parameter %s, which holds no bound variable", Print(ground))
	}
}

// TestResolveIsStable checks that resolving gives the same answer twice. A
// resolver that rewrites the substitution as it reads could give a second
// different answer, and a caller cannot tell that from a type that changed.
func TestResolveIsStable(t *testing.T) {
	u := New()
	typ := effect(Var{Name: "a"}, RowVar{Name: "e"}, rec(member("io", named("Io"))))
	if err := u.Unify(Var{Name: "a"}, Int); err != nil {
		t.Fatalf("Unify(?a, int) = %v", err)
	}
	if err := u.Unify(RowVar{Name: "e"}, CaseRow("ParseError")); err != nil {
		t.Fatalf("Unify(e, (ParseError)) = %v", err)
	}

	first := u.Resolve(typ)
	want := effect(Int, CaseRow("ParseError"), rec(member("io", named("Io"))))
	if !Equal(first, want) {
		t.Fatalf("Resolve = %s, want %s", Print(first), Print(want))
	}

	second := u.Resolve(typ)
	if !Equal(first, second) {
		t.Fatalf("resolving twice gave %s and then %s", Print(first), Print(second))
	}
	if again := u.Resolve(first); !Equal(again, first) {
		t.Errorf("resolving an already resolved type changed it, from %s to %s", Print(first), Print(again))
	}
}

// TestInstantiateMakesFreshVariables is what let-polymorphism needs: two uses of
// one binding must not share their variables.
func TestInstantiateMakesFreshVariables(t *testing.T) {
	u := New()
	scheme := Function([]Type{Var{Name: "a"}}, Var{Name: "a"})

	first := u.Instantiate(scheme)
	second := u.Instantiate(scheme)

	if Equal(first, second) {
		t.Fatalf("two instantiations of %s came back the same, so the uses would share their variables", Print(scheme))
	}
	// The shape is unchanged: the type had one variable and the instantiation has
	// one too, because the type named it twice and a variable named twice is one.
	if got, want := countVars(first), countVars(scheme); got != want {
		t.Errorf("the instantiation has %d variables, want %d: %s", got, want, Print(first))
	}
}

// TestInstantiateKeepsOneVariableShared checks that a variable the type names
// twice is one variable afterwards. Two fresh variables would say the domain and
// the codomain are unrelated, which is a different type.
func TestInstantiateKeepsOneVariableShared(t *testing.T) {
	u := New()
	got := u.Instantiate(Function([]Type{Var{Name: "a"}}, Var{Name: "a"}))

	fn, ok := got.(Func)
	if !ok {
		t.Fatalf("Instantiate = %s, want a function type", Print(got))
	}
	if !Equal(fn.Parameters()[0], fn.Result()) {
		t.Errorf("the two uses of ?a came back as %s and %s, which are two variables",
			Print(fn.Parameters()[0]), Print(fn.Result()))
	}
}

// TestInstantiateResolvesFirst checks that a variable already answered for is
// resolved rather than renamed. Renaming it would forget an answer the checker has
// already worked out.
func TestInstantiateResolvesFirst(t *testing.T) {
	u := New()
	if err := u.Unify(Var{Name: "a"}, Int); err != nil {
		t.Fatalf("Unify(?a, int) = %v", err)
	}
	got := u.Instantiate(Function([]Type{Var{Name: "a"}}, Var{Name: "b"}))

	fn, ok := got.(Func)
	if !ok {
		t.Fatalf("Instantiate = %s, want a function type", Print(got))
	}
	if !Equal(fn.Parameters()[0], Int) {
		t.Errorf("the domain came back as %s, want int", Print(fn.Parameters()[0]))
	}
	if _, isVar := fn.Result().(Var); !isVar {
		t.Errorf("the free variable came back as %s, want a fresh variable", Print(fn.Result()))
	}
}

// TestInstantiateRespectsLevels checks that the fresh variables are made at the
// level the caller is standing in. A variable born outside a use must not be
// general enough to satisfy a use it was never written for.
func TestInstantiateRespectsLevels(t *testing.T) {
	u := New()
	scheme := Function([]Type{Var{Name: "a"}}, RowVar{Name: "r"})

	outer := u.Instantiate(scheme)
	for _, level := range levelsOf(outer) {
		if level != 0 {
			t.Errorf("a variable made at the outer level came back at level %d, want 0", level)
		}
	}

	var inner Type
	if err := u.AtLevel(func() error {
		inner = u.Instantiate(scheme)
		return nil
	}); err != nil {
		t.Fatalf("AtLevel = %v", err)
	}
	for _, level := range levelsOf(inner) {
		if level != 1 {
			t.Errorf("a variable made inside one level came back at level %d, want 1", level)
		}
	}

	// After the level closes, the outer instantiation is unchanged.
	for _, level := range levelsOf(u.Instantiate(scheme)) {
		if level != 0 {
			t.Errorf("a variable made after the level closed came back at level %d, want 0", level)
		}
	}
}

// TestInstantiateCarriesLacks checks that a fresh row variable keeps the labels it
// must not hold. A constraint that did not travel would let a use put a label the
// binding had already accounted for.
func TestInstantiateCarriesLacks(t *testing.T) {
	u := New()
	scheme := Function([]Type{
		effect(Int, CaseRow("ParseError"), RowVar{Name: "r"}),
	}, RowVar{Name: "s", Lacks: []string{"log", "io"}})
	got := u.Instantiate(scheme)

	domain := got.(Func).Result()
	if err := u.Unify(domain, Row(Entry{Label: "io", Type: Int})); err == nil {
		t.Fatal("instantiation lost the io lacks constraint")
	}
	if err := u.Unify(domain, Row(Entry{Label: "other", Type: Int})); err != nil {
		t.Fatal(err)
	}

}

// countVars is the number of variables in a type, so a test can check the shape of
// an instantiation rather than only its printed form.
func TestInstantiatePreservesSharedSubterms(t *testing.T) {
	u := New()
	var scheme Type = Var{Name: "original"}
	for range 500 {
		scheme = Function([]Type{scheme}, scheme)
	}
	instance := u.Instantiate(scheme)
	whole := instance
	other := u.Instantiate(scheme)
	for range 500 {
		f, ok := instance.(Func)
		if !ok {
			t.Fatal("instantiation changed the function structure")
		}
		instance = f.Parameters()[0]
		other = other.(Func).Parameters()[0]
	}
	if Equal(instance, Var{Name: "original"}) || Equal(instance, other) {
		t.Fatal("instantiation did not make an independent fresh variable for each use")
	}
	if err := u.Unify(whole, sharedChain(500, true)); err != nil {
		t.Fatal("the shared instance did not unify with the matching concrete type")
	}
	if !Equal(u.Resolve(instance), Int) {
		t.Fatal("the instance did not accept a concrete type")
	}
}

func TestResolveKeepsConstructorModules(t *testing.T) {
	args := []Type{Var{Name: "a"}}
	left := Apply{Con: Con{Module: "a.quill", Name: "Pair", Params: []Param{{Name: "a"}}}, Args: args}
	right := left
	right.Con.Module = "b.quill"
	u := New()
	if err := u.Unify(args[0], Int); err != nil {
		t.Fatal(err)
	}
	resolved := u.Resolve(Function([]Type{left, right}, right)).(Func)
	parameters := resolved.Parameters()
	for i, module := range []string{"a.quill", "b.quill"} {
		application := parameters[i].(Apply)
		if application.Con.Module != module || !Equal(application.Args[0], Int) {
			t.Fatalf("parameter %d lost its declaration or substitution: %#v", i, application)
		}
	}
	if resolved.Result().(Apply).Con.Module != "b.quill" {
		t.Fatal("the result lost its declaring module")
	}
}

// A function type is more than the shape of its parameters and result: the
// `requires` demand it makes of its caller (design.md#preconditions) and the
// names it gives its parameters belong to it. A walk that rebuilds a type
// remembers every node it has been inside, so it must tell these functions
// apart, or it hands the first back for the second and the rebuilt type has
// lost a demand.
//
// The clones share their parts slice with the function they came from, which
// is the state a clone brings with it, so the parts alone cannot tell one from
// another.
func TestResolveKeepsFuncsApartByPreconditionAndNames(t *testing.T) {
	u := New()
	plain := NamedFunction([]Type{Int}, []string{"n"}, String)
	demanding := plain.WithPrecondition([]string{"n"}, PredBinary{Op: "<=", Left: PredInt{Text: "0"}, Right: PredName{Name: "n"}})
	renamed := plain
	renamed.names = []string{"x"} // the same parameter, named otherwise

	walked := Function([]Type{plain, demanding, renamed}, plain)
	rebuilt, ok := u.Resolve(walked).(Func)
	if !ok {
		t.Fatalf("Resolve(%s) is not a function type", Print(walked))
	}
	parameters := rebuilt.Parameters()
	if len(parameters) != 3 {
		t.Fatalf("Resolve(%s) has %d parameters, want 3", Print(walked), len(parameters))
	}
	if demand := parameters[1].(Func).Precondition(); demand == nil {
		t.Errorf("Resolve returned %s for the function that requires 0 <= n: the walk gave back the one without the demand",
			Print(parameters[1]))
	} else if got := PredicateString(demand.Predicate, nil); got != "0 <= n" {
		t.Errorf("the rebuilt demand is %q, want %q", got, "0 <= n")
	}
	if names := parameters[2].(Func).ParameterNames(); len(names) != 1 || names[0] != "x" {
		t.Errorf("Resolve returned the parameter names %v, want [x]", names)
	}
}

func TestResolveRowMemberVariables(t *testing.T) {
	u := New()
	a := Var{Name: "a"}
	if err := u.Unify(a, Int); err != nil {
		t.Fatal(err)
	}
	if got := u.Resolve(Row(Entry{Label: "value", Type: a})); !Equal(got, Row(Entry{Label: "value", Type: Int})) {
		t.Fatalf("Resolve left a bound member variable: %s", Print(got))
	}
}

func TestRowMemberVarianceSurvivesSubstitution(t *testing.T) {
	u := New()
	row := Row(Entry{Label: "consume", Type: Var{Name: "a"}, Variance: Contravariant})
	instance := u.Instantiate(row)
	if err := u.Unify(instance, Row(Entry{Label: "consume", Type: Int, Variance: Contravariant})); err != nil {
		t.Fatal(err)
	}
	want := Row(Entry{Label: "consume", Type: Int, Variance: Contravariant})
	if !Equal(u.Resolve(instance), want) {
		t.Fatal("instantiation or resolution lost a row member's variance")
	}
	if err := u.Unify(instance, Row(Entry{Label: "consume", Type: Int, Variance: Covariant})); err == nil {
		t.Fatal("different row variance declarations unified")
	}
}

// SimplifyEffectRows closes unconstrained tails at generalisation but keeps rows
// reachable from a function's parameters open. A row variable in a later
// parameter is such a row: closing it would narrow a parameter the caller is
// still free to instantiate.
func TestSimplifyEffectRowsKeepsALaterParameterRowOpen(t *testing.T) {
	u := New()
	parameter := effect(Int, RowEmpty{}, Member("io", named("Io"), RowVar{Name: "r"}))
	fn := Function([]Type{Int, parameter}, Bool)
	before := Print(u.Resolve(parameter))
	if err := u.SimplifyEffectRows(fn, nil); err != nil {
		t.Fatalf("SimplifyEffectRows = %v", err)
	}
	if after := Print(u.Resolve(parameter)); after != before {
		t.Fatalf("the second parameter's open row was closed: %s became %s", before, after)
	}
}

// A row that aliases two Effect positions must stay open: closing is only sound
// for a tail that occurs nowhere else in the generalised type.
func TestSimplifyEffectRowsKeepsASharedEffectRequirementTailOpen(t *testing.T) {
	u := New()
	tail := RowVar{Name: "r"}
	surface := Record(Member("open", Function([]Type{String}, effect(Int, RowEmpty{}, tail)), RowEmpty{}))
	fn := Function([]Type{String}, effect(Int, RowEmpty{}, Member("file", surface, tail)))
	before := Print(u.Resolve(fn))
	if err := u.SimplifyEffectRows(fn, nil); err != nil {
		t.Fatalf("SimplifyEffectRows = %v", err)
	}
	if after := Print(u.Resolve(fn)); after != before {
		t.Fatalf("shared effect requirement tail was closed: %s became %s", before, after)
	}
}

// Sharing with a non-Effect position also constrains the variable: the witness
// record holds the same row the Effect extends, so generalisation must not
// replace it with an unrelated closed row.
func TestSimplifyEffectRowsKeepsARowSharedWithANonEffectPositionOpen(t *testing.T) {
	for _, tc := range []struct {
		name         string
		sharedParent bool
	}{
		{"separate record parents", false},
		{"shared record parent", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			u := New()
			tail := RowVar{Name: "r"}
			requirements := Record(Member("io", named("Io"), tail))
			witness := Record(tail)
			if tc.sharedParent {
				witness = requirements
			}
			result := Record(Member(
				"eff", EffectOf(requirements, RowEmpty{}, Int),
				Member("shape", witness, RowEmpty{}),
			))
			if err := u.SimplifyEffectRows(Function([]Type{Int}, result), nil); err != nil {
				t.Fatalf("SimplifyEffectRows = %v", err)
			}
			if err := u.Unify(tail, Member("extra", Int, RowEmpty{})); err != nil {
				t.Fatalf("the shared row no longer accepts a caller's extra field: %v", err)
			}
		})
	}
}

func countVars(t Type) int {
	switch t := t.(type) {
	case Var, RowVar:
		return 1
	case RowExtend:
		return countVars(t.Value()) + countVars(t.Tail())
	case RowCase:
		return countVars(t.Value()) + countVars(t.Tail())
	case Apply:
		total := 0
		for _, arg := range t.Args {
			total += countVars(arg)
		}
		return total
	case Func:
		total := countVars(t.Result())
		for _, parameter := range t.Parameters() {
			total += countVars(parameter)
		}
		return total
	}
	return 0
}

// A step that fails after one of its unifications succeeded takes that
// unification's bindings back.
func TestTransactFailureUndoesEarlierUnification(t *testing.T) {
	u := New()
	a := Var{Name: "a"}
	failure := errors.New("step failed")
	err := u.Transact(func() error {
		if err := u.Unify(a, Int); err != nil {
			t.Fatalf("Unify = %v", err)
		}
		return failure
	})
	if err != failure {
		t.Fatalf("Transact = %v, want the step's error", err)
	}
	if got := u.Resolve(a); got != Type(a) {
		t.Fatalf("a resolved to %s after a failed transaction, want unresolved", Print(got))
	}
}

// A step that succeeds keeps its bindings, and a nested failure undoes only its
// own part of an enclosing transaction.
func TestTransactSuccessKeepsBindingsAndNestingRewindsOnlyItsPart(t *testing.T) {
	u := New()
	a, b := Var{Name: "a"}, Var{Name: "b"}
	err := u.Transact(func() error {
		if err := u.Unify(a, Int); err != nil {
			return err
		}
		_ = u.Transact(func() error {
			if err := u.Unify(b, String); err != nil {
				return err
			}
			return errors.New("inner failed")
		})
		return nil
	})
	if err != nil {
		t.Fatalf("Transact = %v", err)
	}
	if got := u.Resolve(a); !Equal(got, Int) {
		t.Fatalf("a resolved to %s, want int", Print(got))
	}
	if got := u.Resolve(b); got != Type(b) {
		t.Fatalf("b resolved to %s, want unresolved", Print(got))
	}
}

// TestInstantiateOpensEffectRowsOnlyAtPositivePolarity pins that a produced
// Effect gains a fresh tail while a consumed one (parameter position) stays
// closed (design.md#effect-rows-open-at-each-use).
func TestInstantiateOpensEffectRowsOnlyAtPositivePolarity(t *testing.T) {
	eff := func() Type {
		return EffectOf(Record(RowEmpty{}), Case("A", Apply{Con: NewCon("A")}, RowEmpty{}), Int)
	}
	// Separate Effect nodes, as a parsed signature has.
	scheme := Function([]Type{Function([]Type{Int}, eff()), Int}, eff())
	got := New().Instantiate(scheme)
	fn, ok := got.(Func)
	if !ok {
		t.Fatalf("Instantiate = %s, want a function", Print(got))
	}
	outerE := fn.Result().(Apply).Args[1]
	innerE := fn.Parameters()[0].(Func).Result().(Apply).Args[1]
	_, outerTail := collectRow(outerE)
	_, innerTail := collectRow(innerE)
	if _, ok := outerTail.(RowVar); !ok {
		t.Fatalf("result Effect E stayed closed: %s (tail %T)", Print(outerE), outerTail)
	}
	if innerTail != nil {
		t.Fatalf("parameter Effect E opened: %s (tail %s)", Print(innerE), Print(innerTail))
	}
	outerR := fn.Result().(Apply).Args[0].(RecordType).Row()
	innerR := fn.Parameters()[0].(Func).Result().(Apply).Args[0].(RecordType).Row()
	_, outerRTail := collectRow(outerR)
	_, innerRTail := collectRow(innerR)
	if _, ok := outerRTail.(RowVar); !ok {
		t.Fatalf("result Effect R stayed closed: %s (tail %T)", Print(outerR), outerRTail)
	}
	if innerRTail != nil {
		t.Fatalf("parameter Effect R opened: %s (tail %s)", Print(innerR), Print(innerRTail))
	}
}

// TestInstantiateRespectsConstructorVariance opens an Effect only under a
// covariant Param; contravariant and invariant Params keep a closed row closed.
func TestInstantiateRespectsConstructorVariance(t *testing.T) {
	eff := EffectOf(Record(RowEmpty{}), Case("A", Apply{Con: NewCon("A")}, RowEmpty{}), Int)
	box := func(v Variance) Con {
		return Con{Name: "Box", Params: []Param{{Name: "a", Variance: v}}}
	}
	opened := func(t Type) bool {
		app, ok := t.(Apply)
		if !ok {
			return false
		}
		_, e, _, ok := EffectParts(app)
		if !ok {
			return false
		}
		_, tail := collectRow(e)
		_, isVar := tail.(RowVar)
		return isVar
	}
	cov := New().Instantiate(Apply{Con: box(Covariant), Args: []Type{eff}})
	if app, ok := cov.(Apply); !ok || !opened(app.Args[0]) {
		t.Fatalf("covariant Param kept Effect closed: %s", Print(cov))
	}
	contra := New().Instantiate(Apply{Con: box(Contravariant), Args: []Type{eff}})
	if app, ok := contra.(Apply); !ok || opened(app.Args[0]) {
		t.Fatalf("contravariant Param opened Effect: %s", Print(contra))
	}
	inv := New().Instantiate(Apply{Con: box(Invariant), Args: []Type{eff}})
	if app, ok := inv.(Apply); !ok || opened(app.Args[0]) {
		t.Fatalf("invariant Param opened Effect: %s", Print(inv))
	}
}
