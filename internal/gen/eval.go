package gen

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
)

// The reference evaluator runs a program's tree and returns the lines main prints.
// It shares no code with the emitter or the runtime: it reads only the tree. Its
// two refusals mean "this program is not a usable test", never "the compiler is
// wrong".
var (
	// ErrRange means an int result left the range both the evaluator and a
	// JavaScript number represent exactly, so the two could disagree for a reason
	// that is not a compiler defect.
	ErrRange = errors.New("gen: int result out of the exactly representable range")
	// ErrFuel means evaluation took more steps than the budget allows.
	ErrFuel = errors.New("gen: evaluation ran out of fuel")
	// ErrDemand means a call broke a `requires` clause or a refined parameter type. The
	// generator writes a call only where the demand follows, so this is a defect of the
	// generator, never a finding about the compiler.
	ErrDemand = errors.New("gen: a call breaks a demand the generator meant to meet")
)

const (
	maxInt   = 1<<53 - 1
	fuelSize = 1 << 20
)

// Value is a runtime value of the evaluator.
type Value struct {
	Kind Kind
	I    int64
	B    bool
	S    string
	// Names and Vals are a record's fields, or a constructor's payload.
	Names []string
	Ctor  string
	Vals  []Value
	// Eff is the finished run of an effect value. Every generated effect is pure
	// apart from the lines it prints, so an effect value is evaluated where it is
	// written and its lines are released only when a do block or main runs it.
	Eff *Outcome
	// Fn is a function value.
	Fn *closure
}

// closure is a function value: a lambda with the frame where it was written, or a
// capture of a top-level function with the arguments it holds. Values are immutable,
// so holding the frame is the same as capturing each name by value.
type closure struct {
	// node is the NLam or NCapture the value came from; the evaluator records the
	// nodes it applied, so a test can tell a form that ran from one the run skipped.
	node *Expr
	env  *frame
	// held are a capture's evaluated arguments, in parameter order without the hole.
	held []Value
}

// Outcome is what running an effect yields: the lines it printed, and either its
// result or the tag and message it failed with.
type Outcome struct {
	Lines  []string
	Failed bool
	Tag    string
	Why    string
	Val    Value
}

// Evaluate runs the program and returns the lines its main prints, in order.
func (p *Program) Evaluate() ([]string, error) {
	lines, _, err := p.Trace()
	return lines, err
}

// Trace runs the program like Evaluate and also returns the lambda and capture nodes
// the run applied.
func (p *Program) Trace() ([]string, map[*Expr]bool, error) {
	lines, applied, _, err := p.run()
	return lines, applied, err
}

// run is Trace and also returns the first lemma claim or requires clause the run finds
// false. A false one does not stop the run: the lines it returns are those of a run in
// which every lemma held (lemma.go).
func (p *Program) run() ([]string, map[*Expr]bool, *LemmaViolation, error) {
	ev := p.newEvaluator()
	var globals *frame
	for _, e := range p.Entries {
		v, err := ev.eval(e.Body, nil)
		if err != nil {
			return nil, nil, nil, err
		}
		globals = &frame{name: e.Name, val: v, up: globals}
	}
	var lines []string
	for _, step := range p.Main {
		v, err := ev.eval(step, globals)
		if err != nil {
			return nil, nil, nil, err
		}
		if v.Eff.Failed {
			return nil, nil, nil, fmt.Errorf("gen: main failed with %s %q, and a generated main cannot fail", v.Eff.Tag, v.Eff.Why)
		}
		lines = append(lines, v.Eff.Lines...)
	}
	return lines, ev.applied, ev.violation, nil
}

// newEvaluator is the evaluator of p's declarations, with no entry run yet.
func (p *Program) newEvaluator() *evaluator {
	ev := &evaluator{funcs: map[string]*Func{}, services: map[string]*Service{}, refined: map[string]RefinedType{}, fuel: fuelSize, applied: map[*Expr]bool{}}
	for _, r := range p.Refined {
		ev.refined[r.Name] = r
	}
	for _, f := range append(slices.Clone(p.Funcs), p.Lemmas...) {
		ev.funcs[f.Name] = f
	}
	for _, s := range p.Services {
		ev.services[s.Name] = s
	}
	return ev
}

type evaluator struct {
	funcs    map[string]*Func
	services map[string]*Service
	refined  map[string]RefinedType
	fuel     int
	applied  map[*Expr]bool
	// violation is the first lemma claim or requires clause found false (lemma.go).
	violation *LemmaViolation
}

// frame is one binding in a linked environment.
type frame struct {
	name string
	val  Value
	up   *frame
}

func (f *frame) lookup(name string) Value {
	for ; f != nil; f = f.up {
		if f.name == name {
			return f.val
		}
	}
	panic("gen: unbound name " + name + " in a tree that validated")
}

func (ev *evaluator) eval(e *Expr, env *frame) (Value, error) {
	if ev.fuel--; ev.fuel < 0 {
		return Value{}, ErrFuel
	}
	switch e.Tag {
	case NIntLit:
		return Value{Kind: KInt, I: e.Int}, nil
	case NBoolLit:
		return Value{Kind: KBool, B: e.Bool}, nil
	case NStrLit:
		return Value{Kind: KStr, S: e.Str}, nil
	case NVar:
		return env.lookup(e.Name), nil
	case NBin:
		return ev.binary(e, env)
	case NNot:
		v, err := ev.eval(e.Kids[0], env)
		return Value{Kind: KBool, B: !v.B}, err
	case NNeg:
		v, err := ev.eval(e.Kids[0], env)
		return Value{Kind: KInt, I: -v.I}, err
	case NIf, NMatchBool:
		c, err := ev.eval(e.Kids[0], env)
		if err != nil {
			return Value{}, err
		}
		if c.B {
			return ev.eval(e.Kids[1], env)
		}
		return ev.eval(e.Kids[2], env)
	case NRec:
		return ev.fields(e, env, Value{Kind: KRec})
	case NField:
		v, err := ev.eval(e.Kids[0], env)
		if err != nil {
			return Value{}, err
		}
		return v.field(e.Name), nil
	case NCtor:
		return ev.fields(e, env, Value{Kind: KData, Ctor: e.Name})
	case NMatch:
		return ev.match(e, env)
	case NCall:
		return ev.call(e, env)
	case NLet:
		v, err := ev.eval(e.Kids[0], env)
		if err != nil {
			return Value{}, err
		}
		return ev.eval(e.Kids[1], &frame{name: e.Bind, val: v, up: env})
	case NOk:
		v, err := ev.eval(e.Kids[0], env)
		return Value{Kind: KEff, Eff: &Outcome{Val: v}}, err
	case NFail:
		v, err := ev.eval(e.Kids[0], env)
		return Value{Kind: KEff, Eff: &Outcome{Failed: true, Tag: e.Name, Why: v.S}}, err
	case NDo:
		return ev.do(e, env)
	case NCatch:
		return ev.catch(e, env)
	case NSvc:
		return ev.service(e, env)
	case NLam:
		return Value{Kind: KFun, Fn: &closure{node: e, env: env}}, nil
	case NCapture:
		held, err := ev.arguments(e.Kids, env)
		return Value{Kind: KFun, Fn: &closure{node: e, held: held}}, err
	case NApply:
		return ev.apply(e, env)
	case NOut:
		v, err := ev.eval(e.Kids[0], env)
		return Value{Kind: KEff, Eff: &Outcome{Lines: []string{outLine(e.Name, v)}, Val: Value{Kind: KUnit}}}, err
	case NProof:
		return Value{Kind: KProof}, nil
	}
	panic("gen: unknown node tag")
}

func (ev *evaluator) binary(e *Expr, env *frame) (Value, error) {
	l, err := ev.eval(e.Kids[0], env)
	if err != nil {
		return Value{}, err
	}
	switch e.Name {
	case "and", "or":
		if l.B == (e.Name == "or") {
			return Value{Kind: KBool, B: l.B}, nil
		}
		return ev.eval(e.Kids[1], env)
	}
	r, err := ev.eval(e.Kids[1], env)
	if err != nil {
		return Value{}, err
	}
	switch e.Name {
	case "+", "-", "*":
		return arithmetic(e.Name, l.I, r.I)
	case "++":
		return Value{Kind: KStr, S: l.S + r.S}, nil
	case "==":
		return Value{Kind: KBool, B: l.equal(r)}, nil
	case "!=":
		return Value{Kind: KBool, B: !l.equal(r)}, nil
	}
	var b bool
	switch e.Name {
	case "<":
		b = l.I < r.I
	case "<=":
		b = l.I <= r.I
	case ">":
		b = l.I > r.I
	case ">=":
		b = l.I >= r.I
	}
	return Value{Kind: KBool, B: b}, nil
}

// arithmetic applies an int operator and refuses a result outside the exact range.
func arithmetic(op string, a, b int64) (Value, error) {
	var r int64
	switch op {
	case "+":
		r = a + b
	case "-":
		r = a - b
	case "*":
		if a != 0 && (abs(b) > maxInt/abs(a)) {
			return Value{}, ErrRange
		}
		r = a * b
	}
	if abs(r) > maxInt {
		return Value{}, ErrRange
	}
	return Value{Kind: KInt, I: r}, nil
}

func abs(x int64) int64 {
	if x < 0 {
		return -x
	}
	return x
}

func (ev *evaluator) fields(e *Expr, env *frame, into Value) (Value, error) {
	into.Names = e.Names
	for _, k := range e.Kids {
		v, err := ev.eval(k, env)
		if err != nil {
			return Value{}, err
		}
		into.Vals = append(into.Vals, v)
	}
	return into, nil
}

func (ev *evaluator) match(e *Expr, env *frame) (Value, error) {
	scrutinee, err := ev.eval(e.Kids[0], env)
	if err != nil {
		return Value{}, err
	}
	for _, arm := range e.Arms {
		if arm.Ctor != scrutinee.Ctor {
			continue
		}
		for i, name := range arm.Vars {
			env = &frame{name: name, val: scrutinee.field(arm.Fields[i]), up: env}
		}
		return ev.eval(arm.Body, env)
	}
	panic("gen: no arm for constructor " + scrutinee.Ctor + " in a match that validated")
}

func (ev *evaluator) call(e *Expr, env *frame) (Value, error) {
	fn := ev.funcs[e.Name]
	var inner *frame
	for i, k := range e.Kids {
		v, err := ev.eval(k, env)
		if err != nil {
			return Value{}, err
		}
		inner = &frame{name: fn.Params[i].Name, val: v, up: inner}
	}
	if fn.Claim != nil {
		return ev.lemmaCall(fn, inner)
	}
	if err := ev.demandHolds(fn, inner); err != nil {
		return Value{}, err
	}
	return ev.eval(fn.Body, inner)
}

// apply evaluates the function value, then the arguments, and runs the function.
func (ev *evaluator) apply(e *Expr, env *frame) (Value, error) {
	head, err := ev.eval(e.Kids[0], env)
	if err != nil {
		return Value{}, err
	}
	args, err := ev.arguments(e.Kids[1:], env)
	if err != nil {
		return Value{}, err
	}
	c := head.Fn
	ev.applied[c.node] = true
	if c.node.Tag == NLam {
		inner := c.env
		for i, name := range c.node.Names {
			inner = &frame{name: name, val: args[i], up: inner}
		}
		return ev.eval(c.node.Kids[0], inner)
	}
	// A capture runs its function with the held arguments and the one argument
	// the call passes, which stands at the hole.
	hole := int(c.node.Int)
	all := append(append(append([]Value(nil), c.held[:hole]...), args[0]), c.held[hole:]...)
	fn := ev.funcs[c.node.Name]
	var inner *frame
	for i, v := range all {
		inner = &frame{name: fn.Params[i].Name, val: v, up: inner}
	}
	return ev.eval(fn.Body, inner)
}

func (ev *evaluator) arguments(kids []*Expr, env *frame) ([]Value, error) {
	values := make([]Value, len(kids))
	for i, k := range kids {
		v, err := ev.eval(k, env)
		if err != nil {
			return nil, err
		}
		values[i] = v
	}
	return values, nil
}

// do runs the steps in order. The first failure ends the block; the lines printed
// before it stay.
func (ev *evaluator) do(e *Expr, env *frame) (Value, error) {
	var lines []string
	var last *Outcome
	for _, s := range e.Steps {
		v, err := ev.eval(s.Expr, env)
		if err != nil {
			return Value{}, err
		}
		lines = append(lines, v.Eff.Lines...)
		if v.Eff.Failed {
			return Value{Kind: KEff, Eff: &Outcome{Lines: lines, Failed: true, Tag: v.Eff.Tag, Why: v.Eff.Why}}, nil
		}
		if s.Bind != "" {
			env = &frame{name: s.Bind, val: v.Eff.Val, up: env}
		}
		last = v.Eff
	}
	return Value{Kind: KEff, Eff: &Outcome{Lines: lines, Val: last.Val}}, nil
}

// catch runs the guarded effect. A failure runs the first arm that handles its tag,
// and the lines the guarded effect printed before it failed stay. A tag no arm
// handles passes through as the failure of the whole.
func (ev *evaluator) catch(e *Expr, env *frame) (Value, error) {
	inner, err := ev.eval(e.Kids[0], env)
	if err != nil || !inner.Eff.Failed {
		return inner, err
	}
	for _, arm := range e.Arms {
		if !arm.isRest() && !slices.Contains(arm.Tags, inner.Eff.Tag) {
			continue
		}
		scope := env
		if len(arm.Tags) == 1 {
			scope = &frame{name: arm.Vars[0], val: Value{Kind: KStr, S: inner.Eff.Why}, up: env}
		}
		handler, err := ev.eval(arm.Body, scope)
		if err != nil {
			return Value{}, err
		}
		merged := *handler.Eff
		merged.Lines = append(append([]string(nil), inner.Eff.Lines...), handler.Eff.Lines...)
		return Value{Kind: KEff, Eff: &merged}, nil
	}
	return inner, nil
}

// service runs a call of a service member: the body of the layer that supplies the
// service, with the arguments bound to the member's parameters. A provide around
// main beats the default on the declaration.
func (ev *evaluator) service(e *Expr, env *frame) (Value, error) {
	s := ev.services[e.Name]
	i, member, _ := s.member(e.Bind)
	var inner *frame
	for j, k := range e.Kids {
		v, err := ev.eval(k, env)
		if err != nil {
			return Value{}, err
		}
		inner = &frame{name: member.Params[j].Name, val: v, up: inner}
	}
	v, err := ev.eval(s.implementation()[i], inner)
	return Value{Kind: KEff, Eff: &Outcome{Val: v}}, err
}

func (v Value) field(name string) Value {
	for i, n := range v.Names {
		if n == name {
			return v.Vals[i]
		}
	}
	panic("gen: no field " + name + " in a value that validated")
}

func (v Value) equal(o Value) bool {
	switch v.Kind {
	case KInt:
		return v.I == o.I
	case KBool:
		return v.B == o.B
	}
	return v.S == o.S
}

// outLine is the line a host out call records. The host in the oracle formats each
// call the same way: a letter for the method, a space, and the value.
func outLine(method string, v Value) string {
	switch method {
	case "putInt":
		return "i " + strconv.FormatInt(v.I, 10)
	case "putBool":
		return "b " + strconv.FormatBool(v.B)
	}
	return "s " + v.S
}
