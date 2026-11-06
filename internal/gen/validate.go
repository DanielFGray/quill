package gen

import (
	"fmt"
	"slices"
)

// outMethods are the methods of the out service and the type each one prints.
var outMethods = map[string]Type{"putInt": IntT(), "putBool": BoolT(), "putStr": StrT()}

// Validate rechecks the whole tree against the generator's typing rules, which are
// restated here node by node so that a tree built or edited by any other code (the
// shrinker, a hand-written test tree) is held to the same rules as a generated one.
// It checks five things: every data type is declared once and every type a
// declaration writes names a declared data type; every node's Type and Want equal
// the type its parent demands; every name is in scope; every ctor and match is
// complete; and a function calls itself only on a field of its own first parameter,
// which is the recursion the evaluator is certain to finish.
func (p *Program) Validate() error {
	if err := p.checkDeclarations(); err != nil {
		return err
	}
	v := &validator{p: p, callable: p.Funcs}
	if err := firstError(v.checkServices(), v.checkRefined()); err != nil {
		return err
	}
	for i, f := range p.Funcs {
		v.callable, v.self = p.Funcs[:i], f
		env := scope{}
		for _, param := range f.Params {
			env = env.with(param.Name, param.inBody())
		}
		env.facts = p.bodyFacts(f)
		v.sub = map[string]bool{}
		if err := v.check(f.Body, f.Result, env); err != nil {
			return fmt.Errorf("func %s: %w", f.Name, err)
		}
	}
	if err := v.validateLemmas(); err != nil {
		return err
	}
	v.callable, v.self = append(append([]*Func(nil), p.Funcs...), p.Lemmas...), nil
	for _, e := range p.Entries {
		if err := v.check(e.Body, e.Type, scope{}); err != nil {
			return fmt.Errorf("entry %s: %w", e.Name, err)
		}
	}
	env := scope{}
	for _, e := range p.Entries {
		env = env.with(e.Name, e.Type)
	}
	for i, m := range p.Main {
		// A main step prints and cannot fail; the services it needs are those of its
		// entry, which main either names in its row or discharges with a provide.
		if m.Type.Kind != KEff || m.Type.Elem.Kind != KUnit || len(m.Type.Errs) > 0 || !subsetOf(m.Type.Reqs, p.mainReqs()) {
			return fmt.Errorf("main step %d has type %s", i, m.Type)
		}
		if err := v.check(m, m.Type, env); err != nil {
			return fmt.Errorf("main step %d: %w", i, err)
		}
	}
	return nil
}

type validator struct {
	p        *Program
	callable []*Func
	self     *Func
	// sub holds the names bound to a field of the first parameter, directly or
	// through another such name: the only values a function may call itself on.
	sub map[string]bool
}

// check holds e to the type its context requires. Besides the rule for its own form,
// an effect must name in its error row every tag it raises and in its requirement
// row every service it needs, as the checker infers the rows (see rowOf): a row may
// list a tag or service nothing uses, never omit one.
func (v *validator) check(e *Expr, want Type, env scope) error {
	if err := v.checkNode(e, want, env); err != nil {
		return err
	}
	if want.Kind == KEff {
		used := v.p.rowOf(e)
		if !subsetOf(used.Errs, want.Errs) {
			return fmt.Errorf("%s node raises %v, and its context allows only %v", e.Tag, used.Errs, want.Errs)
		}
		if !subsetOf(used.Reqs, want.Reqs) {
			return fmt.Errorf("%s node needs %v, and its context provides only %v", e.Tag, used.Reqs, want.Reqs)
		}
	}
	return nil
}

func (v *validator) checkNode(e *Expr, want Type, env scope) error {
	if !Equal(e.Type, want) || !Equal(e.Want, want) {
		return fmt.Errorf("%s node has type %s and obligation %s, and its context requires %s", e.Tag, e.Type, e.Want, want)
	}
	need := func(kid *Expr, t Type, scope scope) error { return v.check(kid, t, scope) }
	arity := func(n int) error {
		if len(e.Kids) != n {
			return fmt.Errorf("%s node has %d kids, want %d", e.Tag, len(e.Kids), n)
		}
		return nil
	}
	switch e.Tag {
	case NIntLit:
		return expectKind(e, want, KInt)
	case NBoolLit:
		return expectKind(e, want, KBool)
	case NStrLit:
		return expectKind(e, want, KStr)
	case NVar:
		t, found := env.lookup(e.Name)
		if !found {
			return fmt.Errorf("name %s is not in scope", e.Name)
		}
		if !fits(t, want) {
			return fmt.Errorf("name %s has type %s, and its context requires %s", e.Name, t, want)
		}
	case NBin:
		return v.checkBin(e, want, env)
	case NNot:
		if err := firstError(expectKind(e, want, KBool), arity(1)); err != nil {
			return err
		}
		return need(e.Kids[0], BoolT(), env)
	case NNeg:
		if err := firstError(expectKind(e, want, KInt), arity(1)); err != nil {
			return err
		}
		return need(e.Kids[0], IntT(), env)
	case NIf, NMatchBool:
		if err := arity(3); err != nil {
			return err
		}
		// A bool match narrows as an `if` on its scrutinee (design.md#narrowing).
		then, otherwise := env.assuming(e.Kids[0]), env.refuting(e.Kids[0])
		return firstError(need(e.Kids[0], BoolT(), env), need(e.Kids[1], want, then), need(e.Kids[2], want, otherwise))
	case NRec:
		return v.checkFields(e, want, want.Fields, env)
	case NField:
		if err := arity(1); err != nil {
			return err
		}
		record := e.Kids[0].Type
		if record.Kind != KRec {
			return fmt.Errorf("field access on %s", record)
		}
		for _, f := range record.Fields {
			if f.Name == e.Name {
				if !Equal(f.Type, want) {
					return fmt.Errorf("field %s has type %s, and its context requires %s", f.Name, f.Type, want)
				}
				return need(e.Kids[0], record, env)
			}
		}
		return fmt.Errorf("record %s has no field %s", record, e.Name)
	case NCtor:
		if want.Kind != KData {
			return fmt.Errorf("constructor %s where %s is required", e.Name, want)
		}
		data, _ := v.p.DataNamed(want.Name)
		for _, c := range data.Ctors {
			if c.Name == e.Name {
				return v.checkFields(e, want, c.Fields, env)
			}
		}
		return fmt.Errorf("%s has no constructor %s", want.Name, e.Name)
	case NMatch:
		return v.checkMatch(e, want, env)
	case NCall:
		return v.checkCall(e, want, env)
	case NLet:
		if err := arity(2); err != nil {
			return err
		}
		if !isValue(e.Kids[0].Type) && e.Kids[0].Type.Kind != KProof {
			return fmt.Errorf("let binds %s", e.Kids[0].Type)
		}
		return firstError(need(e.Kids[0], e.Kids[0].Type, env), need(e.Kids[1], want, env.bound(e.Bind, e.Kids[0])))
	case NOk:
		if err := firstError(expectKind(e, want, KEff), arity(1)); err != nil {
			return err
		}
		return need(e.Kids[0], *want.Elem, env)
	case NFail:
		if err := firstError(expectKind(e, want, KEff), arity(1)); err != nil {
			return err
		}
		if !hasTag(v.p.Tags, e.Name) {
			return fmt.Errorf("fail of %q, which is not a declared error", e.Name)
		}
		return need(e.Kids[0], StrT(), env)
	case NDo:
		return v.checkDo(e, want, env)
	case NCatch:
		return v.checkCatch(e, want, env)
	case NSvc:
		return v.checkService(e, want, env)
	case NLam:
		return v.checkLambda(e, want, env)
	case NApply:
		return v.checkApply(e, want, env)
	case NCapture:
		return v.checkCapture(e, want, env)
	case NProof:
		return expectKind(e, want, KProof)
	case NOut:
		argument, known := outMethods[e.Name]
		if err := firstError(expectKind(e, want, KEff), arity(1)); err != nil {
			return err
		}
		if !known || want.Elem.Kind != KUnit {
			return fmt.Errorf("out.%s is not a printing call", e.Name)
		}
		return need(e.Kids[0], argument, env)
	default:
		return fmt.Errorf("unknown node tag %d", e.Tag)
	}
	return nil
}

func (v *validator) checkBin(e *Expr, want Type, env scope) error {
	if len(e.Kids) != 2 {
		return fmt.Errorf("operator %s has %d operands", e.Name, len(e.Kids))
	}
	var operand Type
	switch e.Name {
	case "+", "-", "*":
		operand = IntT()
		if want.Kind != KInt {
			return fmt.Errorf("%s yields int, and its context requires %s", e.Name, want)
		}
	case "++":
		operand = StrT()
		if want.Kind != KStr {
			return fmt.Errorf("++ yields string, and its context requires %s", want)
		}
	case "<", "<=", ">", ">=":
		operand = IntT()
	case "==", "!=":
		operand = e.Kids[0].Type
		if operand.Kind != KInt && operand.Kind != KStr && operand.Kind != KBool {
			return fmt.Errorf("%s compares %s", e.Name, operand)
		}
	case "and", "or":
		operand = BoolT()
	default:
		return fmt.Errorf("unknown operator %q", e.Name)
	}
	switch e.Name {
	case "+", "-", "*", "++":
	default:
		if want.Kind != KBool {
			return fmt.Errorf("%s yields bool, and its context requires %s", e.Name, want)
		}
	}
	// The right operand of `and` is checked with the left known, and of `or` with the left
	// refuted, because both skip it otherwise (design.md#narrowing).
	right := env
	switch e.Name {
	case "and":
		right = env.assuming(e.Kids[0])
	case "or":
		right = env.refuting(e.Kids[0])
	}
	return firstError(v.checkOperand(e.Kids[0], operand, env), v.checkOperand(e.Kids[1], operand, right))
}

// checkFields checks a record literal or a constructor: the same names as the
// declared fields, each value of the declared type.
func (v *validator) checkFields(e *Expr, want Type, declared []Field, env scope) error {
	if len(e.Names) != len(e.Kids) || len(e.Kids) != len(declared) {
		return fmt.Errorf("%s of %s has %d fields, want %d", e.Tag, want, len(e.Kids), len(declared))
	}
	seen := map[string]bool{}
	for i, name := range e.Names {
		var field *Field
		for j := range declared {
			if declared[j].Name == name {
				field = &declared[j]
			}
		}
		if field == nil || seen[name] {
			return fmt.Errorf("%s of %s names field %s", e.Tag, want, name)
		}
		seen[name] = true
		if err := v.checkOperand(e.Kids[i], field.Type, env); err != nil {
			return err
		}
	}
	return nil
}

func (v *validator) checkMatch(e *Expr, want Type, env scope) error {
	if len(e.Kids) != 1 {
		return fmt.Errorf("match has %d scrutinees", len(e.Kids))
	}
	scrutinee := e.Kids[0]
	data, found := v.p.DataNamed(scrutinee.Type.Name)
	if scrutinee.Type.Kind != KData || !found {
		return fmt.Errorf("match on %s", scrutinee.Type)
	}
	if err := v.check(scrutinee, scrutinee.Type, env); err != nil {
		return err
	}
	if len(e.Arms) != len(data.Ctors) {
		return fmt.Errorf("match on %s has %d arms for %d constructors", data.Name, len(e.Arms), len(data.Ctors))
	}
	structural := scrutinee.Tag == NVar && (v.sub[scrutinee.Name] || (v.self != nil && len(v.self.Params) > 0 && v.self.Params[0].Name == scrutinee.Name))
	for i, arm := range e.Arms {
		ctor := data.Ctors[i]
		if arm.Ctor != ctor.Name || len(arm.Vars) != len(ctor.Fields) || len(arm.Fields) != len(ctor.Fields) {
			return fmt.Errorf("arm %d of the match on %s is %s, want %s", i, data.Name, arm.Ctor, ctor.Name)
		}
		inner := env
		if scrutinee.Tag == NCtor && scrutinee.Name != arm.Ctor {
			inner = inner.unreachable()
		}
		for j, name := range arm.Vars {
			if arm.Fields[j] != ctor.Fields[j].Name {
				return fmt.Errorf("arm %s binds field %s, want %s", arm.Ctor, arm.Fields[j], ctor.Fields[j].Name)
			}
			inner = inner.with(name, ctor.Fields[j].Type)
			if structural {
				v.sub[name] = true
			}
		}
		if err := v.check(arm.Body, want, inner); err != nil {
			return err
		}
	}
	return nil
}

func (v *validator) checkCall(e *Expr, want Type, env scope) error {
	var fn *Func
	for _, f := range v.callable {
		if f.Name == e.Name {
			fn = f
		}
	}
	if fn == nil && v.self != nil && v.self.Name == e.Name {
		fn = v.self
		if len(e.Kids) == 0 || e.Kids[0].Tag != NVar || !v.sub[e.Kids[0].Name] {
			return fmt.Errorf("%s calls itself on a value that is not a field of its first parameter", e.Name)
		}
	}
	if fn == nil {
		return fmt.Errorf("call of %s, which is not declared before this point", e.Name)
	}
	if len(e.Kids) != len(fn.Params) {
		return fmt.Errorf("call of %s has %d arguments, want %d", e.Name, len(e.Kids), len(fn.Params))
	}
	if !fits(fn.Result, want) {
		return fmt.Errorf("%s returns %s, and its context requires %s", e.Name, fn.Result, want)
	}
	for i, k := range e.Kids {
		if err := v.checkOperand(k, fn.Params[i].Type, env); err != nil {
			return err
		}
	}
	return v.checkDemands(e, fn, env)
}

// checkLambda holds a lambda to the function type its position requires: one name
// for each parameter type, and a body of the result type. The body's rows are held
// to the result type's by check, as for any other effect.
func (v *validator) checkLambda(e *Expr, want Type, env scope) error {
	if err := firstError(expectKind(e, want, KFun), arityOf(e, 1)); err != nil {
		return err
	}
	if len(e.Names) != len(want.Args) {
		return fmt.Errorf("a lambda of %d parameters where %s is required", len(e.Names), want)
	}
	for i, name := range e.Names {
		env = env.with(name, want.Args[i])
	}
	return v.check(e.Kids[0], *want.Elem, env)
}

// checkApply checks a call of a function value: the head has a function type, the
// arguments match its parameters, and the result fits the position. The head is typed
// by its own form, not by the position, because the position only knows the result.
func (v *validator) checkApply(e *Expr, want Type, env scope) error {
	if len(e.Kids) == 0 {
		return fmt.Errorf("an application with no function")
	}
	head := e.Kids[0]
	if head.Type.Kind != KFun {
		return fmt.Errorf("application of %s, which is not a function", head.Type)
	}
	if len(e.Kids)-1 != len(head.Type.Args) {
		return fmt.Errorf("application of %s passes %d arguments", head.Type, len(e.Kids)-1)
	}
	if !fits(*head.Type.Elem, want) {
		return fmt.Errorf("%s returns %s, and its context requires %s", head.Type, head.Type.Elem, want)
	}
	if err := v.check(head, head.Type, env); err != nil {
		return err
	}
	for i, arg := range e.Kids[1:] {
		if err := v.check(arg, head.Type.Args[i], env); err != nil {
			return err
		}
	}
	return nil
}

// checkCapture checks `f(a, _, b)`: f is a function declared before this point, the
// arguments are all but one parameter, and the result takes that parameter. A
// function never captures itself, which the structural-recursion rule would not see.
func (v *validator) checkCapture(e *Expr, want Type, env scope) error {
	var fn *Func
	for _, f := range v.callable {
		if f.Name == e.Name {
			fn = f
		}
	}
	if fn == nil {
		return fmt.Errorf("capture of %s, which is not declared before this point", e.Name)
	}
	if fn.guarded() {
		return fmt.Errorf("capture of %s, which carries a demand", e.Name)
	}
	hole := int(e.Int)
	if hole < 0 || hole >= len(fn.Params) || len(e.Kids) != len(fn.Params)-1 {
		return fmt.Errorf("capture of %s holds %d arguments and a hole at %d, for %d parameters", e.Name, len(e.Kids), hole, len(fn.Params))
	}
	if !Equal(want, FunT([]Type{fn.Params[hole].Type}, fn.Result)) {
		return fmt.Errorf("capture of %s has type %s", e.Name, want)
	}
	for i, k := range e.Kids {
		param := i
		if i >= hole {
			param++
		}
		if err := v.check(k, fn.Params[param].Type, env); err != nil {
			return err
		}
	}
	return nil
}

// checkDo requires every step to be an effect whose error row lies in the block's,
// the last step to have the block's success type, and each bound name to take its
// step's success type. The block's row may hold a tag no step raises.
func (v *validator) checkDo(e *Expr, want Type, env scope) error {
	if want.Kind != KEff || len(e.Steps) == 0 {
		return fmt.Errorf("do block of %d steps where %s is required", len(e.Steps), want)
	}
	for i, s := range e.Steps {
		t := s.Expr.Type
		last := i == len(e.Steps)-1
		switch {
		case t.Kind != KEff:
			return fmt.Errorf("do step %d has type %s", i, t)
		case last && !Equal(*t.Elem, *want.Elem):
			return fmt.Errorf("last do step has type %s, and the block requires %s", t, want)
		case !subsetOf(t.Errs, want.Errs):
			return fmt.Errorf("do step %d may fail with %v, and the block with %v", i, t.Errs, want.Errs)
		case last && s.Bind != "":
			return fmt.Errorf("the last do step binds %s", s.Bind)
		}
		if err := v.check(s.Expr, t, env); err != nil {
			return err
		}
		if s.Bind != "" {
			env = env.with(s.Bind, *t.Elem)
		}
	}
	return nil
}

// checkCatch holds a handler to the Effect match rules (design.md#exhaustiveness,
// "Effect matches keep their row-based meaning"): the arms handle whole tags the
// guarded effect can raise (S5), each tag once, a rest arm comes last and only when
// a tag is left for it, and every arm has the success type of the guarded effect.
// The tags no arm handles stay in the row of the result, which check enforces.
func (v *validator) checkCatch(e *Expr, want Type, env scope) error {
	if err := firstError(expectKind(e, want, KEff), arityOf(e, 1)); err != nil {
		return err
	}
	guarded := e.Kids[0]
	if guarded.Type.Kind != KEff || !Equal(*guarded.Type.Elem, *want.Elem) {
		return fmt.Errorf("a handler of type %s guards %s", want, guarded.Type)
	}
	if len(e.Arms) == 0 {
		return fmt.Errorf("a handler with no arms")
	}
	if err := v.check(guarded, guarded.Type, env); err != nil {
		return err
	}
	raised := v.p.rowOf(guarded).Errs
	var handled []string
	for i, arm := range e.Arms {
		inner := env
		switch {
		case arm.isRest():
			if i != len(e.Arms)-1 {
				return fmt.Errorf("the rest arm is not the last arm")
			}
			if len(minusTags(raised, handled)) == 0 {
				return fmt.Errorf("a rest arm with no tag left for it")
			}
			if len(arm.Vars) > 1 {
				return fmt.Errorf("a rest arm binds %d names", len(arm.Vars))
			}
		default:
			for _, tag := range arm.Tags {
				switch {
				case !hasTag(v.p.Tags, tag):
					return fmt.Errorf("an arm for %q, which is not a declared error", tag)
				case !hasTag(raised, tag):
					return fmt.Errorf("an arm for %s, which the guarded effect cannot raise (S5)", tag)
				case hasTag(handled, tag):
					return fmt.Errorf("a second arm for %s", tag)
				}
				handled = append(handled, tag)
			}
			if len(arm.Tags) == 1 {
				if len(arm.Vars) != 1 || !slices.Equal(arm.Fields, []string{"why"}) {
					return fmt.Errorf("the arm for %s must bind why", arm.Tags[0])
				}
				inner = env.with(arm.Vars[0], StrT())
			} else if len(arm.Vars) != 0 {
				return fmt.Errorf("an or-pattern arm binds a name")
			}
		}
		if err := v.check(arm.Body, want, inner); err != nil {
			return err
		}
	}
	return nil
}

// checkService checks a call of a service member: an effect that needs the service,
// cannot fail, and returns the member's result.
func (v *validator) checkService(e *Expr, want Type, env scope) error {
	if err := expectKind(e, want, KEff); err != nil {
		return err
	}
	var service *Service
	for _, s := range v.p.Services {
		if s.Name == e.Name {
			service = s
		}
	}
	if service == nil {
		return fmt.Errorf("call of service %s, which is not declared", e.Name)
	}
	_, member, found := service.member(e.Bind)
	if !found {
		return fmt.Errorf("service %s has no member %s", e.Name, e.Bind)
	}
	if !Equal(*want.Elem, member.Result) {
		return fmt.Errorf("%s.%s returns %s, and its context requires %s", e.Name, e.Bind, member.Result, want.Elem)
	}
	if len(e.Kids) != len(member.Params) {
		return fmt.Errorf("call of %s.%s has %d arguments, want %d", e.Name, e.Bind, len(e.Kids), len(member.Params))
	}
	for i, k := range e.Kids {
		if err := v.check(k, member.Params[i].Type, env); err != nil {
			return err
		}
	}
	return nil
}

// checkServices checks the declared members and the bodies of their layers: pure
// expressions of the member's result type over its parameters.
func (v *validator) checkServices() error {
	names := map[string]bool{"out": true}
	for _, s := range v.p.Services {
		if names[s.Name] {
			return fmt.Errorf("service %s is declared twice", s.Name)
		}
		names[s.Name] = true
		if len(s.Members) == 0 || s.Default == nil && s.Provided == nil {
			return fmt.Errorf("service %s has no member or no layer", s.Name)
		}
		for _, impl := range [][]*Expr{s.Default, s.Provided} {
			if impl == nil {
				continue
			}
			if len(impl) != len(s.Members) {
				return fmt.Errorf("service %s has %d members and a layer of %d bodies", s.Name, len(s.Members), len(impl))
			}
			for i, m := range s.Members {
				env := scope{}
				for _, param := range m.Params {
					env = env.with(param.Name, param.Type)
				}
				if !isSimple(m.Result) {
					return fmt.Errorf("member %s.%s returns %s", s.Name, m.Name, m.Result)
				}
				if err := v.check(impl[i], m.Result, env); err != nil {
					return fmt.Errorf("service %s member %s: %w", s.Name, m.Name, err)
				}
			}
		}
	}
	return nil
}

func arityOf(e *Expr, n int) error {
	if len(e.Kids) != n {
		return fmt.Errorf("%s node has %d kids, want %d", e.Tag, len(e.Kids), n)
	}
	return nil
}

func expectKind(e *Expr, want Type, kind Kind) error {
	if want.Kind != kind {
		return fmt.Errorf("%s node where %s is required", e.Tag, want)
	}
	return nil
}

func firstError(errs ...error) error {
	for _, err := range errs {
		if err != nil {
			return err
		}
	}
	return nil
}

// scope is an immutable list of bindings; the newest binding of a name wins.
type scope struct {
	names []binding
	// facts are the difference constraints the enclosing `if` conditions and the
	// function's own guard establish (refine.go).
	facts []ineq
}

type binding struct {
	name string
	typ  Type
}

func (s scope) with(name string, t Type) scope {
	return scope{names: append(append([]binding(nil), s.names...), binding{name, t}), facts: s.facts}
}

func (s scope) lookup(name string) (Type, bool) {
	for i := len(s.names) - 1; i >= 0; i-- {
		if s.names[i].name == name {
			return s.names[i].typ, true
		}
	}
	return Type{}, false
}

// ofType lists the names bound to a value of type t, newest first.
func (s scope) ofType(t Type) []string {
	var out []string
	for i := len(s.names) - 1; i >= 0; i-- {
		if Equal(s.names[i].typ, t) {
			out = append(out, s.names[i].name)
		}
	}
	return out
}

// row is what an effect uses: the tags it may fail with and the services it needs.
type row struct{ Errs, Reqs []string }

func (r row) union(o row) row {
	return row{unionTags(r.Errs, o.Errs), unionTags(r.Reqs, o.Reqs)}
}

// rowOf returns the row of the effect e as the checker infers it, which is not
// the type the position requires. ok(x) can stand where an effect that may fail is
// required, yet its own row is empty, and grammar.md S5 makes a handler for a tag the
// guarded effect cannot raise an error. A call or an entry has its declared row,
// including a tag or service its body never uses; a fail raises its tag; a print needs
// out and a service call needs its service; a handler raises the tags its arms leave
// and whatever its arm bodies raise, and needs what the guarded effect and the arms
// need; the other forms join their parts.
func (p *Program) rowOf(e *Expr) row {
	switch e.Tag {
	case NFail:
		return row{Errs: []string{e.Name}}
	case NOut:
		return row{Reqs: []string{"out"}}
	case NSvc:
		return row{Reqs: []string{e.Name}}
	case NVar:
		for _, entry := range p.Entries {
			if entry.Name == e.Name {
				return row{entry.Type.Errs, entry.Type.Reqs}
			}
		}
		return row{e.Type.Errs, e.Type.Reqs}
	case NCall:
		for _, f := range p.Funcs {
			if f.Name == e.Name {
				return row{f.Result.Errs, f.Result.Reqs}
			}
		}
		return row{e.Type.Errs, e.Type.Reqs}
	case NApply:
		// Running a function value uses the row its type declares. The generator
		// only applies a function whose type a declaration states (a parameter, a
		// declared result), or whose result is pure, so that row is the one the
		// checker sees.
		if result := e.Kids[0].Type.Elem; result != nil && result.Kind == KEff {
			return row{result.Errs, result.Reqs}
		}
		return row{}
	case NIf, NMatchBool:
		return p.rowOf(e.Kids[1]).union(p.rowOf(e.Kids[2]))
	case NLet:
		return p.rowOf(e.Kids[1])
	case NMatch:
		var r row
		for _, a := range e.Arms {
			r = r.union(p.rowOf(a.Body))
		}
		return r
	case NDo:
		var r row
		for _, s := range e.Steps {
			r = r.union(p.rowOf(s.Expr))
		}
		return r
	case NCatch:
		guarded := p.rowOf(e.Kids[0])
		left := guarded.Errs
		for _, a := range e.Arms {
			if a.isRest() {
				left = nil
			}
			left = minusTags(left, a.Tags)
		}
		r := row{left, guarded.Reqs}
		for _, a := range e.Arms {
			r = r.union(p.rowOf(a.Body))
		}
		return r
	}
	return row{}
}

// requirable lists the names a requirement row may hold: out and every service.
func (p *Program) requirable() []string {
	names := []string{"out"}
	for _, s := range p.Services {
		names = append(names, s.Name)
	}
	return tagSet(names...)
}

// mainReqs is the requirement row main needs before it discharges any service: out,
// which every step prints through, and what each entry needs.
func (p *Program) mainReqs() []string {
	reqs := []string{"out"}
	for _, e := range p.Entries {
		reqs = append(reqs, e.Type.Reqs...)
	}
	return tagSet(reqs...)
}

// checkDeclarations holds the declarations to the same rule as the expressions: a
// data type is declared once, and every type written in a constructor field, a
// function signature or an entry names a declared data type. Without it an edit
// that drops a data type could leave a constructor field pointing at nothing.
func (p *Program) checkDeclarations() error {
	known := map[string]bool{}
	for _, d := range p.Datas {
		if known[d.Name] {
			return fmt.Errorf("data %s is declared twice", d.Name)
		}
		known[d.Name] = true
	}
	if len(tagSet(p.Tags...)) != len(p.Tags) {
		return fmt.Errorf("an error type is declared twice")
	}
	var use func(where string, t Type) error
	use = func(where string, t Type) error {
		if name, ok := undeclaredData(t, known); ok {
			return fmt.Errorf("%s names data type %s, which is not declared", where, name)
		}
		if t.Kind == KEff && !subsetOf(t.Errs, p.Tags) {
			return fmt.Errorf("%s fails with %v, and only %v are declared", where, t.Errs, p.Tags)
		}
		if t.Kind == KEff && !subsetOf(t.Reqs, p.requirable()) {
			return fmt.Errorf("%s needs %v, and only %v are declared", where, t.Reqs, p.requirable())
		}
		if t.Kind == KFun {
			for _, part := range append(slices.Clone(t.Args), *t.Elem) {
				if err := use(where, part); err != nil {
					return err
				}
			}
		}
		return nil
	}
	for _, s := range p.Services {
		for _, m := range s.Members {
			if err := use("member "+s.Name+"."+m.Name, m.Result); err != nil {
				return err
			}
			for _, param := range m.Params {
				if err := use("member "+s.Name+"."+m.Name+" parameter", param.Type); err != nil {
					return err
				}
			}
		}
	}
	for _, d := range p.Datas {
		for _, c := range d.Ctors {
			for _, f := range c.Fields {
				if err := use(fmt.Sprintf("field %s of %s", f.Name, c.Name), f.Type); err != nil {
					return err
				}
			}
		}
	}
	for _, f := range p.Funcs {
		if err := use("func "+f.Name+" result", f.Result); err != nil {
			return err
		}
		for _, param := range f.Params {
			if err := use("func "+f.Name+" parameter "+param.Name, param.Type); err != nil {
				return err
			}
		}
	}
	for _, l := range p.Lemmas {
		for _, param := range l.Params {
			if err := use("lemma "+l.Name+" parameter "+param.Name, param.Type); err != nil {
				return err
			}
		}
	}
	for _, e := range p.Entries {
		if e.Type.Kind == KFun {
			return fmt.Errorf("entry %s is a function, which nothing prints", e.Name)
		}
		if err := use("entry "+e.Name, e.Type); err != nil {
			return err
		}
	}
	return nil
}

// undeclaredData finds a data type inside t that known does not hold.
func undeclaredData(t Type, known map[string]bool) (string, bool) {
	if t.Kind == KData && !known[t.Name] {
		return t.Name, true
	}
	for _, f := range t.Fields {
		if name, ok := undeclaredData(f.Type, known); ok {
			return name, true
		}
	}
	for _, a := range t.Args {
		if name, ok := undeclaredData(a, known); ok {
			return name, true
		}
	}
	if t.Elem != nil {
		return undeclaredData(*t.Elem, known)
	}
	return "", false
}
