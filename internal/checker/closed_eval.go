package checker

import (
	"strconv"
	"strings"
	"unicode/utf16"

	"quill/internal/syntax"
	"quill/internal/types"
)

// Closed evaluation (design.md#closed-evaluation). A call in a demand whose arguments are
// all literals names one value, so the checker computes it, as the checked build would,
// and the decider reads that value (`isCalendarDay("2026-10-15")` becomes `true`). The
// evaluation runs a pure function's body on closed values. It states no equation and reasons
// about nothing, which is why it does not read a body "to prove a fact about a call"
// (design.md#let-equations): it runs one.
//
// Three outcomes: a value, a refusal to guess, and a budget that ran out. The last two are
// the same to the caller, "not proved", so the compiler cannot hang and cannot be wrong.
// Whatever the evaluator does not reproduce exactly (a float, an effect, a protocol
// method, a string with a lone surrogate, an int past the safe range) ends the run, and
// nothing continues on a guess.
//
// The method is Proof by Logical Evaluation (Vazou et al., "Refinement Reflection",
// POPL 2018, https://doi.org/10.1145/3158141) at its simplest case, a closed term, which
// evaluates with no solver. The kernels below read the JavaScript the emitter writes for
// them (internal/emit/kernels.go), so a value the checker computes is the value the
// checked build computes.
const (
	// closedSteps bounds the nodes one evaluation visits.
	closedSteps = 20000
	// closedCells bounds what one evaluation allocates: string code units and array elements.
	closedCells = 1 << 16
	// closedDepth bounds the nesting of calls, so the host stack is never the limit.
	closedDepth = 200
	// safeInt is the largest int the int contract allows (design.md#numbers-and-conditions).
	safeInt = 1<<53 - 1
)

// closedValue is one of: int64, bool, string, closedUnit, *closedArray, *closedTuple,
// *closedCon, *closedFn.
type closedValue any

type closedUnit struct{}

type closedArray struct{ items []closedValue }

type closedTuple struct{ items []closedValue }

// closedCon is a constructor value or, with an empty name, a record.
type closedCon struct {
	name   string
	fields map[string]closedValue
}

type closedFn struct {
	lambda *syntax.Lambda
	env    *closedEnv
	owner  *Checker
}

type closedEnv struct {
	names  map[string]closedValue
	parent *closedEnv
}

func (e *closedEnv) lookup(name string) (closedValue, bool) {
	for ; e != nil; e = e.parent {
		if value, ok := e.names[name]; ok {
			return value, true
		}
	}
	return nil, false
}

func (e *closedEnv) child() *closedEnv { return &closedEnv{names: map[string]closedValue{}, parent: e} }

// closedStuck ends one evaluation; the run recovers it.
type closedStuck struct{ why string }

type closedRun struct {
	c      *Checker
	steps  int
	cells  int
	depth  int
	consts map[string]closedValue
}

// evalClosedCall runs call, a call whose arguments are literals, and returns the value as a
// literal expression when it is a bool, an int or a string. ok is false when the call
// has no such value: it cannot be evaluated, it ran out of budget, or the value is not a scalar.
func (c *Checker) evalClosedCall(call *syntax.Call) (result syntax.Expr, ok bool) {
	value, ok := c.runClosed(call)
	if !ok {
		return nil, false
	}
	return closedLiteral(value, call.ExprInfo)
}

// runClosed evaluates call and returns its value, or false.
func (c *Checker) runClosed(call *syntax.Call) (value closedValue, ok bool) {
	run := &closedRun{c: c, consts: map[string]closedValue{}}
	defer func() {
		if recovered := recover(); recovered != nil {
			if _, stuck := recovered.(closedStuck); !stuck {
				panic(recovered)
			}
			value, ok = nil, false
		}
	}()
	return run.eval(call, c, nil), true
}

// closedLiteral writes a scalar value as the literal the decider reads.
func closedLiteral(value closedValue, info syntax.ExprInfo) (syntax.Expr, bool) {
	switch v := value.(type) {
	case bool:
		kind := syntax.False
		if v {
			kind = syntax.True
		}
		return &syntax.Literal{ExprInfo: syntax.ExprInfo{Span: info.Span, Type: types.Bool}, Kind: kind, Value: strconv.FormatBool(v)}, true
	case int64:
		literal := &syntax.Literal{ExprInfo: syntax.ExprInfo{Span: info.Span, Type: types.Int}, Kind: syntax.IntLit, Value: strconv.FormatInt(abs64(v), 10)}
		if v < 0 {
			return &syntax.Unary{ExprInfo: syntax.ExprInfo{Span: info.Span, Type: types.Int}, Operator: syntax.Minus, Operand: literal}, true
		}
		return literal, true
	case string:
		return &syntax.Literal{ExprInfo: syntax.ExprInfo{Span: info.Span, Type: types.String}, Kind: syntax.StringLit, Value: v}, true
	}
	return nil, false
}

func abs64(v int64) int64 {
	if v < 0 {
		return -v
	}
	return v
}

// closedArgument reads a literal as a value: a bool, an int (a negated int literal
// included) or a string. Anything else is not closed.
func closedArgument(x syntax.Expr) (closedValue, bool) {
	switch n := x.(type) {
	case *syntax.Literal:
		switch n.Kind {
		case syntax.True:
			return true, true
		case syntax.False:
			return false, true
		case syntax.IntLit:
			v, err := strconv.ParseInt(n.Value, 10, 64)
			return v, err == nil && v <= safeInt
		case syntax.StringLit:
			return n.Value, !strings.ContainsRune(n.Value, '\\')
		}
	case *syntax.Unary:
		if n.Operator == syntax.Minus {
			if literal, ok := n.Operand.(*syntax.Literal); ok && literal.Kind == syntax.IntLit {
				v, err := strconv.ParseInt(literal.Value, 10, 64)
				return -v, err == nil && v <= safeInt
			}
		}
	}
	return nil, false
}

func (r *closedRun) stuck(why string) {
	panic(closedStuck{why: why})
}

func (r *closedRun) spend(steps int) {
	r.steps += steps
	if r.steps > closedSteps {
		r.stuck("step budget")
	}
}

func (r *closedRun) allocate(cells int) {
	r.cells += cells
	if r.cells > closedCells {
		r.stuck("size budget")
	}
}

// eval evaluates x, written in the module of owner, in env.
func (r *closedRun) eval(x syntax.Expr, owner *Checker, env *closedEnv) closedValue {
	r.spend(1)
	switch n := x.(type) {
	case *syntax.Literal:
		value, ok := closedArgument(n)
		if !ok {
			r.stuck("literal")
		}
		return value
	case *syntax.Name:
		return r.name(n, owner, env)
	case *syntax.Unary:
		operand := r.eval(n.Operand, owner, env)
		switch n.Operator {
		case syntax.Not:
			return r.boolean(operand) == false
		case syntax.Minus:
			return r.safe(-r.integer(operand))
		}
	case *syntax.Binary:
		return r.binary(n, owner, env)
	case *syntax.IfExpr:
		if r.boolean(r.eval(n.Condition, owner, env)) {
			return r.eval(n.Then, owner, env)
		}
		return r.eval(n.Else, owner, env)
	case *syntax.LetExpr:
		scope := env.child()
		for _, binding := range n.Bindings {
			scope.names[binding.Name] = r.eval(binding.Value, owner, scope)
		}
		return r.eval(n.Body, owner, scope)
	case *syntax.MatchExpr:
		return r.match(n, owner, env)
	case *syntax.Call:
		return r.call(n, owner, env)
	case *syntax.Lambda:
		return &closedFn{lambda: n, env: env, owner: owner}
	case *syntax.Tuple:
		items := make([]closedValue, len(n.Elements))
		for i, element := range n.Elements {
			items[i] = r.eval(element, owner, env)
		}
		return &closedTuple{items: items}
	case *syntax.Array:
		var items []closedValue
		for _, element := range n.Elements {
			value := r.eval(element.Value, owner, env)
			if !element.Spread {
				items = append(items, value)
				continue
			}
			items = append(items, r.array(value).items...)
		}
		r.allocate(len(items))
		return &closedArray{items: items}
	case *syntax.Construct:
		name, ok := n.Constructor.(*syntax.Name)
		if !ok {
			r.stuck("constructor")
		}
		fields := make(map[string]closedValue, len(n.Fields))
		for _, field := range n.Fields {
			fields[field.Name] = r.eval(field.Value, owner, env)
		}
		return &closedCon{name: name.Text, fields: fields}
	case *syntax.RecordExpr:
		return r.record(n, owner, env)
	case *syntax.Select:
		return r.field(r.eval(n.Value, owner, env), n.Field)
	}
	r.stuck("form")
	return nil
}

func (r *closedRun) record(n *syntax.RecordExpr, owner *Checker, env *closedEnv) closedValue {
	if n.Overlay != nil {
		r.stuck("record overlay")
	}
	fields := map[string]closedValue{}
	name := ""
	if n.Base != nil {
		base, ok := r.eval(n.Base, owner, env).(*closedCon)
		if !ok {
			r.stuck("record base")
		}
		name = base.name
		for label, value := range base.fields {
			fields[label] = value
		}
	}
	for _, field := range n.Fields {
		fields[field.Name] = r.eval(field.Value, owner, env)
	}
	r.allocate(len(fields))
	return &closedCon{name: name, fields: fields}
}

func (r *closedRun) field(value closedValue, label string) closedValue {
	con, ok := value.(*closedCon)
	if !ok {
		r.stuck("selection")
	}
	field, ok := con.fields[label]
	if !ok {
		r.stuck("selection")
	}
	return field
}

// name reads a name: a local, a constructor without fields, or a top-level value of a module.
func (r *closedRun) name(n *syntax.Name, owner *Checker, env *closedEnv) closedValue {
	if n.Module == "" {
		if value, ok := env.lookup(n.Text); ok {
			return value
		}
	}
	if _, isConstructor := owner.constructorNamed(n.Text); isConstructor && n.Module == "" {
		return &closedCon{name: n.Text, fields: map[string]closedValue{}}
	}
	target, text := r.global(n, owner)
	declaration, ok := target.unfoldBody(text)
	if !ok {
		r.stuck("name")
	}
	if lambda, isLambda := declaration.body.(*syntax.Lambda); isLambda {
		return &closedFn{lambda: lambda, owner: target}
	}
	key := target.file + "\x00" + text
	if value, done := r.consts[key]; done {
		return value
	}
	r.requirePure(target, text, declaration)
	value := r.eval(declaration.body, target, nil)
	r.consts[key] = value
	return value
}

// global finds the module and the declared name that a name written in owner stands for.
func (r *closedRun) global(n *syntax.Name, owner *Checker) (*Checker, string) {
	module, text := owner.file, n.Text
	if n.Module != "" {
		module = n.Module
	} else if id, ok := owner.scope.lookup(n.Text); ok {
		module, text = id.Module, id.Name
	}
	if module == coreModule || module == "" {
		r.stuck("core name")
	}
	target := owner
	if module != owner.file {
		target = r.c.ownerOf(module)
		if target == nil {
			r.stuck("module")
		}
	}
	return target, text
}

// requirePure ends the run unless the declaration is a pure function (or value) the
// evaluator may run: no protocol constraint, no `requires` (which would demand a proof the
// evaluator does not make), and a type that is not an Effect.
func (r *closedRun) requirePure(target *Checker, text string, declaration unfoldDeclaration) {
	if declaration.constrained {
		r.stuck("protocol constraint")
	}
	declared, typed := target.valueType(text)
	if !typed || !target.pureType(declared) {
		r.stuck("impure or untyped")
	}
	if function, ok := target.u.Resolve(declared).(types.Func); ok && function.Precondition() != nil && !operatorFactsOnly(function.Precondition()) {
		r.stuck("requires")
	}
}

// operatorFactsOnly reports whether a precondition holds nothing but the facts of the
// int operators `/` and `%` (a divisor is not zero). The evaluator checks a divisor where it
// divides, so such a precondition says nothing the run does not test; any other `requires`
// would demand a proof the evaluator does not make.
func operatorFactsOnly(precondition *types.Precondition) bool {
	for _, conjunct := range predicateConjuncts(precondition.Predicate) {
		call, ok := conjunct.(types.PredCall)
		if !ok || call.Constraint == nil || call.Constraint.Module != coreModule ||
			(call.Constraint.Protocol != CoreDivDeclarationID.Name && call.Constraint.Protocol != CoreRemDeclarationID.Name) {
			return false
		}
	}
	return true
}

func (r *closedRun) call(n *syntax.Call, owner *Checker, env *closedEnv) closedValue {
	if member, ok := n.Function.(*syntax.Select); ok {
		if namespace, ok := member.Value.(*syntax.Name); ok && r.isCore(namespace, owner, env) {
			arguments := r.arguments(n.Arguments, owner, env)
			return r.kernel(namespace.Text+"."+member.Field, arguments)
		}
	}
	function := r.eval(n.Function, owner, env)
	fn, ok := function.(*closedFn)
	if !ok {
		r.stuck("call of a non-function")
	}
	if name, isName := n.Function.(*syntax.Name); isName {
		if _, local := env.lookup(name.Text); !local || name.Module != "" {
			target, text := r.global(name, owner)
			declaration, _ := target.unfoldBody(text)
			r.requirePure(target, text, declaration)
		}
	}
	return r.apply(fn, r.arguments(n.Arguments, owner, env))
}

func (r *closedRun) arguments(arguments []syntax.Expr, owner *Checker, env *closedEnv) []closedValue {
	values := make([]closedValue, len(arguments))
	for i, argument := range arguments {
		values[i] = r.eval(argument, owner, env)
	}
	return values
}

func (r *closedRun) apply(fn *closedFn, arguments []closedValue) closedValue {
	r.spend(1)
	r.depth++
	defer func() { r.depth-- }()
	if r.depth > closedDepth {
		r.stuck("call depth")
	}
	if len(arguments) != len(fn.lambda.Parameters) {
		r.stuck("arity")
	}
	scope := fn.env.child()
	for i, parameter := range fn.lambda.Parameters {
		if !parameter.Unit {
			scope.names[parameter.Name] = arguments[i]
		}
	}
	return r.eval(fn.lambda.Body, fn.owner, scope)
}

// isCore reports whether a namespace name written in owner means the core namespace of that
// spelling, and not a local or a declaration of the same name.
func (r *closedRun) isCore(name *syntax.Name, owner *Checker, env *closedEnv) bool {
	if _, local := env.lookup(name.Text); local || name.Module != "" {
		return false
	}
	switch name.Text {
	case "String", "Int", "Array", "Option":
	default:
		return false
	}
	id, declared := owner.scope.lookup(name.Text)
	return !declared || id.Module == coreModule || (name.Text == "Option" && id == PreludeOptionDeclID)
}

func (r *closedRun) boolean(v closedValue) bool {
	b, ok := v.(bool)
	if !ok {
		r.stuck("not a bool")
	}
	return b
}

func (r *closedRun) integer(v closedValue) int64 {
	i, ok := v.(int64)
	if !ok {
		r.stuck("not an int")
	}
	return i
}

func (r *closedRun) text(v closedValue) string {
	s, ok := v.(string)
	if !ok {
		r.stuck("not a string")
	}
	return s
}

func (r *closedRun) array(v closedValue) *closedArray {
	a, ok := v.(*closedArray)
	if !ok {
		r.stuck("not an array")
	}
	return a
}

// safe returns v when it is an int the contract allows.
func (r *closedRun) safe(v int64) int64 {
	if v > safeInt || v < -safeInt {
		r.stuck("int range")
	}
	return v
}

func (r *closedRun) binary(n *syntax.Binary, owner *Checker, env *closedEnv) closedValue {
	switch n.Operator {
	case syntax.And:
		return r.boolean(r.eval(n.Left, owner, env)) && r.boolean(r.eval(n.Right, owner, env))
	case syntax.Or:
		return r.boolean(r.eval(n.Left, owner, env)) || r.boolean(r.eval(n.Right, owner, env))
	}
	left, right := r.eval(n.Left, owner, env), r.eval(n.Right, owner, env)
	switch n.Operator {
	case syntax.Equal:
		return r.equal(left, right)
	case syntax.NotEqual:
		return !r.equal(left, right)
	case syntax.Concat:
		if a, ok := left.(string); ok {
			b := r.text(right)
			r.allocate(len(a) + len(b))
			return a + b
		}
		a, b := r.array(left), r.array(right)
		r.allocate(len(a.items) + len(b.items))
		return &closedArray{items: append(append([]closedValue{}, a.items...), b.items...)}
	case syntax.Less, syntax.LessEqual, syntax.Greater, syntax.GreaterEqual:
		return r.order(n.Operator, left, right)
	}
	a, b := r.integer(left), r.integer(right)
	switch n.Operator {
	case syntax.Plus:
		return r.safe(a + b)
	case syntax.Minus:
		return r.safe(a - b)
	case syntax.Star:
		if a != 0 && abs64(b) > safeInt/abs64(a) {
			r.stuck("int range")
		}
		return r.safe(a * b)
	case syntax.Slash:
		if b == 0 {
			r.stuck("division by zero")
		}
		return a / b
	case syntax.Percent:
		if b == 0 {
			r.stuck("division by zero")
		}
		return a % b
	}
	r.stuck("operator")
	return nil
}

// order compares two ints, or two strings by UTF-16 code unit, as JavaScript `<` does.
func (r *closedRun) order(operator syntax.Kind, left, right closedValue) bool {
	var comparison int
	if a, ok := left.(string); ok {
		b := r.text(right)
		if strings.ContainsRune(a, '�') || strings.ContainsRune(b, '�') {
			r.stuck("lone surrogate")
		}
		comparison = compareUnits(utf16.Encode([]rune(a)), utf16.Encode([]rune(b)))
	} else {
		a, b := r.integer(left), r.integer(right)
		switch {
		case a < b:
			comparison = -1
		case a > b:
			comparison = 1
		}
	}
	switch operator {
	case syntax.Less:
		return comparison < 0
	case syntax.LessEqual:
		return comparison <= 0
	case syntax.Greater:
		return comparison > 0
	}
	return comparison >= 0
}

func compareUnits(a, b []uint16) int {
	for i := 0; i < len(a) && i < len(b); i++ {
		if a[i] != b[i] {
			if a[i] < b[i] {
				return -1
			}
			return 1
		}
	}
	switch {
	case len(a) < len(b):
		return -1
	case len(a) > len(b):
		return 1
	}
	return 0
}

// equal is structural equality of two values of one type. A function has none.
func (r *closedRun) equal(a, b closedValue) bool {
	r.spend(1)
	switch x := a.(type) {
	case int64:
		y, ok := b.(int64)
		return ok && x == y
	case bool:
		y, ok := b.(bool)
		return ok && x == y
	case string:
		y, ok := b.(string)
		return ok && x == y
	case closedUnit:
		_, ok := b.(closedUnit)
		return ok
	case *closedArray:
		y, ok := b.(*closedArray)
		if !ok || len(x.items) != len(y.items) {
			return false
		}
		for i := range x.items {
			if !r.equal(x.items[i], y.items[i]) {
				return false
			}
		}
		return true
	case *closedTuple:
		y, ok := b.(*closedTuple)
		if !ok || len(x.items) != len(y.items) {
			return false
		}
		for i := range x.items {
			if !r.equal(x.items[i], y.items[i]) {
				return false
			}
		}
		return true
	case *closedCon:
		y, ok := b.(*closedCon)
		if !ok || x.name != y.name || len(x.fields) != len(y.fields) {
			return false
		}
		for label, value := range x.fields {
			other, present := y.fields[label]
			if !present || !r.equal(value, other) {
				return false
			}
		}
		return true
	}
	r.stuck("equality")
	return false
}

// match picks the first arm whose pattern matches and whose guard holds. No arm
// matching is a defect the checker's exhaustiveness check forbids, so it ends the run.
func (r *closedRun) match(n *syntax.MatchExpr, owner *Checker, env *closedEnv) closedValue {
	value := r.eval(n.Value, owner, env)
	for _, arm := range n.Arms {
		scope := env.child()
		if !r.matches(arm.Pattern, value, scope) {
			continue
		}
		if arm.Guard != nil && !r.boolean(r.eval(arm.Guard, owner, scope)) {
			continue
		}
		return r.eval(arm.Body, owner, scope)
	}
	r.stuck("no arm")
	return nil
}

func (r *closedRun) matches(p syntax.Pattern, value closedValue, scope *closedEnv) bool {
	r.spend(1)
	switch p.Kind {
	case syntax.WildcardPattern:
		return true
	case syntax.VariablePattern:
		if p.Binding != nil {
			scope.names[p.Binding.Name] = value
		}
		return true
	case syntax.LiteralPattern:
		literal, ok := closedArgument(p.Value)
		if !ok {
			r.stuck("pattern literal")
		}
		return r.equal(value, literal)
	case syntax.OrPattern:
		for _, alternative := range p.Alternatives {
			if r.matches(alternative, value, scope) {
				return true
			}
		}
		return false
	case syntax.TuplePattern:
		tuple, ok := value.(*closedTuple)
		if !ok || len(tuple.items) != len(p.Elements) {
			r.stuck("tuple pattern")
		}
		for i, element := range p.Elements {
			if !r.matches(element, tuple.items[i], scope) {
				return false
			}
		}
		return true
	case syntax.ArrayPattern:
		array := r.array(value)
		fixed, rest := p.Shape()
		if len(array.items) < fixed || (!rest && len(array.items) != fixed) {
			return false
		}
		for i, element := range p.Elements {
			if element.Kind == syntax.RestPattern {
				if element.Binding != nil {
					scope.names[element.Binding.Name] = &closedArray{items: append([]closedValue{}, array.items[i:]...)}
				}
				return true
			}
			if !r.matches(element, array.items[i], scope) {
				return false
			}
		}
		return true
	case syntax.ConstructorPattern:
		return r.constructorPattern(p, value, scope)
	}
	r.stuck("pattern")
	return false
}

func (r *closedRun) constructorPattern(p syntax.Pattern, value closedValue, scope *closedEnv) bool {
	switch p.Name {
	case "true", "false":
		return r.boolean(value) == (p.Name == "true")
	}
	con, ok := value.(*closedCon)
	if !ok {
		r.stuck("constructor pattern")
	}
	if con.name != p.Name {
		return false
	}
	for _, field := range p.Fields {
		part, present := con.fields[field.Name]
		if !present {
			r.stuck("constructor field")
		}
		if field.Pattern != nil {
			if !r.matches(*field.Pattern, part, scope) {
				return false
			}
			continue
		}
		if field.Binding.Name != "" {
			scope.names[field.Binding.Name] = part
		}
	}
	return true
}

// closedCallText writes a closed call as source: `isCalendarDay("2026-02-30")`.
func (c *Checker) closedCallText(call *syntax.Call) string {
	var callee string
	switch f := call.Function.(type) {
	case *syntax.Name:
		callee = f.Text
	case *syntax.Select:
		if name, ok := f.Value.(*syntax.Name); ok {
			callee = name.Text + "." + f.Field
		}
	}
	arguments := make([]string, len(call.Arguments))
	for i, argument := range call.Arguments {
		value, _ := closedArgument(argument)
		switch v := value.(type) {
		case string:
			arguments[i] = strconv.Quote(v)
		case int64:
			arguments[i] = strconv.FormatInt(v, 10)
		case bool:
			arguments[i] = strconv.FormatBool(v)
		}
	}
	return callee + "(" + strings.Join(arguments, ", ") + ")"
}
