package typelevel

import (
	"fmt"

	"quill/internal/types"
)

// Fuel is a structural measure taken from the quoted type before evaluation,
// not an artificial step budget. Burn records each decrement so a test can
// prove the measure was actually checked.
//
// For Peano arithmetic and predicates the measure is the left numeral's depth
// (plus, for Eq/Lt, the right numeral's depth): each successor case burns one.
// For a recursive walk the measure is the number of distinct Apply nodes in the
// type graph: each first visit burns one, a revisit stops that branch.
type Fuel struct {
	Left   int
	Start  int
	Burns  int
	Reason string
}

// Burn spends one unit. It panics if nothing remains: running out means the
// fuel measure was wrong for the input, not that the proposition is false.
func (f *Fuel) Burn() {
	if f.Left <= 0 {
		panic(fmt.Sprintf("typelevel: fuel exhausted (%s); measure was wrong, not a false answer", f.Reason))
	}
	f.Left--
	f.Burns++
}

// Burned reports how many units were spent.
func (f Fuel) Burned() int { return f.Start - f.Left }

// peanoDepth is the structural fuel of a Peano numeral: Z contributes 0, each
// S contributes 1, and Add<a,b> contributes depth(a)+depth(b). Anything else is
// not a numeral and contributes 0 so a later type error surfaces.
func peanoDepth(t types.Type) int {
	app, ok := t.(types.Apply)
	if !ok {
		return 0
	}
	switch app.Con.Name {
	case "Z":
		return 0
	case "S":
		if len(app.Args) != 1 {
			return 0
		}
		return 1 + peanoDepth(app.Args[0])
	case "Add":
		if len(app.Args) != 2 {
			return 0
		}
		return peanoDepth(app.Args[0]) + peanoDepth(app.Args[1])
	default:
		return 0
	}
}

// EvalNat reduces a quoted Peano expression to an integer. Fuel starts at the
// expression's peanoDepth and burns once per successor consumed.
func EvalNat(t types.Type) (int, Fuel, error) {
	fuel := Fuel{Left: peanoDepth(t), Start: peanoDepth(t), Reason: "peano depth of expression"}
	n, err := evalNat(t, &fuel)
	return n, fuel, err
}

func evalNat(t types.Type, fuel *Fuel) (int, error) {
	app, ok := t.(types.Apply)
	if !ok {
		return 0, fmt.Errorf("eval nat: not an Apply: %s", types.Print(t))
	}
	switch app.Con.Name {
	case "Z":
		if len(app.Args) != 0 {
			return 0, fmt.Errorf("eval nat: Z takes no arguments")
		}
		return 0, nil
	case "S":
		if len(app.Args) != 1 {
			return 0, fmt.Errorf("eval nat: S takes one argument")
		}
		fuel.Burn()
		n, err := evalNat(app.Args[0], fuel)
		if err != nil {
			return 0, err
		}
		return n + 1, nil
	case "Add":
		if len(app.Args) != 2 {
			return 0, fmt.Errorf("eval nat: Add takes two arguments")
		}
		a, err := evalNat(app.Args[0], fuel)
		if err != nil {
			return 0, err
		}
		b, err := evalNat(app.Args[1], fuel)
		if err != nil {
			return 0, err
		}
		return a + b, nil
	default:
		return 0, fmt.Errorf("eval nat: unknown constructor %q", app.Con.Name)
	}
}

// EvalBool reduces a quoted predicate to a boolean. Fuel starts at the sum of
// the two numerals' depths: each matched successor pair burns one on each side,
// and a Z/S mismatch returns false without further recursion.
func EvalBool(t types.Type) (bool, Fuel, error) {
	app, ok := t.(types.Apply)
	if !ok {
		return false, Fuel{}, fmt.Errorf("eval bool: not an Apply: %s", types.Print(t))
	}
	if len(app.Args) != 2 {
		return false, Fuel{}, fmt.Errorf("eval bool: %s takes two arguments", app.Con.Name)
	}
	start := peanoDepth(app.Args[0]) + peanoDepth(app.Args[1])
	fuel := Fuel{Left: start, Start: start, Reason: "sum of peano depths of both sides"}
	var (
		v   bool
		err error
	)
	switch app.Con.Name {
	case "Eq":
		v, err = evalEq(app.Args[0], app.Args[1], &fuel)
	case "Lt":
		v, err = evalLt(app.Args[0], app.Args[1], &fuel)
	default:
		return false, fuel, fmt.Errorf("eval bool: unknown constructor %q", app.Con.Name)
	}
	return v, fuel, err
}

func evalEq(a, b types.Type, fuel *Fuel) (bool, error) {
	aa, ok := a.(types.Apply)
	if !ok {
		return false, fmt.Errorf("eval Eq: left not an Apply: %s", types.Print(a))
	}
	bb, ok := b.(types.Apply)
	if !ok {
		return false, fmt.Errorf("eval Eq: right not an Apply: %s", types.Print(b))
	}
	switch {
	case aa.Con.Name == "Z" && bb.Con.Name == "Z":
		return true, nil
	case aa.Con.Name == "S" && bb.Con.Name == "S":
		if len(aa.Args) != 1 || len(bb.Args) != 1 {
			return false, fmt.Errorf("eval Eq: S takes one argument")
		}
		fuel.Burn() // left S
		fuel.Burn() // right S
		return evalEq(aa.Args[0], bb.Args[0], fuel)
	case aa.Con.Name == "Z" && bb.Con.Name == "S":
		return false, nil
	case aa.Con.Name == "S" && bb.Con.Name == "Z":
		return false, nil
	default:
		// Allow Eq of Add forms by reducing first.
		if aa.Con.Name == "Add" || bb.Con.Name == "Add" {
			left, err := evalNat(a, fuel)
			if err != nil {
				return false, err
			}
			right, err := evalNat(b, fuel)
			if err != nil {
				return false, err
			}
			return left == right, nil
		}
		return false, fmt.Errorf("eval Eq: not Peano numerals: %s, %s", types.Print(a), types.Print(b))
	}
}

func evalLt(a, b types.Type, fuel *Fuel) (bool, error) {
	aa, ok := a.(types.Apply)
	if !ok {
		return false, fmt.Errorf("eval Lt: left not an Apply: %s", types.Print(a))
	}
	bb, ok := b.(types.Apply)
	if !ok {
		return false, fmt.Errorf("eval Lt: right not an Apply: %s", types.Print(b))
	}
	switch {
	case aa.Con.Name == "Z" && bb.Con.Name == "S":
		return true, nil
	case aa.Con.Name == "Z" && bb.Con.Name == "Z":
		return false, nil
	case aa.Con.Name == "S" && bb.Con.Name == "Z":
		return false, nil
	case aa.Con.Name == "S" && bb.Con.Name == "S":
		if len(aa.Args) != 1 || len(bb.Args) != 1 {
			return false, fmt.Errorf("eval Lt: S takes one argument")
		}
		fuel.Burn()
		fuel.Burn()
		return evalLt(aa.Args[0], bb.Args[0], fuel)
	default:
		return false, fmt.Errorf("eval Lt: not Peano numerals: %s, %s", types.Print(a), types.Print(b))
	}
}

// WalkOutcome is the result of a recursive walk over a quoted type.
type WalkOutcome struct {
	Labels []string
	Fuel   Fuel
	Nodes  int // distinct Apply nodes visited
}

// Walk traverses a quoted type, recording row labels it finds. Cycles are
// detected by Apply-argument-slice identity (the same identity internal/types
// uses for Apply nodes). Fuel starts at the count of distinct Apply nodes and
// burns once per first visit; a revisit ends that branch without burning.
func Walk(t types.Type) WalkOutcome {
	nodes := countApplyNodes(t, map[any]bool{})
	fuel := Fuel{Left: nodes, Start: nodes, Reason: "distinct Apply nodes in type graph"}
	out := WalkOutcome{}
	walk(t, map[any]bool{}, &out, &fuel)
	out.Fuel = fuel
	out.Nodes = fuel.Burns
	return out
}

func walk(t types.Type, seen map[any]bool, out *WalkOutcome, fuel *Fuel) {
	if t == nil {
		return
	}
	switch t := t.(type) {
	case types.Apply:
		id := applyID(t)
		if id != nil && seen[id] {
			return
		}
		if id != nil {
			seen[id] = true
			fuel.Burn()
		}
		for _, arg := range t.Args {
			walk(arg, seen, out, fuel)
		}
	case types.RowExtend:
		out.Labels = append(out.Labels, t.Label)
		walk(t.Value(), seen, out, fuel)
		walk(t.Tail(), seen, out, fuel)
	case types.RowCase:
		out.Labels = append(out.Labels, t.Label)
		walk(t.Value(), seen, out, fuel)
		walk(t.Tail(), seen, out, fuel)
	case types.Func:
		for _, parameter := range t.Parameters() {
			walk(parameter, seen, out, fuel)
		}
		walk(t.Result(), seen, out, fuel)
	case types.Primitive, types.Var, types.RowVar, types.RowEmpty:
		return
	}
}

// applyID mirrors internal/types.nodeKey for Apply: the address of the Args
// backing store is the node's identity. Nullary applications have no children
// to revisit, so they contribute no cycle identity.
func applyID(t types.Apply) any {
	if len(t.Args) == 0 {
		return nil
	}
	return &t.Args[0]
}

func countApplyNodes(t types.Type, seen map[any]bool) int {
	if t == nil {
		return 0
	}
	switch t := t.(type) {
	case types.Apply:
		id := applyID(t)
		if id != nil && seen[id] {
			return 0
		}
		n := 0
		if id != nil {
			seen[id] = true
			n = 1
		}
		for _, arg := range t.Args {
			n += countApplyNodes(arg, seen)
		}
		return n
	case types.RowExtend:
		return countApplyNodes(t.Value(), seen) + countApplyNodes(t.Tail(), seen)
	case types.RowCase:
		return countApplyNodes(t.Value(), seen) + countApplyNodes(t.Tail(), seen)
	case types.Func:
		n := countApplyNodes(t.Result(), seen)
		for _, parameter := range t.Parameters() {
			n += countApplyNodes(parameter, seen)
		}
		return n
	default:
		return 0
	}
}
