package checker

import (
	"slices"

	"quill/internal/syntax"
	"quill/internal/types"
)

const coreModule = "<core>"

var (
	coreOK     = DeclarationID{Module: coreModule, Name: "ok"}
	coreErr    = DeclarationID{Module: coreModule, Name: "err"}
	coreProof  = DeclarationID{Module: coreModule, Name: "proof"}
	coreExpect = DeclarationID{Module: coreModule, Name: "expect"}

	// The entry forms (design.md#effect-members).
	coreSync       = DeclarationID{Module: coreModule, Name: "sync"}
	coreTrySync    = DeclarationID{Module: coreModule, Name: "trySync"}
	corePromise    = DeclarationID{Module: coreModule, Name: "promise"}
	coreTryPromise = DeclarationID{Module: coreModule, Name: "tryPromise"}
)

var (
	CoreArrayDeclarationID = DeclarationID{Module: coreModule, Name: "Array"}
	CoreMapDeclarationID   = DeclarationID{Module: coreModule, Name: "Map"}
	CoreRefDeclarationID   = DeclarationID{Module: coreModule, Name: "Ref"}
	CoreSeqDeclarationID   = DeclarationID{Module: coreModule, Name: "Seq"}
	// The String and Int namespaces hold kernels the emitter writes as the
	// JavaScript they name (design.md#core-kernels), so emission asks for them by
	// the identity their declaration gives rather than by their spelling.
	CoreStringDeclarationID = DeclarationID{Module: coreModule, Name: "String"}
	CoreIntDeclarationID    = DeclarationID{Module: coreModule, Name: "Int"}
	CoreFloatDeclarationID  = DeclarationID{Module: coreModule, Name: "Float"}
	CoreOrdDeclarationID    = DeclarationID{Module: coreModule, Name: "Ord"}
	CoreGatherDeclarationID = DeclarationID{Module: coreModule, Name: "Gather"}
	// Distinct is the compiler-owned predicate every value union implies: its cases
	// can be told apart at run time (design.md#value-unions). No source declares it.
	CoreDistinctDeclarationID = DeclarationID{Module: coreModule, Name: "Distinct"}
	CoreAddDeclarationID      = DeclarationID{Module: coreModule, Name: "Add"}
	CoreSubDeclarationID      = DeclarationID{Module: coreModule, Name: "Sub"}
	CoreMulDeclarationID      = DeclarationID{Module: coreModule, Name: "Mul"}
	CoreDivDeclarationID      = DeclarationID{Module: coreModule, Name: "Div"}
	CoreRemDeclarationID      = DeclarationID{Module: coreModule, Name: "Rem"}
	CoreNegDeclarationID      = DeclarationID{Module: coreModule, Name: "Neg"}
	CoreAppendDeclarationID   = DeclarationID{Module: coreModule, Name: "Append"}
	CoreTrueDeclarationID     = DeclarationID{Module: coreModule, Name: "true"}
	CoreFalseDeclarationID    = DeclarationID{Module: coreModule, Name: "false"}
	PreludeOptionDeclID       = DeclarationID{Module: syntax.PreludePath, Name: "Option"}
	PreludeEncodeDeclID       = DeclarationID{Module: syntax.PreludePath, Name: "Encode"}
	PreludeDecodeDeclID       = DeclarationID{Module: syntax.PreludePath, Name: "Decode"}
)

// isOrdPrimitive reports the types whose comparisons emit the plain JavaScript
// operator with no Ord dictionary (design.md#ord).
func isOrdPrimitive(t types.Type) bool {
	return types.Equal(t, types.Int) || types.Equal(t, types.Float) || types.Equal(t, types.String)
}

func isAppendPrimitive(t types.Type) bool {
	if types.Equal(t, types.String) {
		return true
	}
	applied, ok := t.(types.Apply)
	return ok && applied.Con.Name == types.Array.Name && applied.Con.Module == types.Array.Module
}

// arithmeticProtocol names the core protocol an arithmetic operator resolves
// through (design.md#operator-protocols).
func arithmeticProtocol(op syntax.Kind) DeclarationID {
	switch op {
	case syntax.Plus:
		return CoreAddDeclarationID
	case syntax.Minus:
		return CoreSubDeclarationID
	case syntax.Star:
		return CoreMulDeclarationID
	case syntax.Slash:
		return CoreDivDeclarationID
	case syntax.Percent:
		return CoreRemDeclarationID
	}
	return DeclarationID{}
}

// operatorPredicate is the constraint a use of an operator adds for one type.
func operatorPredicate(protocol DeclarationID, argument types.Type) types.Predicate {
	return types.Predicate{Module: protocol.Module, Protocol: protocol.Name, Args: []types.Type{argument}}
}

// seqType builds the Seq type over one element type. Seq is a builtin type
// constructor, one parameter, like Ref and Map.
func (c *Checker) seqType(element types.Type) types.Type {
	return types.Apply{Con: c.namedConstructor("Seq"), Args: []types.Type{element}}
}
func (c *Checker) installPreludeBuiltins() {
	for _, name := range []string{"Ref", "Map", "bytes", "true", "false", "Tuple2", "Tuple3", types.Layer.Name} {
		id := DeclarationID{Module: coreModule, Name: name}
		c.scope.bind(name, id)
	}
	c.typeParams[DeclarationID{Module: coreModule, Name: "bytes"}] = nil
	c.typeParams[DeclarationID{Module: coreModule, Name: "Tuple2"}] = types.Tuple2.Params
	c.typeParams[DeclarationID{Module: coreModule, Name: "Tuple3"}] = types.Tuple3.Params
	c.typeParams[DeclarationID{Module: coreModule, Name: types.Layer.Name}] = types.Layer.Params
	for _, name := range []string{"ok", "err", "acquireRelease", "expect"} {
		c.shadowableCore[DeclarationID{Module: coreModule, Name: name}] = true
	}
	refParameter := types.Param{}
	c.typeParams[c.scope.id("Ref")] = []types.Param{refParameter}
	refType := func(value types.Type) types.Type {
		return types.Apply{Con: c.namedConstructor("Ref"), Args: []types.Type{value}}
	}
	cell := c.freshType()
	cellRef := refType(cell)
	c.define("Ref").typ = types.Record(types.Row(
		types.Entry{Label: "new", Type: types.Function([]types.Type{cell}, cellRef)},
		types.Entry{Label: "get", Type: types.Function([]types.Type{cellRef}, cell)},
		types.Entry{Label: "set", Type: types.Function([]types.Type{cellRef, cell}, types.Unit)},
		types.Entry{Label: "eq", Type: types.Function([]types.Type{cellRef, cellRef}, types.Bool)},
	))
	keyParameter, valueParameter := types.Param{}, types.Param{}
	c.typeParams[c.scope.id("Map")] = []types.Param{keyParameter, valueParameter}
	key, value := c.freshType(), c.freshType()
	table := types.Apply{Con: c.namedConstructor("Map"), Args: []types.Type{key, value}}
	c.define("Map").typ = types.Record(types.Row(
		types.Entry{Label: "new", Type: types.Function([]types.Type{types.Unit}, table)},
		types.Entry{Label: "has", Type: types.Function([]types.Type{table, key}, types.Bool)},
		types.Entry{Label: "get", Type: types.Function([]types.Type{table, key, value}, value)},
		types.Entry{Label: "set", Type: types.Function([]types.Type{table, key, value}, types.Unit)},
		types.Entry{Label: "remove", Type: types.Function([]types.Type{table, key}, types.Bool)},
		types.Entry{Label: "values", Type: types.Function([]types.Type{table}, types.ArrayOf(value))},
		types.Entry{Label: "keys", Type: types.Function([]types.Type{table}, types.ArrayOf(key))},
		types.Entry{Label: "entries", Type: types.Function([]types.Type{table}, types.ArrayOf(types.TupleOf(key, value)))},
	))
	// Array is immutable, so its operations do not need a mutable-value restriction.
	arrayElement, mapped := c.freshType(), c.freshType()
	array := types.ArrayOf(arrayElement)
	partner := c.freshType()
	// The core declares Array after this runs, so its object is reached by identity.
	c.objectFor(CoreArrayDeclarationID).typ = types.Record(types.Row(
		types.Entry{Label: "sort", Type: types.Function([]types.Type{array, types.Function([]types.Type{arrayElement, arrayElement}, types.Int)}, array)},
		types.Entry{Label: "zip", Type: types.Function([]types.Type{array, types.ArrayOf(partner)}, types.ArrayOf(types.TupleOf(arrayElement, partner)))},
		types.Entry{Label: "map", Type: types.Function([]types.Type{array, types.Function([]types.Type{arrayElement}, mapped)}, types.ArrayOf(mapped))},
	))
	c.typeParams[CoreSeqDeclarationID] = syntax.CoreTypeParams("Seq")
	c.typeParams[CoreArrayDeclarationID] = types.Array.Params
	// true and false are parser keywords, so foreign declarations cannot name them.
	for _, name := range []string{"true", "false"} {
		c.define(name).typ = types.Bool
	}
}

// installPreludeOption binds the operations whose types name the prelude's
// Option: the Option namespace, Array.get, Array.head, Array.find, String.head, Int.parse,
// Int.fromFloat and Float.parse. The
// checker calls it only when the file binds the name Option to the prelude's
// declaration, so a file without that import has neither.
func (c *Checker) installPreludeOption() {
	// getOrElse, map and andThen are the operations the engine's null sites ask for;
	// isSome and isNone test the tag.
	absent, present := c.freshType(), c.freshType()
	optionCon := types.Con{Module: PreludeOptionDeclID.Module, Name: PreludeOptionDeclID.Name, Params: []types.Param{{Name: "a"}}}
	optionA := types.Apply{Con: optionCon, Args: []types.Type{absent}}
	optionB := types.Apply{Con: optionCon, Args: []types.Type{present}}
	// orFail turns a None into the failure it is given. The failure is a value union
	// over a fresh row, so its case is the error's own tag (design.md#value-unions).
	failures, _ := c.u.Union(c.freshRow())
	c.define("Option").typ = types.Record(types.Row(
		types.Entry{Label: "orFail", Type: types.Function([]types.Type{optionA, failures}, types.EffectOf(types.Record(c.freshRow()), failures.Row(), absent))},
		types.Entry{Label: "getOrElse", Type: types.Function([]types.Type{optionA, absent}, absent)},
		types.Entry{Label: "map", Type: types.Function([]types.Type{optionA, types.Function([]types.Type{absent}, present)}, optionB)},
		types.Entry{Label: "andThen", Type: types.Function([]types.Type{optionA, types.Function([]types.Type{absent}, optionB)}, optionB)},
		types.Entry{Label: "isSome", Type: types.Function([]types.Type{optionA}, types.Bool)},
		types.Entry{Label: "isNone", Type: types.Function([]types.Type{optionA}, types.Bool)},
	))
	arrayElement := c.freshType()
	option := types.Apply{Con: optionCon, Args: []types.Type{arrayElement}}
	get := types.Record(types.Row(
		types.Entry{Label: "get", Type: types.Function([]types.Type{types.ArrayOf(arrayElement), types.Int}, option)},
		types.Entry{Label: "head", Type: types.Function([]types.Type{types.ArrayOf(arrayElement)}, option)},
		types.Entry{Label: "find", Type: types.Function([]types.Type{types.ArrayOf(arrayElement), types.Function([]types.Type{arrayElement}, types.Bool)}, option)},
	))
	// bindCore has already written Array's scheme, which field lookup reads, so
	// the record is updated in both places.
	arrayObject := c.define(types.Array.Name)
	merged := mergeCoreRecords(arrayObject.typ, get)
	arrayObject.typ = merged
	arrayObject.scheme = &types.Qualified{Type: merged}

	// String.head, Int.parse, Int.fromFloat and Float.parse name Option, which the core cannot, so their
	// types are merged into the core namespaces the way get is merged into Array.
	// The emitter writes each call inline through the same kernel path the other
	// String and Int members use (design.md#core-kernels).
	head := types.Record(types.Row(
		types.Entry{Label: "head", Type: types.Function([]types.Type{types.String}, types.Apply{Con: optionCon, Args: []types.Type{types.String}})},
	))
	optionOf := func(t types.Type) types.Type { return types.Apply{Con: optionCon, Args: []types.Type{t}} }
	parseInt := types.Record(types.Row(
		types.Entry{Label: "parse", Type: types.Function([]types.Type{types.String}, optionOf(types.Int))},
		types.Entry{Label: "fromFloat", Type: types.Function([]types.Type{types.Float}, optionOf(types.Int))},
	))
	parseFloat := types.Record(types.Row(
		types.Entry{Label: "parse", Type: types.Function([]types.Type{types.String}, optionOf(types.Float))},
	))
	for _, ns := range []struct {
		name  string
		extra types.RecordType
	}{
		{"String", head}, {"Int", parseInt}, {"Float", parseFloat},
	} {
		namespace := c.define(ns.name)
		m := mergeCoreRecords(namespace.typ, ns.extra)
		namespace.typ = m
		namespace.scheme = &types.Qualified{Type: m}
	}
}

func (c *Checker) bindCore() {
	array := c.objectFor(CoreArrayDeclarationID)
	arrayMethods := array.typ
	for _, declaration := range c.core {
		foreign, ok := declaration.(*syntax.ForeignDecl)
		if ok {
			c.foreign = append(c.foreign, c.bindForeignDecl(foreign, coreModule)...)
		}
	}
	if coreArray, ok := array.typ.(types.RecordType); ok {
		if methods, ok := arrayMethods.(types.RecordType); ok {
			merged := mergeCoreRecords(coreArray, methods)
			array.typ = merged
			array.scheme = &types.Qualified{Type: merged}
		}
	}
}

func mergeCoreRecords(primary, extra types.Type) types.RecordType {
	entries := append(coreRecordEntries(primary), coreRecordEntries(extra)...)
	seen := make(map[string]bool, len(entries))
	unique := entries[:0]
	for _, entry := range entries {
		if !seen[entry.Label] {
			unique = append(unique, entry)
			seen[entry.Label] = true
		}
	}
	return types.Record(types.Row(unique...))
}

func coreRecordEntries(record types.Type) []types.Entry {
	value, ok := record.(types.RecordType)
	if !ok {
		return nil
	}
	var entries []types.Entry
	for row := value.Row(); ; {
		member, ok := row.(types.RowExtend)
		if !ok {
			break
		}
		entries = append(entries, types.Entry{Label: member.Label, Type: member.Value(), Variance: member.Variance})
		row = member.Tail()
	}
	return entries
}

// isCoreDecl reports whether d is one of the core declarations this check runs
// with, embedded or replacement.
func (c *Checker) isCoreDecl(d syntax.Decl) bool {
	return slices.Contains(c.core, d)
}

// rangePositions rejects every range that is not the first argument of
// Seq.fold. A closed range is a loop form — the lazy-sequence round
// (design.md#range-folds) adds take, map and the pull interface — so until
// then, binding one to a name or passing it anywhere else is an error, and a
// program cannot emit a sequence value no runtime has.
func (c *Checker) rangePositions(program *Program) {
	walkChecked(program, func(node, parent Expr) {
		if _, ok := node.(*Range); !ok {
			return
		}
		if call, ok := parent.(*Call); ok && isSeqFold(program, call) && len(call.Arguments) == 3 && call.Arguments[0] == node {
			return
		}
		c.report(node.Info().Span, "range", "a range is a loop form: Seq.fold(lo..hi, init, step) is its only use until the lazy-sequence round", nil, nil)
	})
}

// isSeqFold reports whether a call is Seq.fold.
func isSeqFold(program *Program, call *Call) bool {
	sel, ok := call.Function.(*Select)
	if !ok {
		return false
	}
	base, ok := sel.Value.(*Name)
	return ok && base.Declaration == CoreSeqDeclarationID && sel.Field == "fold"
}

// isBuiltinErrCall reports whether the callee resolves to the core err identity.
func (c *Checker) isBuiltinErrCall(fn syntax.Expr, local map[string]localBinding) bool {
	name, ok := fn.(*syntax.Name)
	if !ok {
		return false
	}
	if _, shadowed := local[name.Text]; shadowed {
		return false
	}
	return c.scope.id(name.Text) == coreErr
}

func (c *Checker) isBuiltinOKCall(fn syntax.Expr, local map[string]localBinding) bool {
	name, ok := fn.(*syntax.Name)
	if !ok {
		return false
	}
	if _, shadowed := local[name.Text]; shadowed {
		return false
	}
	return c.scope.id(name.Text) == coreOK
}

// isBuiltinExpectCall reports whether fn names the core expect. A local binding
// of the same name shadows it, as it does for ok and err.
func (c *Checker) isBuiltinExpectCall(fn syntax.Expr, local map[string]localBinding) bool {
	name, ok := fn.(*syntax.Name)
	if !ok {
		return false
	}
	if _, shadowed := local[name.Text]; shadowed {
		return false
	}
	return c.scope.id(name.Text) == coreExpect
}

// expectCall checks expect(c) (S25). The condition is a bool. The call's
// requirements are empty and its error row holds ExpectFailed, whose message is
// the condition's source text, so a failing test names the claim that broke.
func (c *Checker) expectCall(n *syntax.Call, local map[string]localBinding) Expr {
	if len(n.Arguments) != 1 {
		c.report(n.Span, "expect", "S25: expect takes one bool argument", nil, nil)
		return &Name{ExprInfo: ExprInfo{Span: n.Span, Type: c.freshType()}, Text: "expect"}
	}
	condition := n.Arguments[0]
	arg := c.infer(condition, local, nil)
	c.unify(condition.Info().Span, "expect", types.Bool, arg.Info().Type)
	info := func(t types.Type) ExprInfo { return ExprInfo{Span: n.Span, Type: t} }
	message := &Literal{ExprInfo: info(types.String), Value: "expect(" + c.sourceSlice(condition.Info().Span) + ") failed"}
	fn := &Name{ExprInfo: info(c.freshType()), Text: "expect", Declaration: coreExpect, Intrinsic: ExpectIntrinsic}
	failure := types.Case("ExpectFailed", types.Apply{Con: c.namedConstructor("ExpectFailed")}, c.freshRow())
	return &Call{ExprInfo: info(types.EffectOf(types.Record(c.freshRow()), failure, types.Unit)), Function: fn, Arguments: []Expr{arg, message}}
}

func intrinsicFor(id DeclarationID) Intrinsic {
	switch id {
	case coreOK:
		return OkIntrinsic
	case coreErr:
		return ErrIntrinsic
	case coreSync:
		return SyncIntrinsic
	case coreTrySync:
		return TrySyncIntrinsic
	case corePromise:
		return PromiseIntrinsic
	case coreTryPromise:
		return TryPromiseIntrinsic
	default:
		return NoIntrinsic
	}
}

func (c *Checker) isCoreProofName(name *syntax.Name, local map[string]localBinding) bool {
	if _, shadowed := local[name.Text]; shadowed {
		return false
	}
	return c.scope.id(name.Text) == coreProof
}

func (c *Checker) isSeqFoldSyntax(expression syntax.Expr) bool {
	selection, ok := expression.(*syntax.Select)
	if !ok {
		return false
	}
	base, ok := selection.Value.(*syntax.Name)
	return ok && c.scope.id(base.Text) == CoreSeqDeclarationID && selection.Field == "fold"
}
