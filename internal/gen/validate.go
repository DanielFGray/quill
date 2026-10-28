package gen

import "fmt"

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
	v := &validator{p: p}
	for i, f := range p.Funcs {
		v.callable, v.self = p.Funcs[:i], f
		env := scope{}
		for _, param := range f.Params {
			env = env.with(param.Name, param.Type)
		}
		v.sub = map[string]bool{}
		if err := v.check(f.Body, f.Result, env); err != nil {
			return fmt.Errorf("func %s: %w", f.Name, err)
		}
	}
	v.callable, v.self = p.Funcs, nil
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
		if err := v.check(m, EffT("", UnitT()), env); err != nil {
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

func (v *validator) check(e *Expr, want Type, env scope) error {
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
		if !Equal(t, want) {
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
		return firstError(need(e.Kids[0], BoolT(), env), need(e.Kids[1], want, env), need(e.Kids[2], want, env))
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
		if !isSimple(e.Kids[0].Type) {
			return fmt.Errorf("let binds %s", e.Kids[0].Type)
		}
		return firstError(need(e.Kids[0], e.Kids[0].Type, env), need(e.Kids[1], want, env.with(e.Bind, e.Kids[0].Type)))
	case NOk:
		if err := firstError(expectKind(e, want, KEff), arity(1)); err != nil {
			return err
		}
		return need(e.Kids[0], *want.Elem, env)
	case NFail:
		if err := firstError(expectKind(e, want, KEff), arity(1)); err != nil {
			return err
		}
		if e.Name != ErrTag || want.Err != ErrTag {
			return fmt.Errorf("fail of %q in an effect that may fail with %q", e.Name, want.Err)
		}
		return need(e.Kids[0], StrT(), env)
	case NDo:
		return v.checkDo(e, want, env)
	case NCatch:
		if err := firstError(expectKind(e, want, KEff), arity(2)); err != nil {
			return err
		}
		if e.Name != ErrTag {
			return fmt.Errorf("catch of tag %q", e.Name)
		}
		if !raises(e.Kids[0]) {
			return fmt.Errorf("catch of an effect whose error row has no %s (the checker rejects a handler for a tag the guarded effect cannot raise)", ErrTag)
		}
		return firstError(
			need(e.Kids[0], EffT(ErrTag, *want.Elem), env),
			need(e.Kids[1], want, env.with(e.Bind, StrT())))
	case NOut:
		argument, known := outMethods[e.Name]
		if err := firstError(expectKind(e, want, KEff), arity(1)); err != nil {
			return err
		}
		if !known || want.Err != "" || want.Elem.Kind != KUnit {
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
	return firstError(v.check(e.Kids[0], operand, env), v.check(e.Kids[1], operand, env))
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
		if err := v.check(e.Kids[i], field.Type, env); err != nil {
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
	if !Equal(fn.Result, want) {
		return fmt.Errorf("%s returns %s, and its context requires %s", e.Name, fn.Result, want)
	}
	for i, k := range e.Kids {
		if err := v.check(k, fn.Params[i].Type, env); err != nil {
			return err
		}
	}
	return nil
}

// checkDo requires every step to be an effect whose error is none or the block's
// own, the last step to have exactly the block's type, and each bound name to take
// its step's success type.
func (v *validator) checkDo(e *Expr, want Type, env scope) error {
	if want.Kind != KEff || len(e.Steps) == 0 {
		return fmt.Errorf("do block of %d steps where %s is required", len(e.Steps), want)
	}
	raises := false
	for i, s := range e.Steps {
		t := s.Expr.Type
		raises = raises || (want.Err != "" && t.Kind == KEff && t.Err == want.Err)
		last := i == len(e.Steps)-1
		switch {
		case t.Kind != KEff:
			return fmt.Errorf("do step %d has type %s", i, t)
		case last && (t.Err != "" && t.Err != want.Err || !Equal(*t.Elem, *want.Elem)):
			return fmt.Errorf("last do step has type %s, and the block requires %s", t, want)
		case !last && t.Err != "" && t.Err != want.Err:
			return fmt.Errorf("do step %d may fail with %q, and the block with %q", i, t.Err, want.Err)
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
	if want.Err != "" && !raises {
		return fmt.Errorf("a do block that may fail with %q has no step that does", want.Err)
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
type scope struct{ names []binding }

type binding struct {
	name string
	typ  Type
}

func (s scope) with(name string, t Type) scope {
	return scope{names: append(append([]binding(nil), s.names...), binding{name, t})}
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

// raises reports whether the effect e has ErrTag in its error row as the checker
// infers it. grammar.md S5 states the rule: an Effect arm must be an
// inhabitant of the scrutinee, so a handler for a tag the guarded effect cannot raise
// is an error. (design.md has no entry for it.) The type a position requires is not enough: ok(x) can be used where an
// effect that may fail is required, yet its own row is empty, and a handler for a
// tag the guarded effect cannot raise is an error (S5). A function, an entry or a
// fail raises by its declared or written type; the other forms join their parts.
func raises(e *Expr) bool {
	switch e.Tag {
	case NFail:
		return true
	case NVar, NCall:
		return e.Type.Kind == KEff && e.Type.Err != ""
	case NIf, NMatchBool:
		return raises(e.Kids[1]) || raises(e.Kids[2])
	case NLet:
		return raises(e.Kids[1])
	case NCatch:
		return raises(e.Kids[1])
	case NMatch:
		for _, a := range e.Arms {
			if raises(a.Body) {
				return true
			}
		}
	case NDo:
		for _, s := range e.Steps {
			if raises(s.Expr) {
				return true
			}
		}
	}
	return false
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
	use := func(where string, t Type) error {
		if name, ok := undeclaredData(t, known); ok {
			return fmt.Errorf("%s names data type %s, which is not declared", where, name)
		}
		return nil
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
	for _, e := range p.Entries {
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
	if t.Elem != nil {
		return undeclaredData(*t.Elem, known)
	}
	return "", false
}
