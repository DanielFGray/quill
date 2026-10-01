// Package checker infers expression types and checks static program rules.
package checker

import (
	"fmt"
	"slices"

	"quill/internal/syntax"
	"quill/internal/types"
)

// Expr is a checked expression. It deliberately has its own nodes so inference
// never writes into the parser's tree.
type Expr interface{ Info() *ExprInfo }
type ExprInfo struct {
	Span syntax.Span
	Type types.Type
}

func (e *ExprInfo) Info() *ExprInfo { return e }

type Name struct {
	ExprInfo
	Text string
}
type Literal struct {
	ExprInfo
	Value string
}
type Lambda struct {
	ExprInfo
	Parameter string
	Body      Expr
}
type Call struct {
	ExprInfo
	Function  Expr
	Arguments []Expr
}
type Construct struct {
	ExprInfo
	Constructor string
	Fields      map[string]Expr
}
type Select struct {
	ExprInfo
	Value Expr
	Field string
}
type Unary struct {
	ExprInfo
	Operator syntax.Kind
	Operand  Expr
}
type Binary struct {
	ExprInfo
	Operator    syntax.Kind
	Left, Right Expr
}
type Match struct {
	ExprInfo
	Value Expr
	Arms  []Arm
}
type Arm struct {
	Pattern syntax.Pattern
	Body    Expr
}
type Do struct {
	ExprInfo
	Steps []Step
}
type Step struct {
	Name  string
	Value Expr
}

type Binding struct {
	Name  string
	Type  types.Type
	Value Expr
}
type Program struct {
	Bindings []Binding
	Main     *Binding
}
type Diagnostic struct {
	File        string
	Span        syntax.Span
	Name        string
	Left, Right types.Type
	Message     string
}

func (d Diagnostic) Error() string {
	msg := d.Message
	if d.Left != nil || d.Right != nil {
		msg += ": " + types.Print(d.Left) + " and " + types.Print(d.Right)
	}
	return fmt.Sprintf("%s:%d:%d: %s", d.File, d.Span.Start.Line, d.Span.Start.Column, msg)
}

type constructor struct {
	typ    types.Type
	fields map[string]types.Type
	parent string
}
type Checker struct {
	file         string
	u            *types.Unifier
	fresh        int
	env          map[string]types.Type
	constructors map[string]constructor
	typeParams   map[string][]types.Param
	names        map[string]bool
	signatures   map[string]types.Type
	unionMembers map[string][]string
	diagnostics  []Diagnostic
}

// Check checks a parsed file and returns a separate tree containing inferred types.
func Check(file *syntax.File) (*Program, []Diagnostic) {
	c := &Checker{file: file.Name, u: types.New(), env: map[string]types.Type{}, constructors: map[string]constructor{}, typeParams: map[string][]types.Param{}, names: map[string]bool{}, signatures: map[string]types.Type{}, unionMembers: map[string][]string{}}
	c.installBuiltins()
	return c.check(file)
}
func (c *Checker) freshType() types.Var {
	c.fresh++
	return types.Var{Name: fmt.Sprintf("%s/check/t%d", c.file, c.fresh), Level: 1}
}
func (c *Checker) freshRow() types.RowVar {
	c.fresh++
	return types.RowVar{Name: fmt.Sprintf("%s/check/r%d", c.file, c.fresh), Level: 1}
}
func (c *Checker) report(span syntax.Span, name, message string, left, right types.Type) {
	c.diagnostics = append(c.diagnostics, Diagnostic{File: c.file, Span: span, Name: name, Message: message, Left: left, Right: right})
}
func (c *Checker) unify(span syntax.Span, name string, a, b types.Type) bool {
	if err := c.u.Unify(a, b); err != nil {
		left, right := a, b
		if m, ok := err.(*types.MismatchError); ok {
			left, right = m.Left, m.Right
		}
		c.report(span, name, err.Error(), left, right)
		return false
	}
	return true
}
func (c *Checker) installBuiltins() {
	for _, n := range []string{"succeed", "fail"} {
		a := c.freshType()
		e := types.Type(a)
		result := types.Type(types.Apply{Con: types.Effect, Args: []types.Type{types.RowEmpty{}, types.RowEmpty{}, types.RowEmpty{}}})
		if n == "succeed" {
			result = types.Apply{Con: types.Effect, Args: []types.Type{a, types.RowEmpty{}, types.RowEmpty{}}}
		} else {
			result = types.Apply{Con: types.Effect, Args: []types.Type{types.RowEmpty{}, a, types.RowEmpty{}}}
		}
		_ = e
		c.env[n] = types.Arrow(a, result)
	}
	for _, n := range []string{"true", "false"} {
		c.env[n] = types.Apply{Con: types.NewCon("bool")}
	}
}
func (c *Checker) check(file *syntax.File) (*Program, []Diagnostic) {
	// First pass installs names and constructor shapes, allowing forward references.
	for _, d := range file.Declarations {
		switch d := d.(type) {
		case *syntax.TypeDecl:
			c.declare(d.Name, d.Span)
			c.typeParams[d.Name] = d.Params
		case *syntax.ErrorDecl:
			c.declare(d.Name, d.Span)
		case *syntax.ValueDecl:
			c.declare(d.Name, d.Span)
		case *syntax.RecDecl:
			c.declare(d.Name, d.Span)
		case *syntax.MainDecl:
			c.declare("main", d.Span)
		case *syntax.ForeignDecl:
			c.declare(d.Name, d.Span)
		case *syntax.TypeSig:
			c.signatures[d.Name] = d.Type
		}
	}
	// Bind every value before inference so declarations can refer forward.
	for _, d := range file.Declarations {
		switch d := d.(type) {
		case *syntax.ValueDecl:
			t := d.Type
			if sig, ok := c.signatures[d.Name]; ok {
				t = sig
			}
			c.env[d.Name] = t
		case *syntax.RecDecl:
			t := d.Type
			if sig, ok := c.signatures[d.Name]; ok {
				t = sig
			}
			c.env[d.Name] = t
		case *syntax.MainDecl:
			c.env["main"] = d.Type
		case *syntax.ForeignDecl:
			c.env[d.Name] = foreignType(d.Name, d.Type)
		}
	}
	for _, d := range file.Declarations {
		switch d := d.(type) {
		case *syntax.TypeDecl:
			con := types.NewCon(d.Name, d.Params...)
			app := types.Apply{Con: con}
			if len(d.Params) > 0 {
				app.Args = make([]types.Type, len(d.Params))
				for i, p := range d.Params {
					app.Args[i] = types.Var{Name: "rigid/" + d.Name + "/" + p.Name, Level: -1}
				}
			}
			members := make([]string, 0, len(d.Constructors))
			for _, ctor := range d.Constructors {
				fields := map[string]types.Type{}
				for _, f := range ctor.Fields {
					fields[f.Name] = c.rigid(f.Type, d.Name, d.Params)
				}
				ct := types.Type(app)
				if len(ctor.Fields) > 0 {
					entries := make([]types.Entry, 0, len(ctor.Fields))
					for _, f := range ctor.Fields {
						entries = append(entries, types.Entry{Label: f.Name, Type: fields[f.Name]})
					}
					ct = types.Arrow(types.Record(entries...), ct)
				}
				c.constructors[ctor.Name] = constructor{typ: ct, fields: fields, parent: d.Name}
				c.env[ctor.Name] = ct
				members = append(members, ctor.Name)
			}
			c.unionMembers[types.Print(app)] = members
		case *syntax.ErrorDecl:
			fields := map[string]types.Type{}
			row := types.Type(types.RowEmpty{})
			for i := len(d.Fields) - 1; i >= 0; i-- {
				f := d.Fields[i]
				fields[f.Name] = f.Type
				row = types.Member(f.Name, f.Type, row)
			}
			errType := types.Type(types.Apply{Con: types.NewCon(d.Name)})
			if len(d.Fields) > 0 {
				entries := []types.Entry{}
				for _, f := range d.Fields {
					entries = append(entries, types.Entry{Label: f.Name, Type: f.Type})
				}
				errType = types.Arrow(types.Record(entries...), errType)
			}
			c.constructors[d.Name] = constructor{typ: errType, fields: fields, parent: d.Name}
			c.env[d.Name] = errType
			_ = row
		}
	}
	program := &Program{}
	// Deferred union syntax is checked before declarations consume its type variables.
	for _, u := range file.Unions {
		members := []string{}
		var tail types.Type = types.RowEmpty{}
		rowVars := 0
		valid := true
		for _, m := range u.Members {
			switch x := m.(type) {
			case types.Apply:
				members = append(members, x.Con.Name)
			case types.RowVar:
				rowVars++
				if rowVars > 1 {
					valid = false
				}
				tail = x
			default:
				valid = false
			}
		}
		for i, name := range members {
			if _, ok := c.constructors[name]; !ok {
				valid = false
			}
			for _, prior := range members[:i] {
				if prior == name {
					valid = false
				}
			}
		}
		if !valid {
			c.report(u.Span, "S13", "union members must be named cases or one row variable", nil, nil)
		}
		c.unify(u.Span, "S13", u.Result, makeUnion(members, tail))
	}
	for _, d := range file.Declarations {
		switch d := d.(type) {
		case *syntax.TypeSig:
			continue
		case *syntax.TypeDecl, *syntax.ErrorDecl:
			continue
		case *syntax.ForeignDecl:
			if !c.validForeign(d.Type) {
				c.report(d.Span, d.Name, "S9: foreign type must contain one capability record of functions", nil, nil)
			}
			t := foreignType(d.Name, d.Type)
			c.env[d.Name] = t
			program.Bindings = append(program.Bindings, Binding{Name: d.Name, Type: t})
		case *syntax.ValueDecl:
			t := d.Type
			if sig, ok := c.signatures[d.Name]; ok {
				t = sig
			}
			e := c.infer(d.Body, nil)
			c.unify(d.Span, d.Name, t, e.Info().Type)
			t = c.u.Resolve(t)
			c.env[d.Name] = t
			program.Bindings = append(program.Bindings, Binding{Name: d.Name, Type: t, Value: e})
		case *syntax.RecDecl:
			t := d.Type
			if sig, ok := c.signatures[d.Name]; ok {
				t = sig
			}
			e := c.infer(d.Body, nil)
			c.unify(d.Span, d.Name, t, e.Info().Type)
			t = c.u.Resolve(t)
			c.env[d.Name] = t
			program.Bindings = append(program.Bindings, Binding{Name: d.Name, Type: t, Value: e})
		case *syntax.MainDecl:
			t := d.Type
			c.env["main"] = t
			e := c.infer(d.Body, nil)
			c.unify(d.Span, "main", t, e.Info().Type)
			t = c.u.Resolve(t)
			if a, ok := t.(types.Apply); ok && a.Con.Name == "Effect" && len(a.Args) == 3 {
				if !types.Equal(c.u.Resolve(a.Args[1]), types.RowEmpty{}) {
					c.report(d.Span, "main", "S4: main leaves a typed error unhandled", c.u.Resolve(a.Args[1]), types.RowEmpty{})
				}
			} else {
				c.report(d.Span, "main", "S4: main must have an Effect type", t, nil)
			}
			b := Binding{Name: "main", Type: c.u.Resolve(t), Value: e}
			program.Main = &b
		}
	}
	return program, c.diagnostics
}

func foreignType(name string, declared types.Type) types.Type {
	var domains []types.Type
	cur := declared
	for {
		f, ok := cur.(types.Func)
		if !ok {
			break
		}
		domains = append(domains, f.Domain())
		cur = f.Codomain()
	}
	capRow, ok := cur.(types.RowExtend)
	if !ok {
		return declared
	}
	surface, ok := capRow.Value().(types.RowExtend)
	if !ok {
		return declared
	}
	for {
		if surface.Label == name {
			if f, ok := surface.Value().(types.Func); ok {
				var result types.Type = types.Apply{Con: types.Effect, Args: []types.Type{f.Codomain(), types.RowEmpty{}, capRow}}
				for i := len(domains) - 1; i >= 0; i-- {
					result = types.Arrow(domains[i], result)
				}
				return result
			}
		}
		tail, ok := surface.Tail().(types.RowExtend)
		if !ok {
			break
		}
		surface = tail
	}
	return declared
}
func (c *Checker) declare(name string, span syntax.Span) {
	if c.names[name] {
		c.report(span, name, "S7: duplicate declaration", nil, nil)
	}
	c.names[name] = true
}
func (c *Checker) rigid(t types.Type, owner string, params []types.Param) types.Type {
	if v, ok := t.(types.Var); ok {
		for _, p := range params {
			if v.Name == c.file+"/annotation/" {
				_ = p
			}
			if p.Name != "" && containsVarText(v.Name, p.Name) {
				return types.Var{Name: "rigid/" + owner + "/" + p.Name, Level: -1}
			}
		}
	}
	switch x := t.(type) {
	case types.Apply:
		for i, a := range x.Args {
			x.Args[i] = c.rigid(a, owner, params)
		}
		return x
	case types.Func:
		return types.Arrow(c.rigid(x.Domain(), owner, params), c.rigid(x.Codomain(), owner, params))
	case types.RowExtend:
		return types.Member(x.Label, c.rigid(x.Value(), owner, params), c.rigid(x.Tail(), owner, params))
	case types.RowCase:
		return types.Case(x.Label, c.rigid(x.Value(), owner, params), c.rigid(x.Tail(), owner, params))
	}
	return t
}
func containsVarText(name, p string) bool { return len(name) >= len(p) && name[len(name)-len(p):] == p }
func makeUnion(names []string, tail types.Type) types.Type {
	row := tail
	for i := len(names) - 1; i >= 0; i-- {
		name := names[i]
		row = types.Case(name, types.Apply{Con: types.NewCon(name)}, row)
	}
	return row
}
func (c *Checker) validForeign(t types.Type) bool {
	cur := t
	for {
		f, ok := cur.(types.Func)
		if !ok {
			break
		}
		cur = f.Codomain()
	}
	row, ok := cur.(types.RowExtend)
	if !ok {
		return false
	}
	if _, ok := row.Tail().(types.RowEmpty); !ok {
		return false
	}
	inner, ok := row.Value().(types.RowExtend)
	if !ok {
		return false
	}
	for {
		if _, ok := inner.Value().(types.Func); !ok {
			return false
		}
		tail, ok := inner.Tail().(types.RowExtend)
		if !ok {
			_, end := inner.Tail().(types.RowEmpty)
			return end
		}
		inner = tail
	}
}

func (c *Checker) infer(x syntax.Expr, local map[string]types.Type) Expr {
	info := func(t types.Type) ExprInfo { return ExprInfo{Span: x.Info().Span, Type: t} }
	switch n := x.(type) {
	case *syntax.Literal:
		return &Literal{ExprInfo: info(n.Type), Value: n.Value}
	case *syntax.Name:
		if n.Kind == syntax.UpperName {
			if con, ok := c.constructors[n.Text]; ok {
				return &Name{ExprInfo: info(c.u.Instantiate(con.typ)), Text: n.Text}
			}
		}
		if local != nil {
			if t, ok := local[n.Text]; ok {
				return &Name{ExprInfo: info(t), Text: n.Text}
			}
		}
		if t, ok := c.env[n.Text]; ok {
			if _, isCon := c.constructors[n.Text]; !isCon {
				t = c.u.Instantiate(t)
			}
			return &Name{ExprInfo: info(t), Text: n.Text}
		}
		c.report(n.Span, n.Text, "unbound name", nil, nil)
		return &Name{ExprInfo: info(c.freshType()), Text: n.Text}
	case *syntax.Lambda:
		t := n.Parameter.Type
		child := copyEnv(local)
		child[n.Parameter.Name] = t
		body := c.infer(n.Body, child)
		return &Lambda{ExprInfo: info(types.Arrow(t, body.Info().Type)), Parameter: n.Parameter.Name, Body: body}
	case *syntax.Call:
		fn := c.infer(n.Function, local)
		if named, ok := n.Function.(*syntax.Name); ok && (named.Text == "succeed" || named.Text == "fail") && len(n.Arguments) == 1 {
			arg := c.infer(n.Arguments[0], local)
			if named.Text == "succeed" {
				return &Call{ExprInfo: info(effect(arg.Info().Type, types.RowEmpty{}, types.RowEmpty{})), Function: fn, Arguments: []Expr{arg}}
			}
			label := "unknown"
			if cn, ok := n.Arguments[0].(*syntax.Construct); ok {
				if nn, ok := cn.Constructor.(*syntax.Name); ok {
					label = nn.Text
				}
			}
			return &Call{ExprInfo: info(effect(types.RowEmpty{}, types.Case(label, types.Apply{Con: types.NewCon(label)}, types.RowEmpty{}), types.RowEmpty{})), Function: fn, Arguments: []Expr{arg}}
		}
		args := make([]Expr, 0, len(n.Arguments))
		result := fn.Info().Type
		for _, arg := range n.Arguments {
			av := c.infer(arg, local)
			args = append(args, av)
			out := c.freshType()
			c.unify(arg.Info().Span, "call", result, types.Arrow(av.Info().Type, out))
			result = out
		}
		return &Call{ExprInfo: info(result), Function: fn, Arguments: args}
	case *syntax.Construct:
		name, ok := n.Constructor.(*syntax.Name)
		if !ok {
			c.report(n.Span, "construct", "constructor expected", nil, nil)
			return &Construct{ExprInfo: info(c.freshType())}
		}
		con, ok := c.constructors[name.Text]
		if !ok {
			c.report(n.Span, name.Text, "unknown constructor", nil, nil)
			return &Construct{ExprInfo: info(c.freshType())}
		}
		fields := map[string]Expr{}
		result := c.u.Instantiate(con.typ)
		if f, ok := result.(types.Func); ok {
			payload := types.Type(types.RowEmpty{})
			if len(n.Fields) > 0 {
				entries := []types.Entry{}
				for _, pf := range n.Fields {
					entries = append(entries, types.Entry{Label: pf.Name, Type: con.fields[pf.Name]})
				}
				payload = types.Record(entries...)
			}
			c.unify(n.Span, name.Text, f.Domain(), payload)
			result = f.Codomain()
		}
		for _, f := range n.Fields {
			v := c.infer(f.Value, local)
			fields[f.Name] = v
			ft := fieldType(con.fields, f.Name)
			if ft == nil {
				c.report(f.Span, f.Name, "unknown constructor field", nil, nil)
			} else {
				c.unify(f.Span, f.Name, ft, v.Info().Type)
			}
		}
		return &Construct{ExprInfo: info(result), Constructor: name.Text, Fields: fields}
	case *syntax.Select:
		v := c.infer(n.Value, local)
		var out types.Type = c.freshType()
		resolved := c.u.Resolve(v.Info().Type)
		if app, ok := resolved.(types.Apply); ok {
			var found *constructor
			count := 0
			for _, con := range c.constructors {
				if con.parent == app.Con.Name {
					count++
					found = &con
				}
			}
			if count == 1 && found != nil {
				if ft := found.fields[n.Field]; ft != nil {
					return &Select{ExprInfo: info(ft), Value: v, Field: n.Field}
				}
			}
		}
		row := types.Member(n.Field, out, c.freshRow())
		c.unify(n.Span, n.Field, v.Info().Type, row)
		return &Select{ExprInfo: info(out), Value: v, Field: n.Field}
	case *syntax.Unary:
		v := c.infer(n.Operand, local)
		c.unify(n.Span, "unary", v.Info().Type, types.Int)
		return &Unary{ExprInfo: info(types.Int), Operator: n.Operator, Operand: v}
	case *syntax.Binary:
		l := c.infer(n.Left, local)
		r := c.infer(n.Right, local)
		var out types.Type = c.freshType()
		switch n.Operator {
		case syntax.Plus, syntax.Minus, syntax.Star:
			c.unify(n.Span, "operator", l.Info().Type, r.Info().Type)
			lt := c.u.Resolve(l.Info().Type)
			if types.Equal(lt, types.Float) {
				out = types.Float
			} else {
				c.unify(n.Span, "operator", lt, types.Int)
				out = types.Int
			}
		case syntax.Slash:
			c.unify(n.Span, "operator", l.Info().Type, types.Float)
			c.unify(n.Span, "operator", r.Info().Type, types.Float)
			out = types.Float
		case syntax.Concat:
			c.unify(n.Span, "operator", l.Info().Type, types.String)
			c.unify(n.Span, "operator", r.Info().Type, types.String)
			out = types.String
		case syntax.Equal, syntax.NotEqual:
			c.unify(n.Span, "operator", l.Info().Type, r.Info().Type)
			out = types.Bool
		default:
			c.unify(n.Span, "operator", l.Info().Type, r.Info().Type)
			c.unify(n.Span, "operator", l.Info().Type, types.Int)
			out = types.Bool
		}
		return &Binary{ExprInfo: info(out), Operator: n.Operator, Left: l, Right: r}
	case *syntax.DoExpr:
		child := copyEnv(local)
		steps := make([]Step, 0, len(n.Steps))
		var last types.Type = types.Unit
		var effects []types.Type
		var requirements []types.Type
		for _, s := range n.Steps {
			v := c.infer(s.Value, child)
			a, e, r, ok := effectArgs(c.u.Resolve(v.Info().Type))
			if !ok {
				c.report(s.Span, "do", "S10: each do step must be Effect", nil, v.Info().Type)
				continue
			}
			effects = append(effects, e)
			requirements = append(requirements, r)
			last = a
			name := ""
			if s.Binding != nil {
				name = s.Binding.Name
				child[name] = a
			}
			steps = append(steps, Step{Name: name, Value: v})
		}
		return &Do{ExprInfo: info(effect(last, unionRows(effects, false), unionRows(requirements, true))), Steps: steps}
	case *syntax.MatchExpr:
		return c.inferMatch(n, local)
	}
	c.report(x.Info().Span, "expression", "unsupported expression", nil, nil)
	return &Literal{ExprInfo: info(c.freshType())}
}
func copyEnv(src map[string]types.Type) map[string]types.Type {
	dst := map[string]types.Type{}
	for k, v := range src {
		dst[k] = v
	}
	return dst
}
func fieldType(fields map[string]types.Type, name string) types.Type { return fields[name] }
func effect(a, e, r types.Type) types.Type {
	return types.Apply{Con: types.Effect, Args: []types.Type{a, e, r}}
}
func effectArgs(t types.Type) (types.Type, types.Type, types.Type, bool) {
	a, ok := t.(types.Apply)
	if !ok || a.Con.Name != "Effect" || len(a.Args) != 3 {
		return nil, nil, nil, false
	}
	return a.Args[0], a.Args[1], a.Args[2], true
}
func unionRows(rows []types.Type, requirements bool) types.Type {
	_ = requirements
	entries := map[string]types.Entry{}
	var tail types.Type = types.RowEmpty{}
	notation := 0
	for _, row := range rows {
		for {
			switch r := row.(type) {
			case types.RowExtend:
				notation = 1
				entries[r.Label] = types.Entry{Label: r.Label, Type: r.Value()}
				row = r.Tail()
			case types.RowCase:
				notation = 2
				entries[r.Label] = types.Entry{Label: r.Label, Type: r.Value()}
				row = r.Tail()
			case types.RowVar:
				tail = r
				row = types.RowEmpty{}
			case types.RowEmpty:
				row = nil
			default:
				row = nil
			}
			if row == nil {
				break
			}
		}
	}
	labels := make([]string, 0, len(entries))
	for k := range entries {
		labels = append(labels, k)
	}
	slices.Sort(labels)
	for i := len(labels) - 1; i >= 0; i-- {
		e := entries[labels[i]]
		if notation == 2 {
			tail = types.Case(e.Label, e.Type, tail)
		} else {
			tail = types.Member(e.Label, e.Type, tail)
		}
	}
	return tail
}

func (c *Checker) inferMatch(n *syntax.MatchExpr, local map[string]types.Type) Expr {
	scrut := c.infer(n.Value, local)
	st := c.u.Resolve(scrut.Info().Type)
	a, e, r, isEffect := effectArgs(st)
	if !isEffect {
		a = st
		e = types.RowEmpty{}
		r = types.RowEmpty{}
	}
	var result types.Type
	var errRows []types.Type
	seen := map[string]bool{}
	arms := make([]Arm, 0, len(n.Arms))
	var cases []string
	if app, ok := a.(types.Apply); ok {
		cases = c.unionMembers[types.Print(app)]
		if len(cases) == 0 {
			if con, ok := c.constructors[app.Con.Name]; ok {
				cases = []string{con.parent}
			}
		}
	}
	for _, arm := range n.Arms {
		child := copyEnv(local)
		patternType := types.Type(types.Apply{Con: types.NewCon(arm.Pattern.Name)})
		if con, ok := c.constructors[arm.Pattern.Name]; ok {
			patternType = con.typ
			if f, ok := patternType.(types.Func); ok {
				patternType = f.Codomain()
			}
			for _, f := range arm.Pattern.Fields {
				if ft := con.fields[f.Name]; ft != nil {
					child[f.Binding.Name] = ft
				} else {
					c.report(f.Span, f.Name, "unknown pattern field", nil, nil)
				}
			}
		} else if arm.Pattern.Name == "true" || arm.Pattern.Name == "false" {
			patternType = types.Bool
		}
		if isEffect {
			handled := types.Apply{Con: types.NewCon(arm.Pattern.Name)}
			_ = handled
		} else {
			c.unify(arm.Span, arm.Pattern.Name, a, patternType)
		}
		if seen[arm.Pattern.Name] {
			c.report(arm.Span, arm.Pattern.Name, "duplicate match case", nil, nil)
		}
		seen[arm.Pattern.Name] = true
		body := c.infer(arm.Body, child)
		if isEffect {
			ba, be, br, ok := effectArgs(c.u.Resolve(body.Info().Type))
			if !ok {
				c.report(arm.Span, arm.Pattern.Name, "Effect match arms must return Effect", nil, body.Info().Type)
			} else {
				if result == nil {
					result = ba
				} else {
					c.unify(arm.Span, "match result", result, ba)
				}
				errRows = append(errRows, be)
				_ = br
			}
		} else {
			if result == nil {
				result = body.Info().Type
			} else if _, _, _, leftEffect := effectArgs(c.u.Resolve(result)); leftEffect {
				if _, _, _, rightEffect := effectArgs(c.u.Resolve(body.Info().Type)); rightEffect {
					la, le, lr, _ := effectArgs(c.u.Resolve(result))
					ra, re, rr, _ := effectArgs(c.u.Resolve(body.Info().Type))
					if !types.Equal(la, types.RowEmpty{}) {
						if !types.Equal(ra, types.RowEmpty{}) {
							c.unify(arm.Span, "match result", la, ra)
						} else {
							ra = la
						}
					} else {
						la = ra
					}
					result = effect(la, unionRows([]types.Type{le, re}, false), unionRows([]types.Type{lr, rr}, true))
				} else {
					c.unify(arm.Span, "match result", result, body.Info().Type)
				}
			} else if _, _, _, rightEffect := effectArgs(c.u.Resolve(body.Info().Type)); rightEffect {
				la, le, lr, _ := effectArgs(c.u.Resolve(result))
				ra, re, rr, _ := effectArgs(c.u.Resolve(body.Info().Type))
				if !types.Equal(la, types.RowEmpty{}) {
					if !types.Equal(ra, types.RowEmpty{}) {
						c.unify(arm.Span, "match result", la, ra)
					} else {
						ra = la
					}
				} else {
					la = ra
				}
				result = effect(la, unionRows([]types.Type{le, re}, false), unionRows([]types.Type{lr, rr}, true))
			} else {
				c.unify(arm.Span, "match result", result, body.Info().Type)
			}
		}
		arms = append(arms, Arm{Pattern: arm.Pattern, Body: body})
	}
	if len(cases) > 0 && !isEffect {
		for _, name := range cases {
			if !seen[name] {
				c.report(n.Span, name, "non-exhaustive match: missing "+name, nil, nil)
			}
		}
	}
	if !isEffect && len(cases) == 0 {
		for _, arm := range n.Arms {
			if con, ok := c.constructors[arm.Pattern.Name]; ok {
				cases = c.unionMembers[types.Print(types.Apply{Con: types.NewCon(con.parent)})]
				break
			}
		}
		for _, name := range cases {
			if !seen[name] {
				c.report(n.Span, name, "non-exhaustive match: missing "+name, nil, nil)
			}
		}
	}
	if isEffect {
		residual := filterRow(e, seen)
		result = effect(result, unionRows(errRows, false), unionRows([]types.Type{residual, r}, true))
	}
	return &Match{ExprInfo: ExprInfo{Span: n.Span, Type: result}, Value: scrut, Arms: arms}
}

func filterRow(row types.Type, handled map[string]bool) types.Type {
	entries := []types.Entry{}
	var tail types.Type = types.RowEmpty{}
	for {
		switch x := row.(type) {
		case types.RowCase:
			if !handled[x.Label] {
				entries = append(entries, types.Entry{Label: x.Label, Type: x.Value()})
			}
			row = x.Tail()
		case types.RowVar:
			tail = x
			row = types.RowEmpty{}
		case types.RowEmpty:
			row = nil
		default:
			row = nil
		}
		if row == nil {
			break
		}
	}
	for i := len(entries) - 1; i >= 0; i-- {
		tail = types.Case(entries[i].Label, entries[i].Type, tail)
	}
	return tail
}
