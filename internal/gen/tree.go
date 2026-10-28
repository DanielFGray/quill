package gen

// Tag names the kind of an Expr node.
type Tag uint8

const (
	NIntLit Tag = iota
	NBoolLit
	NStrLit
	NVar
	NBin
	NNot
	NNeg
	NIf
	NMatchBool
	NRec
	NField
	NCtor
	NMatch
	NCall
	NLet
	NOk
	NFail
	NDo
	NCatch
	NOut
)

var tagNames = [...]string{"IntLit", "BoolLit", "StrLit", "Var", "Bin", "Not", "Neg", "If", "MatchBool", "Rec", "Field", "Ctor", "Match", "Call", "Let", "Ok", "Fail", "Do", "Catch", "Out"}

func (t Tag) String() string { return tagNames[t] }

// Expr is one node of the generator's tree. Every node holds its Type and its Want,
// the type its context requires. A generated program has Type equal to Want at every
// node; a later mutation may break that equality on purpose and the node still
// records what the context demanded.
//
// Which fields a node uses, by Tag:
//
//	NIntLit, NBoolLit, NStrLit  Int, Bool, Str
//	NVar                        Name
//	NBin                        Name is the operator; Kids are the operands
//	NNot, NNeg                  Kids[0]
//	NIf, NMatchBool             Kids are condition, then-branch, else-branch
//	NRec, NCtor                 Name (NCtor only), Names and Kids are parallel fields
//	NField                      Kids[0] is the record, Name the field
//	NMatch                      Kids[0] is the scrutinee; Arms
//	NCall                       Name is the function; Kids are the arguments
//	NLet                        Bind is the name; Kids are the value and the body
//	NOk                         Kids[0]
//	NFail                       Name is the tag; Kids[0] is the message
//	NDo                         Steps
//	NCatch                      Name is the tag; Kids are the guarded effect and the
//	                            handler, which sees Bind (the message)
//	NOut                        Name is the service method; Kids[0] is the argument
type Expr struct {
	Tag   Tag
	Type  Type
	Want  Type
	Int   int64
	Bool  bool
	Str   string
	Name  string
	Bind  string
	Names []string
	Kids  []*Expr
	Arms  []Arm
	Steps []Step
}

// Arm is one match arm. Fields are the constructor's field names in declaration
// order, and Vars the names that bind them.
type Arm struct {
	Ctor   string
	Fields []string
	Vars   []string
	Body   *Expr
}

// Step is one step of a do block; Bind is "" when the result is not named.
type Step struct {
	Bind string
	Expr *Expr
}

// Program is a whole generated module: declarations in dependency order, the
// entry values the program observes, and the steps of main that print them.
type Program struct {
	Datas   []Data
	Funcs   []*Func
	Entries []*Entry
	// Main holds one step per observed entry, each an Eff that prints.
	Main []*Expr
}

// Data is an algebraic data type; its constructors are in declaration order.
type Data struct {
	Name  string
	Ctors []Ctor
}

// Ctor is one constructor with its payload fields.
type Ctor struct {
	Name   string
	Fields []Field
}

// Func is a top-level function with an explicit signature.
type Func struct {
	Name   string
	Params []Param
	Result Type
	// Out marks a function whose effect requires the out service.
	Out  bool
	Body *Expr
}

// Param is one function parameter.
type Param struct {
	Name string
	Type Type
}

// Entry is a top-level value the program observes.
type Entry struct {
	Name string
	Type Type
	Body *Expr
}

// Walk visits e and every node under it, parents first.
func (e *Expr) Walk(visit func(*Expr)) {
	visit(e)
	for _, k := range e.Kids {
		k.Walk(visit)
	}
	for _, a := range e.Arms {
		a.Body.Walk(visit)
	}
	for _, s := range e.Steps {
		s.Expr.Walk(visit)
	}
}

// Size counts the nodes under e, e included.
func (e *Expr) Size() int {
	n := 0
	e.Walk(func(*Expr) { n++ })
	return n
}

// Roots lists the root expression of every declaration.
func (p *Program) Roots() []*Expr {
	var roots []*Expr
	for _, f := range p.Funcs {
		roots = append(roots, f.Body)
	}
	for _, e := range p.Entries {
		roots = append(roots, e.Body)
	}
	return append(roots, p.Main...)
}

// Size counts every node of the program.
func (p *Program) Size() int {
	n := 0
	for _, r := range p.Roots() {
		n += r.Size()
	}
	return n
}

// Data returns the declaration named name.
func (p *Program) DataNamed(name string) (Data, bool) {
	for _, d := range p.Datas {
		if d.Name == name {
			return d, true
		}
	}
	return Data{}, false
}

// Clone deep-copies the program, so a caller can edit the copy freely.
func (p *Program) Clone() *Program {
	c := &Program{Datas: append([]Data(nil), p.Datas...)}
	for _, f := range p.Funcs {
		copied := *f
		copied.Body = f.Body.Clone()
		c.Funcs = append(c.Funcs, &copied)
	}
	for _, e := range p.Entries {
		copied := *e
		copied.Body = e.Body.Clone()
		c.Entries = append(c.Entries, &copied)
	}
	for _, m := range p.Main {
		c.Main = append(c.Main, m.Clone())
	}
	return c
}

// Clone deep-copies the subtree. Types are immutable values and are shared.
func (e *Expr) Clone() *Expr {
	c := *e
	c.Kids = cloneAll(e.Kids)
	if e.Arms != nil {
		c.Arms = make([]Arm, len(e.Arms))
		for i, a := range e.Arms {
			c.Arms[i] = Arm{Ctor: a.Ctor, Fields: a.Fields, Vars: a.Vars, Body: a.Body.Clone()}
		}
	}
	if e.Steps != nil {
		c.Steps = make([]Step, len(e.Steps))
		for i, s := range e.Steps {
			c.Steps[i] = Step{Bind: s.Bind, Expr: s.Expr.Clone()}
		}
	}
	return &c
}

func cloneAll(kids []*Expr) []*Expr {
	if kids == nil {
		return nil
	}
	out := make([]*Expr, len(kids))
	for i, k := range kids {
		out[i] = k.Clone()
	}
	return out
}
