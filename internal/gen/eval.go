package gen

import (
	"errors"
	"fmt"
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
}

// Outcome is what running an effect yields: the lines it printed, and either its
// result or the message it failed with.
type Outcome struct {
	Lines  []string
	Failed bool
	Why    string
	Val    Value
}

// Evaluate runs the program and returns the lines its main prints, in order.
func (p *Program) Evaluate() ([]string, error) {
	ev := &evaluator{funcs: map[string]*Func{}, fuel: fuelSize}
	for _, f := range p.Funcs {
		ev.funcs[f.Name] = f
	}
	var globals *frame
	for _, e := range p.Entries {
		v, err := ev.eval(e.Body, nil)
		if err != nil {
			return nil, err
		}
		globals = &frame{name: e.Name, val: v, up: globals}
	}
	var lines []string
	for _, step := range p.Main {
		v, err := ev.eval(step, globals)
		if err != nil {
			return nil, err
		}
		if v.Eff.Failed {
			return nil, fmt.Errorf("gen: main failed with %q, and a generated main cannot fail", v.Eff.Why)
		}
		lines = append(lines, v.Eff.Lines...)
	}
	return lines, nil
}

type evaluator struct {
	funcs map[string]*Func
	fuel  int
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
		return Value{Kind: KEff, Eff: &Outcome{Failed: true, Why: v.S}}, err
	case NDo:
		return ev.do(e, env)
	case NCatch:
		return ev.catch(e, env)
	case NOut:
		v, err := ev.eval(e.Kids[0], env)
		return Value{Kind: KEff, Eff: &Outcome{Lines: []string{outLine(e.Name, v)}, Val: Value{Kind: KUnit}}}, err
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
	return ev.eval(fn.Body, inner)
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
			return Value{Kind: KEff, Eff: &Outcome{Lines: lines, Failed: true, Why: v.Eff.Why}}, nil
		}
		if s.Bind != "" {
			env = &frame{name: s.Bind, val: v.Eff.Val, up: env}
		}
		last = v.Eff
	}
	return Value{Kind: KEff, Eff: &Outcome{Lines: lines, Val: last.Val}}, nil
}

// catch runs the guarded effect. A failure runs the handler with the message, and
// the lines the guarded effect printed before it failed stay.
func (ev *evaluator) catch(e *Expr, env *frame) (Value, error) {
	inner, err := ev.eval(e.Kids[0], env)
	if err != nil || !inner.Eff.Failed {
		return inner, err
	}
	handler, err := ev.eval(e.Kids[1], &frame{name: e.Bind, val: Value{Kind: KStr, S: inner.Eff.Why}, up: env})
	if err != nil {
		return Value{}, err
	}
	merged := *handler.Eff
	merged.Lines = append(append([]string(nil), inner.Eff.Lines...), handler.Eff.Lines...)
	return Value{Kind: KEff, Eff: &merged}, nil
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
