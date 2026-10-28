package types

import (
	"errors"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestUnifyTypesRollsBackEarlierPositions(t *testing.T) {
	u := New()
	x := Var{Name: "tuple-output"}
	if err := u.UnifyTypes([]Type{x, String}, []Type{Int, Float}); err == nil {
		t.Fatal("mismatched tuple accepted")
	}
	if err := u.Unify(x, String); err != nil {
		t.Fatalf("failed tuple retained its first binding: %v", err)
	}
	if !Equal(u.Resolve(x), String) {
		t.Fatal("rollback lost the later successful binding")
	}
}

// box is a one-argument constructor, used where the language's own Array type is
// not built yet.
var box = NewCon("Box", Param{Name: "T"})

// effect builds the central type from its three arguments.
func effect(a, e, r Type) Type {
	return EffectOf(Record(r), e, a)
}

// member is one labelled member of a row.
func member(label string, typ Type) Entry { return Entry{Label: label, Type: typ} }

// rec builds a closed record row from its members.
func rec(entries ...Entry) Type { return Row(entries...) }

// within runs f and fails the test if it has not finished inside the bound. A
// unifier that loops must be a failure and not a wedged suite, so the bound
// belongs to the test rather than to how fast the machine is.
func within(t *testing.T, bound time.Duration, f func(t *testing.T)) {
	t.Helper()
	done := make(chan struct{})
	go func() {
		defer close(done)
		f(t)
	}()
	select {
	case <-done:
	case <-time.After(bound):
		t.Fatalf("did not finish inside %v", bound)
	}
}

// TestUnifyRequirementsMismatchRollsBackTheErrorRow is the test this slice
// exists to pass.
//
// Unifying two Effects means unifying a type and two rows at once. Here the type
// and the error row both unify, and the requirements row does not. The binding the
// error row unification made must be gone afterwards, or the next attempt at the
// same program starts from answers the compiler already knows to be wrong.
func TestUnifyRequirementsMismatchRollsBackTheErrorRow(t *testing.T) {
	u := New()
	errorRow := RowVar{Name: "e"}
	result := Var{Name: "a"}

	left := effect(result, errorRow, rec(member("io", named("Io"))))
	right := effect(Int, CaseRow("ParseError"), rec(member("net", named("Net"))))

	// A control first: on its own, the same pair of error rows does bind, so a
	// rollback that left the binding behind would show up as a false pass here.
	control := New()
	bound := RowVar{Name: "e"}
	if err := control.Unify(effect(Int, bound, RowEmpty{}), effect(Int, CaseRow("ParseError"), RowEmpty{})); err != nil {
		t.Fatalf("the error row alone did not unify: %v", err)
	}
	if got := control.Resolve(bound); !Equal(got, CaseRow("ParseError")) {
		t.Fatalf("the error row alone resolved to %s, want (ParseError)", Print(got))
	}

	err := u.Unify(left, right)
	if err == nil {
		t.Fatalf("unifying %s with %s succeeded, so there was nothing to roll back", Print(left), Print(right))
	}
	if got := u.Resolve(errorRow); !Equal(got, errorRow) {
		t.Errorf("the error row survived the failure as %s, so its binding was not rolled back", Print(got))
	}
	if got := u.Resolve(result); !Equal(got, result) {
		t.Errorf("the result type survived the failure as %s, so its binding was not rolled back", Print(got))
	}
}

// TestUnifyEffectMismatchRollsBackEveryBinding covers the same question for the
// other two positions: a failure in the second or third argument takes back what
// the first one established.
func TestUnifyEffectMismatchRollsBackEveryBinding(t *testing.T) {
	cases := []struct {
		name string
		// right is what the left type is unified with.
		right Type
		// position is the argument of Effect the message must name.
		position string
	}{
		{
			name:     "the error row does not unify",
			right:    effect(Int, CaseRow("IOError"), rec(member("io", named("Io")))),
			position: "E",
		},
		{
			name:     "the requirements row does not unify",
			right:    effect(Int, CaseRow("ParseError"), rec(member("net", named("Net")))),
			position: "R",
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			u := New()
			result := Var{Name: "a"}
			left := effect(result, CaseRow("ParseError"), rec(member("io", named("Io"))))

			err := u.Unify(left, c.right)
			if err == nil {
				t.Fatalf("unifying %s with %s succeeded", Print(left), Print(c.right))
			}
			if !strings.Contains(err.Error(), ", at "+c.position+":") {
				t.Errorf("the message does not name the %s argument: %v", c.position, err)
			}
			if got := u.Resolve(result); !Equal(got, result) {
				t.Errorf("the result type survived the failure as %s, so its binding was not rolled back", Print(got))
			}
		})
	}
}

// TestUnifyVarWithConcreteType is the plainest thing a unifier does.
func TestUnifyVarWithConcreteType(t *testing.T) {
	u := New()
	a := Var{Name: "a"}
	if err := u.Unify(a, Int); err != nil {
		t.Fatalf("Unify(?a, int) = %v", err)
	}
	if got := u.Resolve(a); !Equal(got, Int) {
		t.Errorf("Resolve(?a) = %s, want int", Print(got))
	}
}

// TestUnifyConcreteTypes checks that two types that are not the same type are
// refused, and that the message names both of them.
func TestUnifyConcreteTypes(t *testing.T) {
	cases := []struct {
		name        string
		left, right Type
		want        bool
	}{
		{"the same primitive", Int, Int, true},
		{"different primitives", Int, String, false},
		{"a primitive and a named type", Int, named("Io"), false},
		{"different named types", named("Io"), named("Log"), false},
		{
			"the same function",
			Function([]Type{Int}, String),
			Function([]Type{Int}, String),
			true,
		},
		{
			"a function domain and codomain are not interchangeable",
			Function([]Type{Int}, String),
			Function([]Type{String}, Int),
			false,
		},
		{
			"a function and a named type",
			Function([]Type{Int}, String),
			named("Io"),
			false,
		},
		{
			"the same application",
			effect(Int, RowEmpty{}, RowEmpty{}),
			effect(Int, RowEmpty{}, RowEmpty{}),
			true,
		},
		{
			"different constructors",
			effect(Int, RowEmpty{}, RowEmpty{}),
			Apply{Con: NewCon("Other"), Args: []Type{Int, RowEmpty{}, RowEmpty{}}},
			false,
		},
		{
			"different arity",
			Apply{Con: Effect, Args: []Type{RowEmpty{}, RowEmpty{}}},
			effect(Int, RowEmpty{}, RowEmpty{}),
			false,
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			err := New().Unify(c.left, c.right)
			if got := err == nil; got != c.want {
				t.Fatalf("Unify(%s, %s) succeeded = %v, want %v (%v)",
					Print(c.left), Print(c.right), got, c.want, err)
			}
			if c.want {
				return
			}
			// A message a user can act on names both types in full.
			for _, want := range []string{Print(c.left), Print(c.right)} {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("the message does not name %s: %v", want, err)
				}
			}
		})
	}
}

// TestUnifyEffectsThatAgree is the case the whole slice is for: one type and two
// rows, unified as one question, with the rows written in a different order.
func TestUnifyEffectsThatAgree(t *testing.T) {
	u := New()
	left := effect(Int,
		CaseRow("ParseError", "NoSuchFile"),
		rec(member("io", named("Io")), member("log", named("Log"))))
	right := effect(Int,
		CaseRow("NoSuchFile", "ParseError"),
		rec(member("log", named("Log")), member("io", named("Io"))))

	if err := u.Unify(left, right); err != nil {
		t.Fatalf("Unify(%s, %s) = %v", Print(left), Print(right), err)
	}
}

// TestUnifyInsideFunctionTypes checks that a row under an arrow is found and
// named, because that is where a type is hardest to see in a message.
func TestUnifyInsideFunctionTypes(t *testing.T) {
	cases := []struct {
		name        string
		left, right Type
		wantErr     bool
		wantPath    []string
	}{
		{
			name:  "the same function",
			left:  Function([]Type{Int}, String),
			right: Function([]Type{Int}, String),
		},
		{
			// A function's own parts are not named positions, so the message names
			// no position here. It still has to name both types.
			name:    "the domain differs",
			left:    Function([]Type{Int}, String),
			right:   Function([]Type{Bool}, String),
			wantErr: true,
		},
		{
			name: "an open row inside a function unifies",
			left: Function([]Type{
				effect(Int, RowEmpty{}, RowVar{Name: "r"}),
			}, Bool),
			right: Function([]Type{
				effect(Int, RowEmpty{}, rec(member("io", named("Io")))),
			}, Bool),
		},
		{
			name: "a row inside a function does not unify",
			left: Function([]Type{
				effect(Int, RowEmpty{}, rec(member("io", named("Io")))),
			}, Bool),
			right: Function([]Type{
				effect(Int, RowEmpty{}, rec(member("net", named("Net")))),
			}, Bool),
			wantErr:  true,
			wantPath: []string{"R"},
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			err := New().Unify(c.left, c.right)
			if !c.wantErr {
				if err != nil {
					t.Fatalf("Unify(%s, %s) = %v", Print(c.left), Print(c.right), err)
				}
				return
			}
			if err == nil {
				t.Fatalf("Unify(%s, %s) succeeded", Print(c.left), Print(c.right))
			}
			if err == nil {
				t.Fatalf("Unify(%s, %s) succeeded", Print(c.left), Print(c.right))
			}
			var m *MismatchError
			if !errors.As(err, &m) {
				t.Fatalf("the error is %T, not a MismatchError: %v", err, err)
			}
			if !slices.Equal(m.Path, c.wantPath) {
				t.Errorf("the message names the positions %v, want %v: %v", m.Path, c.wantPath, err)
			}
		})
	}
}

// TestOccursCheckOnTypeVariable refuses a binding that would make a type contain
// itself. A unifier without that check builds an infinite type and then loops.
func TestOccursCheckOnTypeVariable(t *testing.T) {
	a := Var{Name: "a"}
	for _, recursive := range []Type{
		Apply{Con: box, Args: []Type{a}},
		Record(Row(Entry{Label: "self", Type: a})),
	} {
		u := New()
		err := u.Unify(a, recursive)
		if err == nil {
			t.Fatalf("unifying ?a with %s succeeded, so the type would contain itself", Print(recursive))
		}
		if got := u.Resolve(a); !Equal(got, a) {
			t.Errorf("Resolve(?a) = %s after the failure, so its binding was not rolled back", Print(got))
		}
		if !strings.Contains(err.Error(), "a occurs") {
			t.Errorf("the message does not name the variable: %v", err)
		}
	}
}

// TestOccursCheckOnRowVariable is the same refusal for a row.
func TestOccursCheckOnRowVariable(t *testing.T) {
	u := New()
	r := RowVar{Name: "r"}
	row := Member("io", named("Io"), r)

	err := u.Unify(r, row)
	if err == nil {
		t.Fatal("unifying a row variable with a row holding it succeeded")
	}
	if got := u.Resolve(r); !Equal(got, r) {
		t.Errorf("Resolve(r) = %s after the failure, so the binding was not rolled back", Print(got))
	}
}

// TestUnifyRowVariableWithConcreteRow checks what a row variable becomes.
func TestUnifyRowVariableWithConcreteRow(t *testing.T) {
	cases := []struct {
		name string
		row  Type
		want Type
	}{
		{"one member", rec(member("io", named("Io"))), rec(member("io", named("Io")))},
		{"the empty row", RowEmpty{}, RowEmpty{}},
		{"a union row", CaseRow("ParseError"), CaseRow("ParseError")},
		{
			"two members",
			rec(member("io", named("Io")), member("log", named("Log"))),
			rec(member("io", named("Io")), member("log", named("Log"))),
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			u := New()
			r := RowVar{Name: "r"}
			if err := u.Unify(r, c.row); err != nil {
				t.Fatalf("Unify(r, %s) = %v", Print(c.row), err)
			}
			if got := u.Resolve(r); !Equal(got, c.want) {
				t.Errorf("Resolve(r) = %s, want %s", Print(got), Print(c.want))
			}
		})
	}
}

// TestUnifyRowVariableWithRowVariable checks the level rule: the younger variable
// moves, so a row made in a deeper scope is the one that gives way.
func TestUnifyRowVariableWithRowVariable(t *testing.T) {
	// Both orders must give the same answer, or the order of the arguments would
	// decide what a type means.
	for _, order := range []struct {
		name        string
		left, right Type
	}{
		{"younger first", RowVar{Name: "r2", Level: 1}, RowVar{Name: "r1", Level: 0}},
		{"older first", RowVar{Name: "r1", Level: 0}, RowVar{Name: "r2", Level: 1}},
	} {
		t.Run(order.name, func(t *testing.T) {
			u := New()
			if err := u.Unify(order.left, order.right); err != nil {
				t.Fatalf("Unify(%s, %s) = %v", Print(order.left), Print(order.right), err)
			}
			if got := u.Resolve(order.left); !Equal(got, RowVar{Name: "r1", Level: 0}) {
				t.Errorf("Resolve(%s) = %s, want r1 at level 0", Print(order.left), Print(got))
			}
			if got := u.Resolve(order.right); !Equal(got, RowVar{Name: "r1", Level: 0}) {
				t.Errorf("Resolve(%s) = %s, want r1 at level 0", Print(order.right), Print(got))
			}
		})
	}
}

// TestMismatchedLabelsAreNamed is the error a user meets when they provide the
// wrong thing, so it must say which labels were wanted and which were found.
func TestMismatchedLabelsAreNamed(t *testing.T) {
	cases := []struct {
		name string
		left Type
		// right is what the left row is unified with.
		right Type
		// wantLabels are the labels the message must name, all of them.
		wantLabels []string
	}{
		{
			name:       "one label each",
			left:       rec(member("io", named("Io"))),
			right:      rec(member("net", named("Net"))),
			wantLabels: []string{"io", "net"},
		},
		{
			name:       "a row with a label and the empty row",
			left:       rec(member("io", named("Io"))),
			right:      RowEmpty{},
			wantLabels: []string{"io"},
		},
		{
			name:       "several labels with nowhere to go",
			left:       rec(member("io", named("Io")), member("log", named("Log"))),
			right:      rec(member("net", named("Net"))),
			wantLabels: []string{"io", "log", "net"},
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			err := New().Unify(c.left, c.right)
			if err == nil {
				t.Fatalf("unifying %s with %s succeeded", Print(c.left), Print(c.right))
			}
			for _, label := range c.wantLabels {
				if !strings.Contains(err.Error(), label) {
					t.Errorf("the message does not name the label %s: %v", label, err)
				}
			}
			for _, typ := range []string{Print(c.left), Print(c.right)} {
				if !strings.Contains(err.Error(), typ) {
					t.Errorf("the message does not name %s: %v", typ, err)
				}
			}
		})
	}
}

// TestRowsUnifyWhateverTheMemberOrder checks that a row is a set: two rows with
// the same members unify however they were written down.
func TestRowsUnifyWhateverTheMemberOrder(t *testing.T) {
	left := rec(member("log", named("Log")), member("io", named("Io")), member("net", named("Net")))
	right := rec(member("net", named("Net")), member("log", named("Log")), member("io", named("Io")))

	if err := New().Unify(left, right); err != nil {
		t.Fatalf("Unify(%s, %s) = %v", Print(left), Print(right), err)
	}
}

// TestRowsWithSharedTail checks the case a pair of rows with the same open part
// makes. They are the same row only when they hold the same members: a label one
// of them has and the other does not would have to come out of the one variable
// behind both, which would give the row that already has it the label twice.
func TestRowsWithSharedTail(t *testing.T) {
	t.Run("the same members unify", func(t *testing.T) {
		for _, tail := range []Type{
			RowVar{Name: "r"},
			RowVar{Name: "r", Level: 2},
		} {
			u := New()
			left := Member("io", named("Io"), tail)
			right := Member("io", named("Io"), tail)

			if err := u.Unify(left, right); err != nil {
				t.Fatalf("Unify(%s, %s) = %v", Print(left), Print(right), err)
			}
			wantTail := tail.(RowVar)
			wantTail.Lacks = []string{"io"}
			want := Member("io", named("Io"), wantTail)
			if got := u.Resolve(left); !Equal(got, want) {
				t.Errorf("Resolve(%s) = %s, want its tail to lack io", Print(left), Print(got))
			}
		}
	})

	t.Run("different members are refused", func(t *testing.T) {
		u := New()
		tail := RowVar{Name: "r"}
		left := Member("io", named("Io"), tail)
		right := Member("log", named("Log"), tail)

		err := u.Unify(left, right)
		if err == nil {
			t.Fatalf("unifying %s with %s succeeded, so a row holds a label twice", Print(left), Print(right))
		}
		for _, label := range []string{"io", "log"} {
			if !strings.Contains(err.Error(), label) {
				t.Errorf("the message does not name the label %s: %v", label, err)
			}
		}
	})
}

// TestRowVariableCannotHoldALabelItLacks is the lacks-constraint: a row that
// already has a label cannot get it a second time through a variable that must
// not have it.
func TestRowVariableCannotHoldALabelItLacks(t *testing.T) {
	u := New()
	r := RowVar{Name: "r", Lacks: []string{"io"}}

	err := u.Unify(r, rec(member("io", named("Io"))))
	if err == nil {
		t.Fatal("unifying a row variable that lacks io with a row holding io succeeded")
	}
	if !strings.Contains(err.Error(), "io") {
		t.Errorf("the message does not name the label: %v", err)
	}
}

// TestLacksPassesOntoTheTail checks that the constraint reaches whatever stands
// for the rest of the row. Without that, a later unification could put a label in
// the tail that the row already has elsewhere.
func TestLacksPassesOntoTheTail(t *testing.T) {
	u := New()
	r := RowVar{Name: "r", Lacks: []string{"io"}}
	tail := RowVar{Name: "t"}

	// The tail lacks both its prefix's label and everything r lacked.
	if err := u.Unify(r, Member("log", named("Log"), tail)); err != nil {
		t.Fatalf("Unify(r, { log: Log | t }) = %v", err)
	}
	want := RowVar{Name: "t", Level: 0, Lacks: []string{"io", "log"}}
	if got := u.Resolve(tail); !Equal(got, want) {
		t.Errorf("the tail came back as %s, want it lacking io", Print(got))
	}
}

// TestRowInsideABoundApplication is the second hard case: a type variable bound
// to an application with a row inside it, where a later unification forces that
// row. The occurs check and the level lowering both have to survive it.
func TestRowInsideABoundApplication(t *testing.T) {
	u := New()
	whole := Var{Name: "t"}

	if err := u.Unify(whole, effect(Int, CaseRow("ParseError"), RowVar{Name: "r"})); err != nil {
		t.Fatalf("Unify(?t, Effect<r, (ParseError), int>) = %v", err)
	}

	// Forcing the row inside the application must work, and must reach the
	// variable the application was bound to. The other two arguments are the same
	// on both sides, so the row is the only thing under test.
	if err := u.Unify(whole, effect(Int, CaseRow("ParseError"), rec(member("io", named("Io"))))); err != nil {
		t.Fatalf("unifying the row inside a bound application = %v", err)
	}
	want := effect(Int, CaseRow("ParseError"), rec(member("io", named("Io"))))
	if got := u.Resolve(whole); !Equal(got, want) {
		t.Errorf("Resolve(?t) = %s, want %s", Print(got), Print(want))
	}

	// A row that cannot take what it is given must still be refused, and the
	// refusal must not take back the bindings made before it.
	if err := u.Unify(whole, effect(Int, CaseRow("ParseError"), rec(member("net", named("Net"))))); err == nil {
		t.Fatal("forcing a row inside a bound application succeeded against a row that cannot unify")
	}
	if got := u.Resolve(whole); !Equal(got, want) {
		t.Errorf("Resolve(?t) = %s after the refusal, want the earlier answer %s", Print(got), Print(want))
	}
}

// TestPathologicalDoesNotHang holds two terms built to make a naive occurs check
// crawl. Each has to finish inside a bound, so a unifier that loops is a failure
// and not a wedged suite.
//
// The first is a chain in which every link names the next one twice, so a check
// that follows every path through a type visits two to the power of the depth.
// The second is a wide type from an outer scope reached from many bindings in a
// deeper one, so a check that visits every variable reads all of it again for
// every binding.
func TestPathologicalDoesNotHang(t *testing.T) {
	t.Run("a chain that branches twice at every level", func(t *testing.T) {
		const depth = 60
		within(t, 60*time.Second, func(t *testing.T) {
			u := New()
			name := func(i int) string { return "v" + strconv.Itoa(i) }

			if err := u.Unify(Var{Name: name(depth)}, Int); err != nil {
				t.Fatalf("the bottom of the chain did not bind: %v", err)
			}
			for i := depth - 1; i >= 0; i-- {
				next := Var{Name: name(i + 1)}
				branch := Function([]Type{next}, next)
				if err := u.Unify(Var{Name: name(i)}, branch); err != nil {
					t.Fatalf("the link at level %d did not bind: %v", i, err)
				}
			}
			// Forcing the head against the same shape forces every link under it,
			// and each link names the one below it twice.
			if err := u.Unify(Var{Name: name(0)}, sharedChain(depth, true)); err != nil {
				t.Fatalf("Unify(?%s, the same shared chain) failed", name(0))
			}
		})
	})

	t.Run("a deep type from an outer scope bound many times", func(t *testing.T) {
		const deep = 20000
		const many = 2000
		within(t, 60*time.Second, func(t *testing.T) {
			u := New()
			// An older bound variable is the level-based pruning boundary. Reaching
			// it from a younger binding must not rewalk its entire structural type.
			outer := Var{Name: "outer", Level: 1}
			var deepType Type = Var{Name: "bottom", Level: 1}
			for range deep {
				deepType = Function([]Type{Bool}, deepType)
			}
			if err := u.Unify(outer, deepType); err != nil {
				t.Fatal("the outer variable did not accept the deep type")
			}
			for i := range many {
				reacher := Var{Name: "x" + strconv.Itoa(i), Level: 2}
				if err := u.Unify(reacher, Function([]Type{outer}, Bool)); err != nil {
					t.Errorf("the binding at %d failed", i)
					return
				}
				if err := u.Unify(outer, Var{Name: "y" + strconv.Itoa(i), Level: 2}); err != nil {
					t.Fatal("an outer binding did not unify with a younger variable")
				}
			}
			if got := u.Resolve(Var{Name: "bottom", Level: 1}); !Equal(got, Var{Name: "bottom", Level: 1}) {
				t.Errorf("the bottom variable resolved to %s, want ?bottom at level 1", Print(got))
			}
			want := Function([]Type{deepType}, Bool)
			if !Equal(u.Resolve(Var{Name: "x0", Level: 2}), want) {
				t.Fatal("a younger binding did not retain the outer type")
			}
			if !Equal(u.Resolve(Var{Name: "y0", Level: 2}), deepType) {
				t.Fatal("a reversed variable binding did not retain the outer type")
			}
		})
	})
}

// TestDeepChainUnifies checks that depth costs time in proportion to itself. A
// check that visits every variable on every binding costs the square of the depth
// instead, which is the difference this slice has to make.
//
// Every node here is visited once, so the input is a chain and not a lattice. A
// chain with each node naming the one below it twice is a different input with a
// different cost, and TestSharedSubtermsUnifyIsLinear is the test for it.
func TestDeepChainUnifies(t *testing.T) {
	const depth = 2000

	within(t, 60*time.Second, func(t *testing.T) {
		u := New()
		// The domain names the chain and the codomain says int, so each node is
		// reached along one path and the walk is proportional to the depth.
		var left, right Type = Int, Int
		for range depth {
			left = Function([]Type{left}, Bool)
			right = Function([]Type{right}, Bool)
		}
		if err := u.Unify(left, right); err != nil {
			t.Errorf("unifying two chains of %d functions = %v", depth, err)
		}
	})

	within(t, 60*time.Second, func(t *testing.T) {
		u := New()
		var left, right Type = Int, Int
		for range depth {
			left = Function([]Type{left}, Bool)
			right = Function([]Type{right}, String)
		}
		// The two chains differ at the bottom, which is where a checker finds out
		// about a term that was built wrongly.
		if err := u.Unify(left, right); err == nil {
			t.Errorf("unifying two different chains of %d functions succeeded", depth)
		}
	})
}

// TestSharedSubtermsUnifyIsLinear is the test for the case a type checker meets
// constantly and a tree-walking unifier dies on: one type used at several
// positions, so the type is a lattice rather than a tree.
//
// Each node here names the node below it twice, so a unifier that walks the same
// pair twice visits two to the power of the depth. A unifier that visits each pair
// once visits depth pairs. Both shapes must give the right answer as well as
// finish, so this test asserts the answer and not only that it returned.
func TestSharedSubtermsUnifyIsLinear(t *testing.T) {
	const depth = 500

	cases := []struct {
		name  string
		build func(shared bool) Type
		equal bool
	}{
		{
			name:  "the same shared type on both sides",
			build: func(shared bool) Type { return sharedChain(depth, true) },
			equal: true,
		},
		{
			name: "the same shared record type on both sides",
			build: func(shared bool) Type {
				var record Type = Int
				for range 60 {
					record = Record(Row(member("left", record), member("right", record)))
				}
				return record
			},
			equal: true,
		},
		{
			name: "one shared and one plain chain",
			// These types differ in their codomains. Sharing cannot hide that mismatch.
			build: func(shared bool) Type {
				if shared {
					return sharedChain(depth, true)
				}
				return plainChain(depth, Bool)
			},
			equal: false,
		},
		{
			name: "a shared chain against a different one",
			build: func(shared bool) Type {
				if shared {
					return sharedChain(depth, true)
				}
				return plainChain(depth, String)
			},
			equal: false,
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			within(t, 60*time.Second, func(t *testing.T) {
				u := New()
				err := u.Unify(c.build(true), c.build(false))
				if got := err == nil; got != c.equal {
					t.Fatalf("unifying the two types succeeded = %v, want %v", got, c.equal)
				}
			})
		})
	}
}

// sharedChain is a chain of depth d in which each node names the node below it
// twice, so one type appears at an exponential number of positions.
func sharedChain(d int, shared bool) Type {
	typ := Type(Int)
	if !shared {
		return plainChain(d, Bool)
	}
	for range d {
		typ = Function([]Type{typ}, typ)
	}
	return typ
}

// plainChain is a chain of depth d whose nodes are each reached along one path, so
// the walk is proportional to d.
func plainChain(d int, codomain Type) Type {
	typ := Type(Int)
	for range d {
		typ = Function([]Type{typ}, codomain)
	}
	return typ
}

func TestUnifyOperandSymmetry(t *testing.T) {
	for _, concrete := range []Type{Int, Function([]Type{Int}, Bool), named("Io")} {
		for _, reverse := range []bool{false, true} {
			u := New()
			v := Var{Name: "a"}
			left, right := Type(v), concrete
			if reverse {
				left, right = right, left
			}
			if err := u.Unify(left, right); err != nil {
				t.Fatalf("Unify(%s, %s) = %v", Print(left), Print(right), err)
			}
			if got := u.Resolve(v); !Equal(got, concrete) {
				t.Fatalf("Resolve = %s, want %s", Print(got), Print(concrete))
			}
		}
	}
}

func TestUnifyVariableWithItself(t *testing.T) {
	for _, v := range []Type{Var{Name: "a"}, RowVar{Name: "r"}} {
		u := New()
		if err := u.Unify(v, v); err != nil {
			t.Fatalf("Unify(%s, itself) = %v", Print(v), err)
		}
		if got := u.Resolve(v); !Equal(got, v) {
			t.Fatalf("Resolve = %s, want %s", Print(got), Print(v))
		}
	}
}

func TestUnifyPreservesExistingRowBindings(t *testing.T) {
	u := New()
	r, s := RowVar{Name: "r"}, RowVar{Name: "s"}
	io, log := rec(member("io", named("Io"))), rec(member("log", named("Log")))
	if err := u.Unify(r, io); err != nil {
		t.Fatal(err)
	}
	if err := u.Unify(s, log); err != nil {
		t.Fatal(err)
	}
	if err := u.Unify(r, s); err == nil {
		t.Fatal("different bound rows unified")
	}
	if !Equal(u.Resolve(r), io) || !Equal(u.Resolve(s), log) {
		t.Fatal("a failed unification changed an existing row binding")
	}
}

func TestUnifyClosedAndOpenRowTails(t *testing.T) {
	u := New()
	r := RowVar{Name: "r"}
	if err := u.Unify(Member("io", named("Io"), r), rec(member("io", named("Io")))); err != nil {
		t.Fatal(err)
	}
	if got := u.Resolve(r); !Equal(got, RowEmpty{}) {
		t.Fatalf("Resolve(r) = %s, want never", Print(got))
	}
	if err := u.Unify(r, rec(member("log", named("Log")))); err == nil {
		t.Fatal("a tail fixed to the empty row grew a member")
	}
}

func TestUnifyCompressionRollback(t *testing.T) {
	u := New()
	a, b, c := RowVar{Name: "a"}, RowVar{Name: "b"}, RowVar{Name: "c"}
	if err := u.Unify(a, b); err != nil {
		t.Fatal(err)
	}
	if err := u.Unify(b, c); err != nil {
		t.Fatal(err)
	}
	io := rec(member("io", named("Io")))
	if err := u.Unify(c, io); err != nil {
		t.Fatal(err)
	}
	// Resolving the open row compresses (a, b) -> c before the codomain fails.
	left := Function([]Type{Member("x", named("X"), a)}, String)
	right := Function([]Type{rec(member("x", named("X")), member("io", named("Io")))}, Bool)
	if err := u.Unify(left, right); err == nil {
		t.Fatal("different codomains unified")
	}
	for _, v := range []Type{a, b, c} {
		if got := u.Resolve(v); !Equal(got, io) {
			t.Fatalf("rollback lost an earlier binding: Resolve = %s, want { io: Io }", Print(got))
		}
	}
}

func TestUnifyRollbackRestoresLevels(t *testing.T) {
	u := New()
	deep := Var{Name: "deep", Level: 3}
	_ = u.Resolve(deep)
	left := effect(Var{Name: "outer"}, RowEmpty{}, rec(member("io", named("Io"))))
	right := effect(Function([]Type{deep}, Int), RowEmpty{}, rec(member("log", named("Log"))))
	if err := u.Unify(left, right); err == nil {
		t.Fatal("different requirements rows unified")
	}
	if got := u.Resolve(deep); !Equal(got, Var{Name: "deep", Level: 3}) {
		t.Fatalf("the speculative binding changed an earlier variable's level: %#v", got)
	}
}

func TestRowTailLacksItsPrefix(t *testing.T) {
	u := New()
	r := RowVar{Name: "r"}
	row := Member("io", named("Io"), r)
	if err := u.Unify(row, Member("io", named("Io"), RowVar{Name: "s"})); err != nil {
		t.Fatal(err)
	}
	if err := u.Unify(r, rec(member("io", named("Io")))); err == nil {
		t.Fatal("an open row's tail accepted a label already in its prefix")
	}
}

func TestLacksRollbackWithTwoRows(t *testing.T) {
	u := New()
	e := RowVar{Name: "errors"}
	left := effect(Var{Name: "a"}, Case("ParseError", named("ParseError"), e), rec(member("io", named("Io"))))
	right := effect(Int, Case("ParseError", named("ParseError"), RowVar{Name: "other"}), rec(member("log", named("Log"))))
	if err := u.Unify(left, right); err == nil {
		t.Fatal("different requirements rows unified")
	}
	if err := u.Unify(e, CaseRow("ParseError")); err != nil {
		t.Fatalf("an E constraint survived the R mismatch: %v", err)
	}
}

func TestSharedArgumentsDoNotHideConstructorMismatch(t *testing.T) {
	args, other := []Type{Int}, []Type{Int}
	left := Function([]Type{Apply{Con: box, Args: args}}, Apply{Con: NewCon("Other", Param{}), Args: args})
	right := Function([]Type{Apply{Con: box, Args: other}}, Apply{Con: box, Args: other})
	if err := New().Unify(left, right); err == nil {
		t.Fatal("shared arguments hid different constructors")
	}
}

func TestUnifyConstructorModules(t *testing.T) {
	left := Apply{Con: Con{Module: "a.quill", Name: "Pair", Params: []Param{{Name: "a"}}}, Args: []Type{Int}}
	for _, module := range []string{"a.quill", "b.quill", ""} {
		t.Run(module, func(t *testing.T) {
			right := left
			right.Con.Module = module
			err := New().Unify(left, right)
			if (err == nil) != (module == "a.quill") {
				t.Fatalf("unifying a.quill.Pair with %q.Pair returned %v", module, err)
			}
			if got := Print(right); got != "Pair<int>" {
				t.Fatalf("display name is %q, want Pair<int>", got)
			}
		})
	}
}

// TestSharedPartsDoNotHideAPreconditionMismatch is the same question one level
// down (design.md#preconditions): two function types with the same parameters and
// result and different `requires` demands, reached through a pair of types that
// share their parts. A unification remembers the pairs it has already been
// inside, so the pair it stops at must be the pair it was in, and not a pair
// that only shares its parts with it.
func TestSharedPartsDoNotHideAPreconditionMismatch(t *testing.T) {
	atMostZero := PredBinary{Op: "<=", Left: PredInt{Text: "0"}, Right: PredName{Name: "n"}}
	atMostOne := PredBinary{Op: "<=", Left: PredInt{Text: "1"}, Right: PredName{Name: "n"}}
	plain := NamedFunction([]Type{Int}, []string{"n"}, String)
	demanding := plain.WithPrecondition([]string{"n"}, atMostZero)
	otherPlain := NamedFunction([]Type{Int}, []string{"n"}, String)
	otherDemanding := otherPlain.WithPrecondition([]string{"n"}, atMostOne)

	left := Function([]Type{plain, demanding}, Int)
	right := Function([]Type{otherPlain, otherDemanding}, Int)
	if err := New().Unify(left, right); err == nil {
		t.Fatal("two function types that require different bounds unified")
	}
}

func TestFreshRowTailsCannotCaptureTheOtherEffectArgument(t *testing.T) {
	u := New()
	e := RowVar{Name: "errors"}
	r := RowVar{Name: "r1"}
	left := effect(Int, Case("ParseError", named("ParseError"), e), Member("io", named("Io"), r))
	right := effect(Int, Case("Other", named("Other"), RowVar{Name: "otherErrors"}), rec(member("io", named("Io"))))
	if err := u.Unify(left, right); err != nil {
		t.Fatal(err)
	}
	if err := u.Unify(e, CaseRow("Other", "Third")); err != nil {
		t.Fatalf("a fresh E tail captured the independent R variable: %v", err)
	}
	if !Equal(u.Resolve(r), RowEmpty{}) || !Equal(u.Resolve(e), CaseRow("Other", "Third")) {
		t.Fatal("the two Effect rows did not retain independent substitutions")
	}
}

func TestUnifyChecksConstructorContract(t *testing.T) {
	for _, typ := range []Type{
		Func{},
		RowExtend{},
		RowCase{},
		Apply{Con: box, Args: []Type{Int, Bool}},
		effect(Int, Int, RowEmpty{}),
		effect(RowEmpty{}, RowEmpty{}, RowEmpty{}),
	} {
		for _, withVariable := range []bool{false, true} {
			left := typ
			if withVariable {
				left = Var{Name: "a"}
			}
			if err := New().Unify(left, typ); err == nil {
				t.Fatalf("accepted a constructor with invalid arguments: %s", Print(typ))
			}
		}
	}
}

func TestOccursCheckOnSharedSubterms(t *testing.T) {
	v := Var{Name: "recursive"}
	var typ Type = v
	for range 500 {
		typ = Function([]Type{typ}, typ)
	}
	u := New()
	if err := u.Unify(v, typ); err == nil {
		t.Fatal("a variable accepted a shared type containing itself")
	}
	if !Equal(u.Resolve(v), v) {
		t.Fatal("the failed occurs check left a binding")
	}
}

// TestUnifyKindsAreRefused checks that a row does not quietly stand for a type,
// or the other way round. A variable is one thing, and a name is one thing.
func TestUnifyKindsAreRefused(t *testing.T) {
	cases := []struct {
		name        string
		left, right Type
	}{
		{"a row variable against a type", RowVar{Name: "r"}, Int},
		{"a type variable against a row", Var{Name: "a"}, RowEmpty{}},
		{"a type against a row", Int, RowEmpty{}},
		{"a type variable against a row variable", Var{Name: "a"}, RowVar{Name: "a"}},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if err := New().Unify(c.left, c.right); err == nil {
				t.Errorf("Unify(%s, %s) succeeded", Print(c.left), Print(c.right))
			}
		})
	}
}

// TestClosedRowTailIsReadAsOneRow pins the unifier's call on the one state the
// representation allows and a row must not have: a closed row in tail position.
// It is the same row as the long one, and the unifier is what says so.
func TestClosedRowTailIsReadAsOneRow(t *testing.T) {
	nested := Member("io", named("Io"), rec(member("log", named("Log"))))
	flat := rec(member("io", named("Io")), member("log", named("Log")))

	if err := New().Unify(nested, flat); err != nil {
		t.Errorf("a row with a closed row in tail position did not unify with the long row: %v", err)
	}
}

// TestRowStatesAreRefused pins the other two normalisation calls: a row that holds
// one label twice, and a chain that changes notation halfway. Both are states the
// representation allows, and a printer cannot print them honestly, so the
// component that builds rows refuses them.
func TestRowStatesAreRefused(t *testing.T) {
	cases := []struct {
		name string
		row  Type
	}{
		{
			name: "a label twice",
			row: Member("io", named("Io"),
				Member("io", named("Other"), RowEmpty{})),
		},
		{
			name: "a record in front of a union",
			row: Member("io", named("Io"),
				Case("ParseError", named("ParseError"), RowEmpty{})),
		},
		{
			name: "a type in tail position",
			row:  Member("io", named("Io"), Int),
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			// The printer and Equal stay total over these rows, so the refusal has
			// to come from the unifier and not from being unable to read the row.
			_ = Print(c.row)
			_ = Equal(c.row, c.row)
			if err := New().Unify(c.row, RowVar{Name: "r"}); err == nil {
				t.Errorf("unifying %s with a row variable succeeded", Print(c.row))
			}
		})
	}
}

func TestApplyVariablePeelsTrailingConstructorArguments(t *testing.T) {
	f := Var{Name: "f"}
	a := Var{Name: "a"}
	u := New()
	if err := u.Unify(ApplyVar{Head: f, Args: []Type{a}}, Apply{Con: NewCon("Map", Param{}, Param{}), Args: []Type{String, Int}}); err != nil {
		t.Fatal(err)
	}
	if got, want := Print(u.Resolve(f)), "Map<string>"; got != want {
		t.Fatalf("f = %s, want %s", got, want)
	}
	if got, want := Print(u.Resolve(a)), "int"; got != want {
		t.Fatalf("a = %s, want %s", got, want)
	}
	if !Equal(u.Resolve(ApplyVar{Head: f, Args: []Type{a}}), Apply{Con: NewCon("Map", Param{}, Param{}), Args: []Type{String, Int}}) {
		t.Fatal("resolved application is not canonical")
	}
}

func TestApplyVariableUnifiesWithListAndEffect(t *testing.T) {
	cases := []struct {
		name string
		con  Con
		args []Type
		want string
	}{
		{name: "Array", con: NewCon("Array", Param{Name: "A"}), args: []Type{Int}, want: "Array"},
		{name: "Effect", con: Effect, args: []Type{Record(RowEmpty{}), RowEmpty{}, Int}, want: "Effect<{}, never>"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f, a := Var{Name: "f"}, Var{Name: "a"}
			u := New()
			if err := u.Unify(ApplyVar{Head: f, Args: []Type{a}}, Apply{Con: tc.con, Args: tc.args}); err != nil {
				t.Fatal(err)
			}
			if got := Print(u.Resolve(f)); got != tc.want {
				t.Fatalf("f = %s, want %s", got, tc.want)
			}
			if got := Print(u.Resolve(a)); got != "int" {
				t.Fatalf("a = %s, want int", got)
			}
		})
	}
}

func TestApplyVariableBindingIsConsistentAndRollsBack(t *testing.T) {
	f, a := Var{Name: "f"}, Var{Name: "a"}
	u := New()
	variableApp := ApplyVar{Head: f, Args: []Type{a}}
	list := Apply{Con: NewCon("Array", Param{}), Args: []Type{Int}}
	if err := u.Unify(variableApp, list); err != nil {
		t.Fatal(err)
	}
	if err := u.Unify(variableApp, list); err != nil {
		t.Fatalf("same binding: %v", err)
	}
	if err := u.Unify(variableApp, Apply{Con: NewCon("Array", Param{}), Args: []Type{String}}); err == nil {
		t.Fatal("inconsistent binding succeeded")
	}
	if !Equal(u.Resolve(variableApp), list) {
		t.Fatal("failed unification did not roll back the prior binding")
	}
}

func TestDistinctApplyVariablesUnifyTheirHeadsAndArguments(t *testing.T) {
	f, g := Var{Name: "f"}, Var{Name: "g"}
	a, b := Var{Name: "a"}, Var{Name: "b"}
	u := New()
	if err := u.Unify(ApplyVar{Head: f, Args: []Type{a}}, ApplyVar{Head: g, Args: []Type{b}}); err != nil {
		t.Fatal(err)
	}
	if !Equal(u.Resolve(f), u.Resolve(g)) || !Equal(u.Resolve(a), u.Resolve(b)) {
		t.Fatal("distinct heads or arguments were not unified")
	}
}

func TestApplyVariableUsesPreviouslyBoundHeadAndChecksKinds(t *testing.T) {
	f := Var{Name: "f"}
	u := New()
	partial := Apply{Con: NewCon("Map", Param{}, Param{}), Args: []Type{String}}
	if err := u.Unify(f, partial); err != nil {
		t.Fatal(err)
	}
	app := ApplyVar{Head: f, Args: []Type{Int}}
	if err := u.Unify(app, Apply{Con: partial.Con, Args: []Type{String, Int}}); err != nil {
		t.Fatal(err)
	}
	if err := u.Unify(app, Apply{Con: partial.Con, Args: []Type{String, Bool}}); err == nil {
		t.Fatal("bound head accepted an inconsistent trailing argument")
	}

	for _, test := range []struct {
		invalid Type
		want    []string
	}{
		{invalid: Apply{Con: NewCon("Array", Param{}), Args: []Type{Int, Int}}, want: []string{"*", "->"}},
		{invalid: Apply{Con: Effect, Args: []Type{Record(RowEmpty{}), Int, Int}}, want: []string{"found *", "expected Row"}},
	} {
		err := New().DefaultKinds(test.invalid)
		if err == nil || !strings.Contains(err.Error(), "kind mismatch") {
			t.Errorf("DefaultKinds(%s) = %v, want a kind mismatch", Print(test.invalid), err)
			continue
		}
		for _, want := range test.want {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("DefaultKinds(%s) = %v, want it to name %q", Print(test.invalid), err, want)
			}
		}
	}
}

func TestKindConstraintsRollBackWithFailedUnification(t *testing.T) {
	f := Var{Name: "f"}
	u := New()
	err := u.Unify(ApplyVar{Head: f, Args: []Type{Int}}, Apply{Con: NewCon("Array", Param{}), Args: []Type{String}})
	if err == nil {
		t.Fatal("mismatched element types unified")
	}
	if err := u.Unify(f, Int); err != nil {
		t.Fatalf("failed unification left a kind binding behind: %v", err)
	}
}

func TestScopedErrorsMatchFirstOccurrence(t *testing.T) {
	u := New()
	tail := RowVar{Name: "tail"}
	left := Case("Stop", Int, Case("Stop", String, RowEmpty{}))
	if err := u.Unify(left, Case("Stop", Int, tail)); err != nil {
		t.Fatal(err)
	}
	if !Equal(u.Resolve(tail), Case("Stop", String, RowEmpty{})) {
		t.Fatalf("residual = %s", Print(u.Resolve(tail)))
	}
	if got := Print(left); got != "(Stop)" {
		t.Fatalf("display = %s", got)
	}
	if err := New().Unify(left, Case("Stop", String, RowVar{Name: "other"})); err == nil {
		t.Fatal("matched a later occurrence instead of the first")
	}
}

// TestMismatchReasonNamesKinds checks the words a mismatch uses for each kind of
// type, and that a difference the printed types already show gets no reason.
func TestMismatchReasonNamesKinds(t *testing.T) {
	kinds := []struct {
		name string
		typ  Type
		want string
	}{
		{"a built-in type", Int, "a built-in type"},
		{"a named type", named("Nope"), "a named type"},
		{"a tuple", Apply{Con: Tuple2, Args: []Type{Int, String}}, "a tuple"},
		{"a function", Function([]Type{Int}, Int), "a function"},
		{"a record", Record(RowEmpty{}), "a record"},
		{"a refined type", Refined{Name: "Port", Base: Int}, "a refined type"},
		{"a type variable", Var{Name: "a"}, "a type variable"},
		{"a row", RowVar{Name: "r"}, "a row"},
	}
	for _, k := range kinds {
		if got := kindName(k.typ); got != k.want {
			t.Errorf("kindName(%s) = %q, want %q", k.name, got, k.want)
		}
	}

	err := New().Unify(named("Nope"), Int)
	if got, want := err.Error(), "Nope and int do not unify: Nope is a named type and int is a built-in type"; got != want {
		t.Errorf("kind mismatch = %q, want %q", got, want)
	}
	err = New().Unify(Int, String)
	if got, want := err.Error(), "int and string do not unify"; got != want {
		t.Errorf("built-in mismatch = %q, want %q", got, want)
	}
}
