package gen

// The programs print what they compute through a service, so the host formats every
// leaf value itself and the Quill side needs no int-to-string function. A value of a
// record type prints its fields in order, a value of a data type prints its
// constructor name and then its fields, and an entry that may fail prints "failed"
// and the message.

// printed is the type of an effect that prints: it needs out and cannot fail.
var printed = EffT(nil, UnitT()).Needing("out")

// showFunc is the function that prints a value of d.
func (g *generator) showFunc(d Data) *Func {
	self := showName(d.Name)
	f := &Func{Name: self, Params: []Param{{Name: "p0", Type: DataT(d.Name)}}, Result: printed}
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
	return mkLet(printed, name, x, sequence(steps))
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
// a catch with an arm for each tag of its row that prints the tag and the message,
// so main itself cannot fail and the arm that ran shows.
func observe(e *Entry, fresh func() string) *Expr {
	reqs := tagSet(append([]string{"out"}, e.Type.Reqs...)...)
	counter := 0
	local := func() string { counter++; return "o" + e.Name + string(rune('a'+counter)) }
	if e.Type.Kind != KEff {
		return show(mk(NVar, e.Type).named(e.Name), local)
	}
	v := fresh()
	run := mk(NDo, EffT(e.Type.Errs, UnitT()).Needing(reqs...))
	run.Steps = []Step{
		{Bind: v, Expr: mk(NVar, e.Type).named(e.Name)},
		{Expr: show(mk(NVar, *e.Type.Elem).named(v), local)},
	}
	main := printed.Needing(reqs...)
	if len(e.Type.Errs) == 0 {
		run.Type, run.Want = main, main
		return run
	}
	catch := mk(NCatch, main, run)
	for _, tag := range e.Type.Errs {
		w := fresh()
		report := sequence([]*Expr{printText("failed"), printText(tag), mk(NOut, printed, mk(NVar, StrT()).named(w)).named("putStr")})
		report.retype(printed, main)
		catch.Arms = append(catch.Arms, tagArm([]string{tag}, w, report))
	}
	return catch
}

// tagArm is the arm of a catch that handles the whole tags. One tag binds the
// message to bind; several tags (an or-pattern) bind nothing.
func tagArm(tags []string, bind string, body *Expr) Arm {
	arm := Arm{Tags: tags, Body: body}
	if len(tags) == 1 {
		arm.Fields, arm.Vars = []string{"why"}, []string{bind}
	}
	return arm
}
