package checker

import (
	"quill/internal/decider"
	"quill/internal/syntax"
	"quill/internal/types"
)

func (c *Checker) constructorTerms(expression syntax.Expr) syntax.Expr {
	switch n := expression.(type) {
	case *syntax.Binary:
		return &syntax.Binary{ExprInfo: n.ExprInfo, Operator: n.Operator, Left: c.constructorTerms(n.Left), Right: c.constructorTerms(n.Right), Identity: n.Identity}
	case *syntax.Unary:
		return &syntax.Unary{ExprInfo: n.ExprInfo, Operator: n.Operator, Operand: c.constructorTerms(n.Operand)}
	case *syntax.Construct:
		fields := make([]syntax.PayloadField, len(n.Fields))
		for i, field := range n.Fields {
			fields[i] = syntax.PayloadField{Span: field.Span, Name: field.Name, Value: c.constructorTerms(field.Value)}
		}
		return &syntax.Construct{ExprInfo: n.ExprInfo, Constructor: n.Constructor, Fields: fields}
	case *syntax.RecordExpr:
		fields := make([]syntax.PayloadField, len(n.Fields))
		for i, field := range n.Fields {
			fields[i] = syntax.PayloadField{Span: field.Span, Name: field.Name, Value: c.constructorTerms(field.Value)}
		}
		var base syntax.Expr
		if n.Base != nil {
			base = c.constructorTerms(n.Base)
		}
		var overlay syntax.Expr
		if n.Overlay != nil {
			overlay = c.constructorTerms(n.Overlay)
		}
		return &syntax.RecordExpr{ExprInfo: n.ExprInfo, Base: base, Overlay: overlay, Fields: fields}
	case *syntax.Array:
		// A spread array here comes from an array pattern fact. Keep that shape as
		// written; it describes a prefix and a rest binding, not an array literal.
		for _, element := range n.Elements {
			if element.Spread {
				return n
			}
		}
		elements := make([]syntax.ArrayElement, len(n.Elements))
		for i, element := range n.Elements {
			elements[i] = syntax.ArrayElement{Value: c.constructorTerms(element.Value)}
		}
		return &syntax.Array{ExprInfo: n.ExprInfo, Elements: elements}
	case *syntax.Tuple:
		elements := make([]syntax.Expr, len(n.Elements))
		for i, element := range n.Elements {
			elements[i] = c.constructorTerms(element)
		}
		return &syntax.Tuple{ExprInfo: n.ExprInfo, Elements: elements}
	case *syntax.Call:
		name, namedFunction := n.Function.(*syntax.Name)
		if namedFunction {
			if term, constructor := constructorValue(name, n.Arguments, c.constructors, c.bindings); constructor {
				term.ExprInfo = n.ExprInfo
				for i := range term.Fields {
					term.Fields[i].Value = c.constructorTerms(term.Fields[i].Value)
				}
				return term
			}
		}
		args := make([]syntax.Expr, len(n.Arguments))
		for i, argument := range n.Arguments {
			args[i] = c.constructorTerms(argument)
		}
		return c.copyCallType(n, &syntax.Call{ExprInfo: n.ExprInfo, Function: n.Function, Arguments: args})
	case *syntax.Select:
		return &syntax.Select{ExprInfo: n.ExprInfo, Value: c.constructorTerms(n.Value), Field: n.Field, Constructor: n.Constructor, Constraint: n.Constraint}
	case *syntax.Name:
		if term, constructor := constructorValue(n, nil, c.constructors, c.bindings); constructor {
			return term
		}
		return expression
	default:
		return expression
	}
}

// constructorValue gives constructor values one representation before declaration
// names are canonicalised. A bound name can shadow a constructor.
func constructorValue(name *syntax.Name, arguments []syntax.Expr, constructors map[string]constructor, bindings decider.Bindings) (*syntax.Construct, bool) {
	con, found := constructors[name.Text]
	if !found || bindings[name] != 0 || len(arguments) != len(con.order) {
		return nil, false
	}
	fields := make([]syntax.PayloadField, len(arguments))
	for i, argument := range arguments {
		fields[i] = syntax.PayloadField{Name: con.order[i], Value: argument}
	}
	return &syntax.Construct{ExprInfo: name.ExprInfo, Constructor: name, Fields: fields}, true
}

// typing gives the decider what syntax does not show: which calls are pure and
// which terms are ints or hold no float.
func (c *Checker) typing() decider.Typing {
	// The decider asks about the same node many times, and the answer reads the
	// type environment, so purity and kind are kept for the life of one entailment.
	pure := map[*syntax.Call]bool{}
	kinds := map[syntax.Expr]bindingKind{}
	kindOf := func(x syntax.Expr) bindingKind {
		kind, known := kinds[x]
		if !known {
			kind = c.termKind(x)
			kinds[x] = kind
		}
		return kind
	}
	return decider.Typing{
		Pure: func(call *syntax.Call) bool {
			answer, known := pure[call]
			if !known {
				answer = c.pureCall(call)
				pure[call] = answer
			}
			return answer
		},
		IsInt:   func(x syntax.Expr) bool { return kindOf(x)&kindInt != 0 },
		NoFloat: func(x syntax.Expr) bool { return kindOf(x)&kindNoFloat != 0 },
	}
}

// bindingKind says what the types show of a term: it is an int, or its type is
// neither a float scalar nor a bare type variable, so the emitted == is identity on
// it. A term of unknown type has neither, so rules that need either stay off for it.
type bindingKind uint8

const (
	kindInt bindingKind = 1 << iota
	kindNoFloat
)

// termKind reads the kind of a name, a field selection, a call or an array length from the checker's types.
func (c *Checker) termKind(x syntax.Expr) bindingKind {
	switch n := x.(type) {
	case *syntax.Name:
		if id := c.bindings[n]; id != 0 {
			return c.bindingKindOf(id)
		}
		if callee := c.calleeType(n); callee != nil {
			return c.typeKind(callee)
		}
	case *syntax.Select:
		// A selection is a term of its field's type, as a name is of its own
		// (design.md#refinement-decider).
		if field := c.selectedFieldType(n); field != nil {
			return c.typeKind(field)
		}
	case *syntax.Call:
		if c.isArrayLength(n) {
			return kindInt | kindNoFloat
		}
		if name, ok := n.Function.(*syntax.Name); ok && c.bindings[name] == 0 {
			if callee := c.calleeType(name); callee != nil {
				if function, ok := c.u.Resolve(callee).(types.Func); ok {
					return c.resultKind(function, n.Arguments)
				}
			}
			return 0
		}
		// A call through a parameter or a record field has no declaration; its
		// instantiated result type is the evidence.
		if result := c.callResultType(n); result != nil {
			return c.typeKind(result)
		}
	}
	return 0
}

// resultKind is the kind of a call's value. A result that is a bare type variable
// is the type of the arguments that share it, so the call has that argument's kind.
func (c *Checker) resultKind(function types.Func, arguments []syntax.Expr) bindingKind {
	result := c.u.Resolve(function.Result())
	if variable, ok := result.(types.Var); ok {
		for i, parameter := range function.Parameters() {
			if shared, same := c.u.Head(parameter).(types.Var); same && shared.Name == variable.Name && i < len(arguments) {
				return c.termKind(arguments[i])
			}
		}
		return 0
	}
	return c.typeKind(result)
}

// bindingKindOf is the kind of a binding id bound here, or of a fresh copy of
// such a binding made by an unfolding.
func (c *Checker) bindingKindOf(id int) bindingKind {
	if kind, cloned := c.clonedKinds[id]; cloned {
		return kind
	}
	if typ, ok := c.bindingTypes[id]; ok {
		return c.typeKind(typ)
	}
	return 0
}

func (c *Checker) typeKind(t types.Type) bindingKind {
	resolved := c.u.Resolve(t)
	// A refined int is an int at run time (design.md#refined-types-are-nominal), so
	// the decider reads arithmetic and comparisons over it as it reads them over an int.
	for {
		_, refinedBase, ok := types.NamedOuter(resolved)
		if !ok {
			break
		}
		resolved = c.u.Resolve(refinedBase)
	}
	if types.Equal(resolved, types.Int) {
		return kindInt | kindNoFloat
	}
	if c.equalsItself(resolved) {
		return kindNoFloat
	}
	return 0
}

// equalsItself reports whether a value of type t is equal to itself under the
// emitted ==. A float scalar is compared with ===, which is false for NaN. Any
// value of a declared type or an array, whatever its contents, is compared with
// DataEqual, which holds a NaN equal to itself. A bare type variable stays
// unknown: a fact over it is read at every instantiation, including a float
// scalar. An Effect and a function are not data. The kind keeps its historical
// name kindNoFloat.
func (c *Checker) equalsItself(t types.Type) bool {
	switch n := c.u.Head(t).(type) {
	case types.Primitive:
		return !types.Equal(n, types.Float)
	case types.Slotted:
		if _, refinedBase, ok := types.NamedOuter(n); ok {
			return c.equalsItself(refinedBase)
		}
	case types.Apply:
		return constructorID(n.Con) != constructorID(types.Effect)
	}
	return false
}
