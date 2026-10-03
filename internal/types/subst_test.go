package types

import (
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
		return append(levelsOf(t.Domain()), levelsOf(t.Codomain())...)
	}
	return nil
}

// lacksOf collects the labels every row variable in a type is known not to hold.
func lacksOf(t Type) map[string][]string {
	found := map[string][]string{}
	switch t := t.(type) {
	case RowVar:
		found[t.Name] = t.Lacks
	case RecordType:
		return lacksOf(t.Row())
	case RowExtend:
		return mergeLacks(lacksOf(t.Value()), lacksOf(t.Tail()))
	case RowCase:
		return mergeLacks(lacksOf(t.Value()), lacksOf(t.Tail()))
	case Apply:
		for _, arg := range t.Args {
			found = mergeLacks(found, lacksOf(arg))
		}
	case Func:
		found = mergeLacks(lacksOf(t.Domain()), lacksOf(t.Codomain()))
	}
	return found
}

func mergeLacks(a, b map[string][]string) map[string][]string {
	for name, lacks := range b {
		a[name] = lacks
	}
	return a
}

// TestResolveReplacesBoundVariables is the whole job of a substitution.
func TestResolveReplacesBoundVariables(t *testing.T) {
	u := New()
	if err := u.Unify(Var{Name: "a"}, Arrow(Int, String)); err != nil {
		t.Fatalf("Unify = %v", err)
	}
	want := Arrow(Int, String)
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

// TestResolveIsStable checks that resolving gives the same answer twice. A
// resolver that rewrites the substitution as it reads could give a second
// different answer, and a caller cannot tell that from a type that changed.
func TestResolveIsStable(t *testing.T) {
	u := New()
	typ := effect(Var{Name: "a"}, RowVar{Name: "e"}, rec(member("io", named("Io"))))
	if err := u.Unify(Var{Name: "a"}, Int); err != nil {
		t.Fatalf("Unify(?a, int) = %v", err)
	}
	if err := u.Unify(RowVar{Name: "e"}, Union("ParseError")); err != nil {
		t.Fatalf("Unify(e, (ParseError)) = %v", err)
	}

	first := u.Resolve(typ)
	want := effect(Int, Union("ParseError"), rec(member("io", named("Io"))))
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
	scheme := Arrow(Var{Name: "a"}, Var{Name: "a"})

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
	got := u.Instantiate(Arrow(Var{Name: "a"}, Var{Name: "a"}))

	fn, ok := got.(Func)
	if !ok {
		t.Fatalf("Instantiate = %s, want a function type", Print(got))
	}
	if !Equal(fn.Domain(), fn.Codomain()) {
		t.Errorf("the two uses of ?a came back as %s and %s, which are two variables",
			Print(fn.Domain()), Print(fn.Codomain()))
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
	got := u.Instantiate(Arrow(Var{Name: "a"}, Var{Name: "b"}))

	fn, ok := got.(Func)
	if !ok {
		t.Fatalf("Instantiate = %s, want a function type", Print(got))
	}
	if !Equal(fn.Domain(), Int) {
		t.Errorf("the domain came back as %s, want int", Print(fn.Domain()))
	}
	if _, isVar := fn.Codomain().(Var); !isVar {
		t.Errorf("the free variable came back as %s, want a fresh variable", Print(fn.Codomain()))
	}
}

// TestInstantiateRespectsLevels checks that the fresh variables are made at the
// level the caller is standing in. A variable born outside a use must not be
// general enough to satisfy a use it was never written for.
func TestInstantiateRespectsLevels(t *testing.T) {
	u := New()
	scheme := Arrow(Var{Name: "a"}, RowVar{Name: "r"})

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
	scheme := Arrow(
		effect(Int, Union("ParseError"), RowVar{Name: "r"}),
		RowVar{Name: "s", Lacks: []string{"log", "io"}},
	)
	got := u.Instantiate(scheme)

	lacks := lacksOf(got)
	if len(lacks) != 2 {
		t.Fatalf("the instantiation has %d row variables, want 2: %v", len(lacks), Print(got))
	}
	held := 0
	for _, labels := range lacks {
		held += len(labels)
	}
	if held != 2 {
		t.Errorf("the instantiation carries the labels %v, want the two labels s lacked", lacks)
	}
}

// countVars is the number of variables in a type, so a test can check the shape of
// an instantiation rather than only its printed form.
func TestInstantiatePreservesSharedSubterms(t *testing.T) {
	u := New()
	var scheme Type = Var{Name: "original"}
	for range 500 {
		scheme = Arrow(scheme, scheme)
	}
	instance := u.Instantiate(scheme)
	whole := instance
	other := u.Instantiate(scheme)
	for range 500 {
		f, ok := instance.(Func)
		if !ok {
			t.Fatal("instantiation changed the function structure")
		}
		instance = f.Domain()
		other = other.(Func).Domain()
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
		return countVars(t.Domain()) + countVars(t.Codomain())
	}
	return 0
}
