package gen

// The programs print what they compute through a service, so the host formats every
// leaf value itself and the Quill side needs no int-to-string function. A value of a
// record type prints its fields in order, a value of a data type prints its
// constructor name and then its fields, and an entry that may fail prints "failed"
// and the message.

var printed = EffT("", UnitT())

// showFunc is the function that prints a value of d.
func (g *generator) showFunc(d Data) *Func {
	self := showName(d.Name)
	f := &Func{Name: self, Params: []Param{{Name: "p0", Type: DataT(d.Name)}}, Result: printed, Out: true}
	match := mk(NMatch, printed, mk(NVar, DataT(d.Name)).named("p0"))
	for _, c := range d.Ctors {
		arm, _ := g.armFor(c, scope{})
		steps := []*Expr{printText(c.Name)}
		for i, field := range c.Fields {
			steps = append(steps, show(mk(NVar, field.Type).named(arm.Vars[i]), g.fresh))
		}
		arm.Body = sequence(steps)
		match.Arms = append(match.Arms, arm)
	}
	f.Body = match
	return f
}

func showName(data string) string { return "show" + data }

// show returns the effect that prints x.
func show(x *Expr, fresh func() string) *Expr {
	switch x.Type.Kind {
	case KInt:
		return mk(NOut, printed, x).named("putInt")
	case KBool:
		return mk(NOut, printed, x).named("putBool")
	case KStr:
		return mk(NOut, printed, x).named("putStr")
	case KData:
		return mk(NCall, printed, x).named(showName(x.Type.Name))
	}
	// A record is bound once, so a computed value is evaluated once.
	name := fresh()
	var steps []*Expr
	for _, f := range x.Type.Fields {
		access := mk(NField, f.Type, mk(NVar, x.Type).named(name)).named(f.Name)
		steps = append(steps, show(access, fresh))
	}
	let := mk(NLet, printed, x, sequence(steps))
	let.Bind = name
	return let
}

func printText(s string) *Expr {
	text := mk(NStrLit, StrT())
	text.Str = s
	return mk(NOut, printed, text).named("putStr")
}

// sequence runs steps in order; one step needs no block.
func sequence(steps []*Expr) *Expr {
	if len(steps) == 1 {
		return steps[0]
	}
	do := mk(NDo, printed)
	for _, s := range steps {
		do.Steps = append(do.Steps, Step{Expr: s})
	}
	return do
}

// observe is the main step that prints an entry. An entry that may fail runs inside
// a catch whose handler prints the message, so main itself cannot fail.
func observe(e *Entry, fresh func() string) *Expr {
	counter := 0
	local := func() string { counter++; return "o" + e.Name + string(rune('a'+counter)) }
	if e.Type.Kind != KEff {
		return show(mk(NVar, e.Type).named(e.Name), local)
	}
	v := fresh()
	run := mk(NDo, EffT(e.Type.Err, UnitT()))
	run.Steps = []Step{
		{Bind: v, Expr: mk(NVar, e.Type).named(e.Name)},
		{Expr: show(mk(NVar, *e.Type.Elem).named(v), local)},
	}
	if e.Type.Err == "" {
		run.Type, run.Want = printed, printed
		return run
	}
	w := fresh()
	catch := mk(NCatch, printed, run, sequence([]*Expr{printText("failed"), mk(NOut, printed, mk(NVar, StrT()).named(w)).named("putStr")}))
	catch.Name, catch.Bind = ErrTag, w
	return catch
}
