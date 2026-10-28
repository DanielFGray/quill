package types

import "strconv"

type kindTag uint8

const (
	kindMeta kindTag = iota
	kindStar
	kindRow
	kindArrow
)

// kindTerm is a first-order kind expression. A meta is identified by a solver
// slot; arrows are immutable, so unification changes only slot bindings.
type kindTerm struct {
	tag      kindTag
	id       int
	from, to *kindTerm
}

type kindSlot struct{ binding *kindTerm }

type kindSolver struct {
	next   int
	slots  map[int]*kindSlot
	names  map[string]*kindTerm
	record func(func())
	fail   func(string) error
}

func newKindSolver(record func(func()), fail func(string) error) kindSolver {
	return kindSolver{slots: map[int]*kindSlot{}, names: map[string]*kindTerm{}, record: record, fail: fail}
}

func starKind() *kindTerm                    { return &kindTerm{tag: kindStar} }
func rowKind() *kindTerm                     { return &kindTerm{tag: kindRow} }
func arrowKind(from, to *kindTerm) *kindTerm { return &kindTerm{tag: kindArrow, from: from, to: to} }

func (s *kindSolver) fresh() *kindTerm {
	s.next++
	id := s.next
	s.slots[id] = &kindSlot{}
	s.record(func() { delete(s.slots, id) })
	return &kindTerm{tag: kindMeta, id: id}
}

func (s *kindSolver) variable(name string) *kindTerm {
	if k, ok := s.names[name]; ok {
		return k
	}
	k := s.fresh()
	s.names[name] = k
	s.record(func() { delete(s.names, name) })
	return k
}

func (s *kindSolver) prune(k *kindTerm) *kindTerm {
	if k == nil || k.tag != kindMeta {
		return k
	}
	if slot := s.slots[k.id]; slot != nil && slot.binding != nil {
		r := s.prune(slot.binding)
		if r != slot.binding {
			was := slot.binding
			s.record(func() { slot.binding = was })
			slot.binding = r
		}
		return r
	}
	return k
}

func (s *kindSolver) unify(a, b *kindTerm) error {
	a, b = s.prune(a), s.prune(b)
	if a == b {
		return nil
	}
	if a.tag == kindMeta {
		return s.bind(a, b)
	}
	if b.tag == kindMeta {
		return s.bind(b, a)
	}
	if a.tag != b.tag {
		return s.fail("kind mismatch: found " + s.show(a) + ", expected " + s.show(b))
	}
	if a.tag == kindArrow {
		if err := s.unify(a.from, b.from); err != nil {
			return err
		}
		return s.unify(a.to, b.to)
	}
	return nil
}

func (s *kindSolver) bind(meta, value *kindTerm) error {
	if s.occurs(meta.id, value) {
		return s.fail("kind mismatch: infinite kind")
	}
	slot := s.slots[meta.id]
	was := slot.binding
	s.record(func() { slot.binding = was })
	slot.binding = value
	return nil
}

func (s *kindSolver) defaultStar(k *kindTerm) error {
	if s.prune(k).tag == kindMeta {
		return s.unify(k, starKind())
	}
	return nil
}

func (s *kindSolver) occurs(id int, k *kindTerm) bool {
	k = s.prune(k)
	if k == nil {
		return false
	}
	if k.tag == kindMeta {
		return k.id == id
	}
	return k.tag == kindArrow && (s.occurs(id, k.from) || s.occurs(id, k.to))
}

func (s *kindSolver) show(k *kindTerm) string {
	k = s.prune(k)
	if k == nil {
		return "?"
	}
	switch k.tag {
	case kindStar:
		return "*"
	case kindRow:
		return "Row"
	case kindMeta:
		return "k" + strconv.Itoa(k.id)
	case kindArrow:
		return "(" + s.show(k.from) + " -> " + s.show(k.to) + ")"
	default:
		return "?"
	}
}

func (u *Unifier) typeKind(t Type) (*kindTerm, error) {
	return u.typeKindSeen(t, map[any]*kindTerm{})
}

// KindOf reports the kind inferred for a type expression. It shares the
// unifier's kind variables so comparisons across protocol declarations and
// implementation heads use the same constraints.
func (u *Unifier) KindOf(t Type) (string, error) {
	if err := u.register(t, map[any]uint8{}); err != nil {
		return "", err
	}
	kind, err := u.typeKind(t)
	if err != nil {
		return "", err
	}
	return u.kinds.show(kind), nil
}

// KindOfVariable reports the inferred kind of a type variable, including a
// higher-kinded protocol parameter.
func (u *Unifier) KindOfVariable(variable Var) string {
	return u.kinds.show(u.kinds.variable(variable.Name))
}

func (u *Unifier) typeKindSeen(t Type, seen map[any]*kindTerm) (*kindTerm, error) {
	key := nodeKey(t)
	if key != nil {
		if k, ok := seen[key]; ok {
			return k, nil
		}
	}
	var result *kindTerm
	var err error
	switch t := t.(type) {
	case Primitive:
		result = starKind()
	case Var:
		if _, ok := u.lookup(t.Name, false, t.Level, nil); !ok {
			return nil, u.mismatch("kind mismatch: found Row, expected * for type variable " + t.Name)
		}
		result = u.kinds.variable(t.Name)
	case RowVar, RowEmpty:
		result = rowKind()
	case RowExtend:
		result, err = u.rowKindSeen(t.Value(), t.Tail(), seen)
	case RowCase:
		result, err = u.rowKindSeen(t.Value(), t.Tail(), seen)
	case RecordType:
		result, err = u.rowWrapperKind(t.Row(), seen)
	case UnionType:
		result, err = u.rowWrapperKind(t.Row(), seen)
	case Refined:
		base, e := u.typeKindSeen(t.Base, seen)
		if e == nil {
			e = u.kinds.unify(base, starKind())
		}
		err = e
		result = starKind()
	case Inline:
		base, e := u.typeKindSeen(t.Base, seen)
		if e == nil {
			e = u.kinds.unify(base, starKind())
		}
		err = e
		result = starKind()
	case Func:
		for _, part := range t.parts {
			var k *kindTerm
			k, err = u.typeKindSeen(part, seen)
			if err != nil {
				return nil, err
			}
			if err = u.kinds.unify(k, starKind()); err != nil {
				return nil, err
			}
		}
		result = starKind()
	case Apply:
		current := constructorKind(t.Con, 0)
		for i, arg := range t.Args {
			got, err := u.typeKindSeen(arg, seen)
			if err != nil {
				return nil, err
			}
			if i < len(t.Con.Params) {
				want := starKind()
				if t.Con.Params[i].Row {
					want = rowKind()
				}
				if err = u.kinds.unify(got, want); err != nil {
					return nil, err
				}
				current = constructorKind(t.Con, i+1)
				continue
			}
			result := u.kinds.fresh()
			if err = u.kinds.unify(current, arrowKind(got, result)); err != nil {
				return nil, err
			}
			current = result
		}
		result = current
	case ApplyVar:
		if _, ok := u.lookup(t.Head.Name, false, t.Head.Level, nil); !ok {
			expected := "k"
			for range t.Args {
				expected = "(k -> " + expected + ")"
			}
			return nil, u.mismatch("kind mismatch: found Row, expected " + expected + " for type constructor variable " + t.Head.Name)
		}
		head, err := u.typeKindSeen(t.Head, seen)
		if err != nil {
			return nil, err
		}
		for _, arg := range t.Args {
			argKind, err := u.typeKindSeen(arg, seen)
			if err != nil {
				return nil, err
			}
			result := u.kinds.fresh()
			if err = u.kinds.unify(head, arrowKind(argKind, result)); err != nil {
				return nil, err
			}
			head = result
		}
		result = head
	default:
		return nil, u.mismatch("kind mismatch: incomplete type has no kind")
	}
	if err != nil {
		return nil, err
	}
	if key != nil {
		seen[key] = result
	}
	return result, nil
}

func (u *Unifier) rowKindSeen(value, tail Type, seen map[any]*kindTerm) (*kindTerm, error) {
	v, err := u.typeKindSeen(value, seen)
	if err != nil {
		return nil, err
	}
	if err = u.kinds.unify(v, starKind()); err != nil {
		return nil, err
	}
	t, err := u.typeKindSeen(tail, seen)
	if err != nil {
		return nil, err
	}
	if err = u.kinds.unify(t, rowKind()); err != nil {
		return nil, err
	}
	return rowKind(), nil
}

func constructorKind(con Con, applied int) *kindTerm {
	k := starKind()
	for i := len(con.Params) - 1; i >= applied; i-- {
		arg := starKind()
		if con.Params[i].Row {
			arg = rowKind()
		}
		k = arrowKind(arg, k)
	}
	return k
}

// checkKinds infers every kind in t. Inferred bindings participate in the same
// undo trail as type substitutions.
func (u *Unifier) checkKinds(t Type) error {
	mark := len(u.trail)
	u.outer, u.outerRight = t, nil
	if err := u.register(t, map[any]uint8{}); err != nil {
		u.rewind(mark)
		return err
	}
	_, err := u.typeKind(t)
	if err != nil {
		u.rewind(mark)
		return err
	}
	return nil
}

// DefaultKinds closes unconstrained kinds reachable from a generalized type.
// An unknown kind defaults to the ordinary value kind, as in Jones-style HM
// kind inference; row variables keep their explicit Row kind.
func (u *Unifier) DefaultKinds(t Type) error {
	if err := u.checkKinds(t); err != nil {
		return err
	}
	rootKind, err := u.typeKind(t)
	if err != nil {
		return err
	}
	if err := u.kinds.defaultStar(rootKind); err != nil {
		return err
	}
	seenNodes, seenVars := map[any]bool{}, map[string]bool{}
	var walk func(Type) error
	walk = func(t Type) error {
		if key := nodeKey(t); key != nil {
			if seenNodes[key] {
				return nil
			}
			seenNodes[key] = true
		}
		switch t := t.(type) {
		case Var:
			if !seenVars[t.Name] {
				seenVars[t.Name] = true
				return u.kinds.defaultStar(u.kinds.variable(t.Name))
			}
		case ApplyVar:
			for _, a := range t.Args {
				if err := walk(a); err != nil {
					return err
				}
			}
		case Apply:
			for _, a := range t.Args {
				if err := walk(a); err != nil {
					return err
				}
			}
		case Func:
			for _, part := range t.parts {
				if err := walk(part); err != nil {
					return err
				}
			}
		case RecordType:
			return walk(t.Row())
		case UnionType:
			return walk(t.Row())
		case Refined:
			return walk(t.Base)
		case Inline:
			return walk(t.Base)
		case RowExtend:
			if err := walk(t.Value()); err != nil {
				return err
			}
			return walk(t.Tail())
		case RowCase:
			if err := walk(t.Value()); err != nil {
				return err
			}
			return walk(t.Tail())
		}
		return nil
	}
	return walk(t)
}

// rowWrapperKind is the kind of a record or a union: its row has row kind, and
// the type itself has kind *.
func (u *Unifier) rowWrapperKind(row Type, seen map[any]*kindTerm) (*kindTerm, error) {
	got, err := u.typeKindSeen(row, seen)
	if err == nil {
		err = u.kinds.unify(got, rowKind())
	}
	return starKind(), err
}
