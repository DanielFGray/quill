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
	NSvc
	NLam
	NApply
	NCapture
	NProof
)

var tagNames = [...]string{"IntLit", "BoolLit", "StrLit", "Var", "Bin", "Not", "Neg", "If", "MatchBool", "Rec", "Field", "Ctor", "Match", "Call", "Let", "Ok", "Fail", "Do", "Catch", "Out", "Svc", "Lam", "Apply", "Capture", "Proof"}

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
//	NCatch                      Kids[0] is the guarded effect; Arms are the handler arms
//	NOut                        Name is the service method; Kids[0] is the argument
//	NSvc                        Name is the service, Bind the member; Kids are the arguments
//	NLam                        Names are the parameters; Kids[0] is the body
//	NApply                      Kids[0] is the function value; Kids[1:] are the arguments
//	NCapture                    Name is a top-level function; Kids are its arguments except
//	                            the one at index Int, which is written `_`
//	NProof                      no field; the end of a lemma body, a value of type Proof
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
//
// An arm of an NCatch handles error tags instead of a constructor, and uses Tags:
// one tag with Fields ["why"] and a Var for the message, or several tags (an
// or-pattern of whole tags) with no Var, or no tags at all, which is the rest arm:
// it handles every tag the earlier arms left, binds the rest to its one Var or, with
// no Var, is written `_`. A rest arm is last.
type Arm struct {
	Ctor   string
	Tags   []string
	Fields []string
	Vars   []string
	Body   *Expr
}

// isRest reports whether the arm is a rest arm of a catch.
func (a Arm) isRest() bool { return len(a.Tags) == 0 }

// Step is one step of a do block; Bind is "" when the result is not named.
type Step struct {
	Bind string
	Expr *Expr
}

// Program is a whole generated module: declarations in dependency order, the
// entry values the program observes, and the steps of main that print them.
type Program struct {
	// Tags are the declared error types, each `error T { why: string }`.
	Tags     []string
	Datas    []Data
	Services []*Service
	// Refined are the refined int types that guarded functions take (refine.go).
	Refined []RefinedType
	Funcs   []*Func
	// Lemmas are the functions whose result is Proof, printed after Funcs and before the
	// entries (lemma.go). A lemma is a Func with a Claim; it is not a root of the tree for
	// the mutation operators or the shrinker, which see only the calls the entries make.
	Lemmas  []*Func
	Entries []*Entry
	// Main holds one step per observed entry, each an Eff that prints.
	Main []*Expr
	// Wire holds the declarations that derive Decode and Encode, with the values and
	// expected JSON oracle O4 checks (wire.go). It is data beside the program: the
	// entries and main never read it.
	Wire *Wire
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

// Service is a service the program declares and the code under test uses. Each
// member takes values and returns a value, and a call of it is an effect that needs
// the service. A service is supplied by a default on its declaration, by a provide
// around main, or by both, in which case the provide wins (design.md#services). The
// bodies are pure expressions over the member's parameters, one per member.
type Service struct {
	Name    string
	Members []Member
	Default []*Expr
	// Provided are the bodies of the layer main provides; nil when main does not.
	Provided []*Expr
}

// Member is one function of a service surface.
type Member struct {
	Name   string
	Params []Param
	Result Type
}

// implementation returns the bodies a call runs: the provided layer's, else the
// default's.
func (s *Service) implementation() []*Expr {
	if s.Provided != nil {
		return s.Provided
	}
	return s.Default
}

func (s *Service) member(name string) (int, Member, bool) {
	for i, m := range s.Members {
		if m.Name == name {
			return i, m, true
		}
	}
	return 0, Member{}, false
}

// Func is a top-level function with an explicit signature.
type Func struct {
	Name   string
	Params []Param
	Result Type
	Body   *Expr
	// Requires is the `requires` clause: a conjunction of comparisons over the int
	// parameters (refine.go), or nil. It is not a root of the tree: Validate, the
	// evaluator and the shrinker read it.
	Requires *Expr
	// Claim is the predicate P of a lemma whose result is Proof<P>, over the parameters; nil
	// for a function. The body of a lemma has type Proof and is built of if, match, lemma
	// calls and NProof.
	Claim *Expr
}

// Param is one function parameter. Refined names the refined int type that the
// signature prints in place of Type, which is then int; it is "" for a plain one.
type Param struct {
	Name    string
	Type    Type
	Refined string
}

// Entry is a top-level value the program observes.
type Entry struct {
	Name string
	Type Type
	Body *Expr
}

// retype gives every node under e whose type is from the type to, keeping the mark
// on its obligation. The print helpers build their nodes as printed; a context that
// needs more services than out retypes them, so each node still has the type its
// context requires.
func (e *Expr) retype(from, to Type) {
	e.Walk(func(x *Expr) {
		if Equal(x.Type, from) {
			x.Type = to
		}
		if Equal(x.Want, from) {
			marked := x.Want.Chosen
			x.Want = to
			x.Want.Chosen = marked
		}
	})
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
	for _, s := range p.Services {
		roots = append(roots, s.Default...)
		roots = append(roots, s.Provided...)
	}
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
	for _, l := range p.Lemmas {
		n += l.Claim.Size() + l.Body.Size()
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
	c := &Program{Tags: p.Tags, Datas: append([]Data(nil), p.Datas...), Wire: p.Wire}
	for _, r := range p.Refined {
		r.Pred = r.Pred.Clone()
		c.Refined = append(c.Refined, r)
	}
	for _, s := range p.Services {
		copied := *s
		copied.Default = cloneAll(s.Default)
		copied.Provided = cloneAll(s.Provided)
		c.Services = append(c.Services, &copied)
	}
	for _, f := range p.Funcs {
		c.Funcs = append(c.Funcs, f.Clone())
	}
	for _, l := range p.Lemmas {
		c.Lemmas = append(c.Lemmas, l.Clone())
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
			c.Arms[i] = Arm{Ctor: a.Ctor, Tags: a.Tags, Fields: a.Fields, Vars: a.Vars, Body: a.Body.Clone()}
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
