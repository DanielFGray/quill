package types

import "slices"

// The Host type: a function that a foreign call returned (design.md#foreign-host-type).
// It is a mark on Func, not a second constructor, because unmarked code treats a Host
// value as any function, and a mark that unification ignores keeps that true while
// the substitution carries it through let bindings, records, arrays and calls. A
// function inside a union case is not marked: a union case holds a value, and no
// foreign signature in the corpus returns one that holds a function.

// IsHost reports whether f is a function a foreign call returned.
func (f Func) IsHost() bool { return f.host }

// MarkHost returns t with every function type inside it marked Host. The checker
// applies it to the result type of a foreign signature, so the functions the host
// hands back are marked and the callbacks the signature takes are not.
func MarkHost(t Type) Type {
	switch node := t.(type) {
	case Func:
		out := node.Map(MarkHost)
		out.host = true
		return out
	case Apply:
		out := Apply{Con: node.Con, Args: slices.Clone(node.Args)}
		for i, arg := range node.Args {
			if !isEffectRequirementOrError(node, i) {
				out.Args[i] = MarkHost(arg)
			}
		}
		return out
	case RecordType:
		return Record(MarkHost(node.Row()))
	case RowExtend:
		out := Member(node.Label, MarkHost(node.Value()), MarkHost(node.Tail()))
		out.Variance = node.Variance
		return out
	}
	return t
}

// ContainsFunction reports whether a value of type t holds a function.
func ContainsFunction(t Type) bool {
	return anyFunction(t, func(Func) bool { return true })
}

// ContainsHost reports whether a value of type t holds a Host function.
func ContainsHost(t Type) bool {
	return anyFunction(t, func(f Func) bool { return f.host })
}

func anyFunction(t Type, match func(Func) bool) bool {
	if app, ok := t.(Apply); ok && sameCon(app.Con, Effect) {
		// An Effect is a description of work, not a function value, and its requirements
		// row holds the signatures of services it will use.
		return false
	}
	if f, ok := t.(Func); ok && match(f) {
		return true
	}
	for _, child := range typeChildren(t) {
		if anyFunction(child, match) {
			return true
		}
	}
	return false
}

// CarryHost returns declared with the Host mark of every position where actual has
// one. A binding's written type cannot say Host, so a body that returns a Host value
// would lose the mark at the annotation; the checker keeps the mark by carrying it
// from the body's type onto the type it records. The two types are unified already, so
// they agree in shape; a position they do not both have is left as declared.
func CarryHost(declared, actual Type) Type {
	switch d := declared.(type) {
	case Func:
		a, ok := actual.(Func)
		if !ok || len(a.parts) != len(d.parts) {
			return declared
		}
		out := d
		out.parts = make([]Type, len(d.parts))
		for i := range d.parts {
			out.parts[i] = CarryHost(d.parts[i], a.parts[i])
		}
		out.host = d.host || a.host
		return out
	case Apply:
		a, ok := actual.(Apply)
		if !ok || len(a.Args) != len(d.Args) {
			return declared
		}
		out := Apply{Con: d.Con, Args: make([]Type, len(d.Args))}
		for i := range d.Args {
			out.Args[i] = CarryHost(d.Args[i], a.Args[i])
		}
		return out
	case RecordType:
		a, ok := actual.(RecordType)
		if !ok {
			return declared
		}
		return Record(CarryHost(d.Row(), a.Row()))
	case RowExtend:
		value := d.Value()
		for row := actual; ; {
			member, ok := row.(RowExtend)
			if !ok {
				break
			}
			if member.Label == d.Label {
				value = CarryHost(value, member.Value())
				break
			}
			row = member.Tail()
		}
		out := Member(d.Label, value, CarryHost(d.Tail(), actualTail(actual, d.Label)))
		out.Variance = d.Variance
		return out
	}
	return declared
}

// actualTail is the row that remains after the member labelled label is taken out of
// actual, or actual itself when it has no such member in front.
func actualTail(actual Type, label string) Type {
	if member, ok := actual.(RowExtend); ok && member.Label == label {
		return member.Tail()
	}
	return actual
}

// isEffectRequirementOrError reports whether argument i of an Effect application is its
// requirements row R or its error row E. Their function types are signatures the
// effect needs or the errors it raises, not functions the host hands back.
func isEffectRequirementOrError(app Apply, i int) bool {
	return sameCon(app.Con, Effect) && i < 2
}
