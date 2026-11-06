package decider

import (
	"sort"
	"strconv"

	"quill/internal/syntax"
)

// linearForm is an int term as `constant + sum(coefficient * atom)`. An atom is
// a closure term that is not a sum, a difference, a negation or a product with a
// closed factor: a name, a call, a selection, a product of two atoms. The form is
// the one normal form every int sum reduces to, so `a + (a + 5)` and
// `(a + 5) + a` are the term `2 * a + 5` however they associate or commute
// (design.md#refinement-decider).
type linearForm struct {
	coefficients map[int]int64 // atom term index to its non-zero coefficient
	constant     int64
}

// linearize reduces an int sum, difference, negation or product with a closed
// factor to its linear form. It fails when a coefficient or the constant leaves
// ±(2^53 - 1): such a value is not an int under the int contract, so the
// expression stays whole. Reassociating is sound under that contract, which holds
// every int-typed term exact (design.md#numbers-and-conditions); a build run with
// -check-int tests each operation against the same range.
func (c *congruence) linearize(x syntax.Expr) (linearForm, bool) {
	switch n := x.(type) {
	case *syntax.Literal:
		if n.Kind == syntax.IntLit {
			if value, closed := ClosedValue(n); closed && inSafeRange(value) {
				return linearForm{constant: int64(value)}, true
			}
			return linearForm{}, false
		}
	case *syntax.Unary:
		if n.Operator == syntax.Minus {
			operand, ok := c.linearize(n.Operand)
			if !ok {
				return linearForm{}, false
			}
			return operand.scaled(-1)
		}
	case *syntax.Binary:
		switch n.Operator {
		case syntax.Plus, syntax.Minus:
			left, okLeft := c.linearize(n.Left)
			right, okRight := c.linearize(n.Right)
			if !okLeft || !okRight {
				return linearForm{}, false
			}
			if n.Operator == syntax.Minus {
				var ok bool
				if right, ok = right.scaled(-1); !ok {
					return linearForm{}, false
				}
			}
			return left.plus(right)
		case syntax.Star:
			left, okLeft := c.linearize(n.Left)
			right, okRight := c.linearize(n.Right)
			if okLeft && okRight {
				if len(left.coefficients) == 0 {
					return right.scaled(left.constant)
				}
				if len(right.coefficients) == 0 {
					return left.scaled(right.constant)
				}
			}
			// A product of two non-constant terms is one atom.
			return linearForm{coefficients: map[int]int64{c.binaryTerm(n): 1}}, true
		}
	}
	if value, closed := ClosedValue(x); closed && inSafeRange(value) {
		return linearForm{constant: int64(value)}, true
	}
	return linearForm{coefficients: map[int]int64{c.index(x): 1}}, true
}

func inSafeRange(v float64) bool {
	return v == float64(int64(v)) && v <= maxSafeInt && v >= -maxSafeInt
}

func safeInt(v int64) bool { return v <= maxSafeInt && v >= -maxSafeInt }

func (f linearForm) scaled(k int64) (linearForm, bool) {
	out := linearForm{coefficients: map[int]int64{}}
	if k == 0 {
		return out, true
	}
	if product, ok := mulSafe(f.constant, k); ok {
		out.constant = product
	} else {
		return linearForm{}, false
	}
	for atom, coefficient := range f.coefficients {
		product, ok := mulSafe(coefficient, k)
		if !ok {
			return linearForm{}, false
		}
		out.coefficients[atom] = product
	}
	return out, true
}

func mulSafe(a, b int64) (int64, bool) {
	if a == 0 || b == 0 {
		return 0, true
	}
	if !safeInt(a) || !safeInt(b) {
		return 0, false
	}
	product := a * b
	if product/b != a || !safeInt(product) {
		return 0, false
	}
	return product, true
}

func (f linearForm) plus(g linearForm) (linearForm, bool) {
	out := linearForm{coefficients: map[int]int64{}, constant: f.constant + g.constant}
	if !safeInt(out.constant) {
		return linearForm{}, false
	}
	for atom, coefficient := range f.coefficients {
		out.coefficients[atom] = coefficient
	}
	for atom, coefficient := range g.coefficients {
		sum := out.coefficients[atom] + coefficient
		if !safeInt(sum) {
			return linearForm{}, false
		}
		if sum == 0 {
			delete(out.coefficients, atom)
		} else {
			out.coefficients[atom] = sum
		}
	}
	return out, true
}

// linearTerm builds the closure term of a form in one fixed shape: the atoms
// with a positive coefficient in term order, then the negative ones subtracted,
// then the constant. The shape ends in `+ k` or `- k` for a closed k.
func (c *congruence) linearTerm(f linearForm) int {
	atoms := make([]int, 0, len(f.coefficients))
	for atom := range f.coefficients {
		atoms = append(atoms, atom)
	}
	sort.Ints(atoms)
	sort.SliceStable(atoms, func(i, j int) bool { return f.coefficients[atoms[i]] > 0 && f.coefficients[atoms[j]] < 0 })

	var sum *builtTerm
	for _, atom := range atoms {
		coefficient := f.coefficients[atom]
		magnitude := coefficient
		if magnitude < 0 {
			magnitude = -magnitude
		}
		term := c.scaledAtom(atom, magnitude)
		switch {
		case sum == nil && coefficient > 0:
			sum = &term
		case sum == nil:
			negated := c.negation(term)
			sum = &negated
		case coefficient > 0:
			next := c.binaryOver(syntax.Plus, *sum, term)
			sum = &next
		default:
			next := c.binaryOver(syntax.Minus, *sum, term)
			sum = &next
		}
	}
	if sum == nil {
		return c.constantTerm(f.constant).index
	}
	if f.constant == 0 {
		return sum.index
	}
	operator, magnitude := syntax.Plus, f.constant
	if magnitude < 0 {
		operator, magnitude = syntax.Minus, -magnitude
	}
	return c.binaryOver(operator, *sum, c.constantTerm(magnitude)).index
}

// substituteConstants replaces each atom whose class holds an int literal by
// that literal, so `m == 0` makes `m + n` the form of `n`. It fails when a
// product leaves ±(2^53 - 1).
func (c *congruence) substituteConstants(f linearForm) (linearForm, bool) {
	out := linearForm{coefficients: map[int]int64{}, constant: f.constant}
	for atom, coefficient := range f.coefficients {
		value, closed := c.classConstant(c.terms[atom].expr)
		if !closed || !inSafeRange(value) {
			out.coefficients[atom] = coefficient
			continue
		}
		product, ok := mulSafe(coefficient, int64(value))
		if !ok {
			return linearForm{}, false
		}
		out.constant += product
		if !safeInt(out.constant) {
			return linearForm{}, false
		}
	}
	return out, true
}

// builtTerm is a closure term with the syntax that introduced it, so a term built
// from parts keeps an expression to canonicalise back to.
type builtTerm struct {
	expr  syntax.Expr
	index int
}

func (c *congruence) constantTerm(k int64) builtTerm {
	if k < 0 {
		return c.negation(c.constantTerm(-k))
	}
	literal := &syntax.Literal{Kind: syntax.IntLit, Value: strconv.FormatInt(k, 10)}
	return builtTerm{literal, c.index(literal)}
}

func (c *congruence) scaledAtom(atom int, k int64) builtTerm {
	base := builtTerm{c.terms[atom].expr, atom}
	if k == 1 {
		return base
	}
	return c.binaryOver(syntax.Star, c.constantTerm(k), base)
}

func (c *congruence) negation(operand builtTerm) builtTerm {
	x := &syntax.Unary{Operator: syntax.Minus, Operand: operand.expr}
	return builtTerm{x, c.unaryOf(x, operand.index)}
}

func (c *congruence) binaryOver(operator syntax.Kind, left, right builtTerm) builtTerm {
	x := &syntax.Binary{Operator: operator, Left: left.expr, Right: right.expr}
	return builtTerm{x, c.binaryOf(x, left.index, right.index)}
}

// binaryTerm is the closure term of a binary node over its two operands' terms.
func (c *congruence) binaryTerm(n *syntax.Binary) int {
	return c.binaryOf(n, c.index(n.Left), c.index(n.Right))
}

// unaryOf and binaryOf are the one place a unary or binary term is keyed, so a
// node and a term built from a linear form share a class when their operands do.
func (c *congruence) unaryOf(x *syntax.Unary, operand int) int {
	key := "U" + strconv.Itoa(int(x.Operator)) + "#" + strconv.Itoa(operand)
	if i, ok := c.byKey[key]; ok {
		return i
	}
	i := c.newTerm(cterm{kind: ctUnary, key: key, op: x.Operator, args: []int{operand}, expr: x})
	c.byKey[key] = i
	return i
}

func (c *congruence) binaryOf(x *syntax.Binary, l, r int) int {
	key := "B" + strconv.Itoa(int(x.Operator)) + "#" + strconv.Itoa(l) + "#" + strconv.Itoa(r)
	if i, ok := c.byKey[key]; ok {
		return i
	}
	i := c.newTerm(cterm{kind: ctBinary, key: key, op: x.Operator, args: []int{l, r}, expr: x})
	c.byKey[key] = i
	return i
}
