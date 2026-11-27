package types

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// A Unifier solves for the metavariables in a set of types: it binds them,
// refuses a binding that would make a type contain itself, and puts every
// binding back when a unification fails. One Unifier belongs to one job.
//
// The level of a variable lives here rather than in the Var values the unifier
// walks. Lowering a level has to reach every use of that variable at once, and
// rewriting levels inside the types would mean walking every binding again for
// every binding, which is the quadratic cost that levels exist to remove.
//
// A variable is its name. Two Vars with one name are one variable, so a name the
// unifier hands out is never one that has been used already, and the level of a
// name is fixed by the first mention of it.
type Unifier struct {
	// Modules names module labels, in the messages this unifier builds, as the
	// checked file names them.
	Modules ModuleNames
	vars    map[string]*variable
	trail   []func()
	// transactions counts the open Transact calls. While it is above zero the
	// trail belongs to the outermost one, so UnifyTypes must not clear it.
	transactions int
	pos          []string
	// outer and outerRight are the pair Unify was given, so an error raised deep
	// inside can still name the pair the reader wrote rather than the place the
	// failure showed up.
	outer, outerRight Type
	// seen is the nodes one walk has already been inside. A type is not always a
	// tree: let-polymorphism instantiates one type at several sites and a row's
	// tail is reachable from every position it appears in, so the same node is
	// often in two places at once. It is emptied for every Unify call, because a
	// pair that unified under one set of bindings says nothing about another.
	seen  map[pairKey]bool
	level int
	// expandFacts, once set, rewrites a function type's precondition before two are compared:
	// it expands the protocol facts whose implementation the parameter types select, and
	// returns nil for a demand that is then `true`. It also reports whether a fact is
	// still unexpanded because the parameter types select no implementation yet. It reads
	// types and never unifies (design.md#preconditions).
	expandFacts func(p *Precondition, parameters []Type) (expanded *Precondition, open bool)
	// Site names where the checker is unifying, so a precondition comparison put off to
	// SettlePreconditions reports there. The unifier never reads it.
	Site any
	// deferred is the function-type pairs whose preconditions still hold an unexpanded
	// fact. The trail removes an entry when the unification that added it fails.
	deferred []deferredPrecondition
	kinds    kindSolver
	// supply counts the fresh names handed out. It never rewinds, so a name is
	// never handed out twice even when a failed unification put one back.
	supply int
	// cases is the run-time tests of each declared type (cases.go).
	cases map[declaredType][]string
	// constraints is the row of every union made so far, by constraint id; watching
	// is the constraints suspended on each variable; failed is the constraints
	// already reported; checked turns registration off (cases.go).
	constraints []Type
	watching    map[string][]int
	failed      map[int]bool
	checked     bool
	// copiedFrom names, for a variable Instantiate made, the variable it copied.
	copiedFrom map[string]string
	// qvars counts the qualifier variables made; qedges, qconstant, qpending and qwatch are
	// the edge store of the qualifier solver (qualifier.go), all on the trail.
	qvars int
	// qsol is σ for every qualifier variable below qsolved: Resolve and Head replace each
	// by its set. A variable above qsolved belongs to a declaration still being inferred.
	qsol      map[QVar][]Qualifier
	qsolved   int
	qedges    []QEdge
	qconstant []QEdge
	// bindLog, when not nil, collects the variables bind binds: a join or a subtype step
	// gives each one slots of its own (Join, Subtype).
	bindLog  *[]*variable
	qpending []pendingFlow
	qwatch   map[string][]int
}

// A variable is one metavariable being solved for, or a skolem. row says whether
// it stands for a row, so one name cannot mean both a type and a row. bound is
// what it was bound to, or nil. lacks is the labels a row variable is known not
// to hold: it is sorted, and a variable with no labels to lack carries nil.
//
// rigid marks a skolem: a variable a declaration wrote, which stands for every
// type a caller may choose, so unification may not bind it to anything but
// itself (design.md#rigid-and-flexible). A flexible variable may still be bound
// to it, unless that variable is older than the skolem, which would let the
// skolem escape the definition it belongs to.
type variable struct {
	name  string
	row   bool
	level int
	bound Type
	lacks []string
	rigid bool
}

// typ is the variable as a type value, carrying its level as it stands now.
func (v *variable) typ() Type {
	if v.row {
		return RowVar{Name: v.name, Level: v.level, Lacks: v.lacks}
	}
	return Var{Name: v.name, Level: v.level}
}

// New makes an unifier whose fresh variables start at level 0. Each option
// adjusts it. A program has one unifier that checks it, the checker's own, made
// with no option: it alone knows the run-time tests of the program's declared
// types, so it alone can check Distinct. Every other unifier works on types that
// unifier already checked (the emitter's specialiser, a scratch match of
// protocol implementations) and is made with Checked.
func New(options ...func(*Unifier)) *Unifier {
	u := &Unifier{
		vars: map[string]*variable{},
		seen: map[pairKey]bool{},
	}
	u.kinds = newKindSolver(u.record, u.mismatch)
	for _, option := range options {
		option(u)
	}
	return u
}

// AtLevel allocates fresh variables one level deeper while f runs and restores
// the scope on return. Bindings may reach older variables; the occurs check
// lowers younger variables before they can escape through an older binding.
func (u *Unifier) AtLevel(f func() error) error {
	u.level++
	defer func() { u.level-- }()
	return f()
}

// Rigidly runs check one level deeper with every variable still free in
// signature, its type or its constraints, held as a skolem, then makes those variables flexible again at
// their old levels. A declaration's body is checked this way against its
// written type, so the body cannot choose a type for a variable the signature
// leaves to the caller (design.md#rigid-and-flexible). Uses of the declaration
// instantiate its type into fresh flexible variables, so the marks are needed
// only while check runs.
func (u *Unifier) Rigidly(signature Qualified, check func()) {
	u.level++
	defer func() { u.level-- }()
	type held struct {
		v     *variable
		level int
	}
	var marked []held
	hold := func(node Type) {
		name, row, level, lacks, ok := variableName(node)
		if !ok {
			return
		}
		v, kindOK := u.lookup(name, row, level, lacks)
		if !kindOK || v.bound != nil || v.rigid {
			return
		}
		marked = append(marked, held{v: v, level: v.level})
		v.rigid, v.level = true, u.level
	}
	walkType(u.Resolve(signature.Type), hold)
	for _, predicate := range signature.Predicates {
		for _, argument := range predicate.Args {
			walkType(u.Resolve(argument), hold)
		}
	}
	defer func() {
		for _, h := range marked {
			h.v.rigid, h.v.level = false, h.level
		}
	}()
	check()
}

// Skolem is the variable a declaration's parameter stands for inside the
// declaration: rigid for as long as the unifier lives. An application of the
// declaration substitutes fresh flexible variables for it.
func (u *Unifier) Skolem(name string, row bool, lacks []string) Type {
	v, _ := u.lookup(name, row, u.level, lacks)
	v.rigid = true
	return v.typ()
}

// Skolems names the skolems free in roots. A module export carries them, because
// the importing checker has its own unifier and cannot ask this one.
func (u *Unifier) Skolems(roots ...Type) map[string]bool {
	names := map[string]bool{}
	for _, root := range roots {
		if root == nil {
			continue
		}
		walkType(u.Resolve(root), func(node Type) {
			if name, _, _, _, ok := variableName(node); ok && u.vars[name] != nil && u.vars[name].rigid {
				names[name] = true
			}
		})
	}
	return names
}

// PrintDeclared renders t as PrintHoles does, except that a rigid variable keeps
// its declared name: it stands for the caller's choice, not for a type inference
// has yet to find.
func (u *Unifier) PrintDeclared(t Type) string {
	t = u.Resolve(t)
	p := printer{
		visiting: map[any]bool{}, aliases: map[string]string{}, usedAliases: map[string]bool{},
		holes: map[string]bool{}, modules: u.Modules,
	}
	walkType(t, func(node Type) {
		if name, _, _, _, ok := variableName(node); ok && u.vars[name] != nil && u.vars[name].rigid {
			p.aliases[name] = Print(node)
		}
	})
	return p.typeString(t, precArrow)
}

// Resolve replaces every variable this unifier has bound with what it was bound
// to. An unbound variable comes back carrying its level as it stands now, because
// lowering a level changes what the variable may be bound to later.
//
// Resolve never fails. A row it cannot read comes back as it was handed over,
// because a function that can fail has to be checked for it by every caller, and
// the unifier is the one component that can say what to do with such a row.
func (u *Unifier) Resolve(t Type) Type {
	return u.Resolver()(t)
}

// Resolver is Resolve for a pass over many types, such as writing the resolved
// type of every node of a checked program: a node shared by two of the types is
// resolved once. Its answers are right only while the bindings stay as they are,
// so a caller drops it before it unifies again.
func (u *Unifier) Resolver() func(Type) Type {
	m := &typeMapper{nodes: map[scopedKey]Type{}}
	if u != nil {
		m.solution = u.qsol
	}
	m.variable = func(v Type) Type { return u.resolve(v, m.mapType) }
	return m.mapType
}

// Head is t's outermost node with its bindings followed: Resolve without
// rebuilding anything below the top (OCaml's Btype.repr). A child of the result
// can still be a bound variable, so a caller that reads a child calls Head on
// it too. An ApplyVar whose head is bound to a constructor comes back as that
// Apply, as Resolve gives it.
func (u *Unifier) Head(t Type) Type {
	t = u.deref(t)
	t = u.headQualifiers(t)
	node, ok := t.(ApplyVar)
	if !ok {
		return t
	}
	app, ok := u.deref(node.Head).(Apply)
	if !ok {
		return t
	}
	return Apply{Con: app.Con, Args: append(slices.Clip(app.Args), node.Args...)}
}

// Instantiate replaces every variable in t with a fresh one, which is what makes
// one let binding usable at two types. A variable that the unifier has bound is
// resolved first, so what is replaced is only what is still free.
//
// Fresh variables belong to the use's current level, not the declaration's level.
// Closed Effect rows open only at positive polarity: the product of variances on
// the path (function parameters, constructor Params, Effect's R, row entries).
// A consumed position stays closed (design.md#effect-rows-open-at-each-use).
func (u *Unifier) Instantiate(t Type) Type {
	t = u.Resolve(t)
	fresh := map[string]Type{}
	m := typeMapper{nodes: map[scopedKey]Type{}, polarity: 1, register: u}
	m.variable = func(v Type) Type {
		name, row, _, lacks, _ := variableName(v)
		return u.freshCopy(name, row, lacks, fresh)
	}
	m.effect = func(app Apply) Apply {
		if m.polarity <= 0 {
			return app
		}
		return u.extendEffect(app)
	}
	return m.mapType(t)
}

// OpenPositiveEffects is Instantiate's opening without its freshening: it gives
// each closed Effect row at positive polarity a fresh tail and keeps every
// variable. A monomorphic name (a lambda parameter, say) is used at one type, so
// its variables stay shared, but each occurrence still produces its Effects and
// may widen them (design.md#effect-rows-open-at-each-use).
func (u *Unifier) OpenPositiveEffects(t Type) Type {
	t = u.Resolve(t)
	m := typeMapper{nodes: map[scopedKey]Type{}, polarity: 1, register: u}
	m.variable = func(v Type) Type { return v }
	m.effect = func(app Apply) Apply {
		if m.polarity <= 0 {
			return app
		}
		return u.extendEffect(app)
	}
	return m.mapType(t)
}

// Substitute replaces variables by identity in a type graph while preserving
// shared subterms. Replacement values are not recursively rewritten. Each union
// the copy makes registers its Distinct constraint (CopiedUnion).
func (u *Unifier) Substitute(t Type, replacements map[string]Type) Type {
	return u.Substituter(replacements)(t)
}

// Substituter is Substitute for several types that share subterms, such as a
// constructor's type and its fields: one memo serves them all, so a shared
// node is copied once. With no replacements every type is its own substitution.
func (u *Unifier) Substituter(replacements map[string]Type) func(Type) Type {
	if len(replacements) == 0 {
		return func(t Type) Type { return t }
	}
	m := &typeMapper{nodes: map[scopedKey]Type{}, register: u}
	m.variable = func(v Type) Type {
		name, _, _, _, ok := variableName(v)
		if ok {
			if replacement, found := replacements[name]; found {
				return replacement
			}
		}
		return v
	}
	return m.mapType
}

// SubstituteQualified applies one substitution to the value and every
// predicate, preserving the relationship between their shared variables.
func (u *Unifier) SubstituteQualified(scheme Qualified, replacements map[string]Type) Qualified {
	substitute := u.Substituter(replacements)
	out := Qualified{Type: substitute(scheme.Type), Predicates: make([]Predicate, len(scheme.Predicates))}
	for i, predicate := range scheme.Predicates {
		args := make([]Type, len(predicate.Args))
		for j, argument := range predicate.Args {
			args[j] = substitute(argument)
		}
		out.Predicates[i] = Predicate{Module: predicate.Module, Protocol: predicate.Protocol, Args: args}
	}
	return out
}

// InstantiateQualified freshens a qualified scheme with one shared mapping, so
// variables that occur in both predicates and the value type remain linked.
// Closed Effect rows open at positive polarity the same way Instantiate does
// (design.md#effect-rows-open-at-each-use).
func (u *Unifier) InstantiateQualified(scheme Qualified) Qualified {
	fresh := map[string]Type{}
	m := typeMapper{nodes: map[scopedKey]Type{}, polarity: 1, register: u}
	m.variable = func(v Type) Type {
		name, row, _, lacks, _ := variableName(v)
		return u.freshCopy(name, row, lacks, fresh)
	}
	m.effect = func(app Apply) Apply {
		if m.polarity <= 0 {
			return app
		}
		return u.extendEffect(app)
	}
	out := Qualified{Type: m.mapType(u.Resolve(scheme.Type)), Predicates: make([]Predicate, len(scheme.Predicates))}
	// A constraint argument is not a value the caller receives, so its Effects
	// keep the rows the declaration wrote; opening them would detach the wanted
	// constraint from the one a caller's signature declares.
	m.polarity = 0
	for i, predicate := range scheme.Predicates {
		args := make([]Type, len(predicate.Args))
		for j, argument := range predicate.Args {
			args[j] = m.mapType(u.Resolve(argument))
		}
		out.Predicates[i] = Predicate{Module: predicate.Module, Protocol: predicate.Protocol, Args: args}
	}
	return out
}

// lookup returns the state of the variable called name, making it if the unifier
// has not seen it. It reports false when the name is already in use for the other
// kind, because one name stands for one thing and a variable cannot be a type and
// a row at once.
//
// A variable made from a value brings that value's level and, for a row, the
// labels it lacks: the constraint is part of the variable, so a caller that hands
// over a constrained row variable has asked for that constraint to hold.
func (u *Unifier) lookup(name string, row bool, level int, lacks []string) (*variable, bool) {
	if v, ok := u.vars[name]; ok {
		if row && v.row {
			u.addLacks(name, lacks)
		}
		return v, v.row == row
	}
	v := &variable{name: name, row: row, level: level, lacks: unionLabels(nil, lacks)}
	u.forget(name)
	u.vars[name] = v
	return v, true
}

// fresh makes a variable of a kind the unifier has not used yet, at the current
// level. The counter never rewinds, so a name is never handed out twice even when
// a failed unification put a variable it made back on the trail.
func (u *Unifier) fresh(row bool, lacks []string) *variable {
	prefix := "a"
	if row {
		prefix = "r"
	}
	for {
		u.supply++
		name := prefix + strconv.Itoa(u.supply)
		if _, taken := u.vars[name]; taken {
			continue
		}
		v := &variable{name: name, row: row, level: u.level, lacks: lacks}
		u.forget(name)
		u.vars[name] = v
		return v
	}
}

// record adds an undo step to the trail. This is what makes a failure
// recoverable: the trail is an undo log, so a unification that fails halfway
// leaves nothing behind, and copying the whole substitution to throw the copy
// away would cost as much as the work already done.
func (u *Unifier) record(undo func()) {
	u.trail = append(u.trail, undo)
}

// forget arranges for a name to leave the unifier when the trail is unwound. A
// variable that a failed unification invented is not knowledge about the program
// and must not outlive it.
func (u *Unifier) forget(name string) {
	u.record(func() { delete(u.vars, name) })
}

// Transact runs step as one unit. If step returns an error, every binding and
// variable it made, through any number of Unify calls, is undone and the error
// is returned. If step succeeds, its bindings stay, and an enclosing Transact can
// still undo them. A nested Transact undoes only its own part.
func (u *Unifier) Transact(step func() error) error {
	mark := len(u.trail)
	u.transactions++
	err := step()
	u.transactions--
	if err != nil {
		u.rewind(mark)
	}
	if u.transactions == 0 {
		u.trail = nil
	}
	return err
}

// rewind undoes every change made since the trail was this long.
func (u *Unifier) rewind(mark int) {
	for i := len(u.trail) - 1; i >= mark; i-- {
		u.trail[i]()
	}
	u.trail = u.trail[:mark]
}

// lower brings a variable down to a level and remembers the level it had. The
// levels inside the variable's own binding are read again by adjust, so lowering
// is one step rather than a walk of everything below it.
func (u *Unifier) lower(v *variable, level int) {
	was := v.level
	u.record(func() { v.level = was })
	v.level = level
}

// pointAt binds a variable straight at a type, with no checks. Only resolve uses
// it, to shorten a chain: the end of the chain passed the checks already, and
// every variable on the way to it is at least as deep as the one being
// shortened.
func (u *Unifier) pointAt(v *variable, t Type) {
	was := v.bound
	u.record(func() { v.bound = was })
	v.bound = t
}

// deref follows variable bindings without rebuilding their structural contents.
// Unification must retain node identity to visit shared subterms only once.
func (u *Unifier) deref(t Type) Type {
	for {
		name, row, level, lacks, ok := variableName(t)
		if !ok {
			return t
		}
		v, kindOK := u.lookup(name, row, level, lacks)
		if !kindOK {
			return t
		}
		if v.bound == nil {
			return v.typ()
		}
		t = v.bound
	}
}

// resolve returns what a variable stands for. It follows the chain of bindings
// to the end and points every variable it passed through straight at that end,
// which is what makes a chain of a thousand variables cost one step rather than
// a thousand.
func (u *Unifier) resolve(t Type, mapBound func(Type) Type) Type {
	name, row, level, lacks, isVar := variableName(t)
	if !isVar {
		return t
	}
	v, kindOK := u.lookup(name, row, level, lacks)
	if !kindOK || v.bound == nil {
		return v.typ()
	}

	var walked []*variable
	last := v
	for {
		nextName, nextRow, nextLevel, nextLacks, isVar := variableName(last.bound)
		if !isVar {
			// The chain ends in a type, and that type is the answer.
			target := mapBound(last.bound)
			for _, w := range walked {
				u.pointAt(w, target)
			}
			return target
		}
		next, kindOK := u.lookup(nextName, nextRow, nextLevel, nextLacks)
		if !kindOK || next.bound == nil {
			target := next.typ()
			for _, w := range walked {
				u.pointAt(w, target)
			}
			return target
		}
		walked = append(walked, last)
		last = next
	}
}

// typeMapper rebuilds a graph while replacing its variables. Both substitution
// and instantiation must preserve sharing. The copy enters the memo before its
// children, so even a representable cycle remains readable rather than recursing.
type typeMapper struct {
	nodes    map[scopedKey]Type
	variable func(Type) Type
	effect   func(Apply) Apply
	inline   func(Where, Type, []string) Where
	// named sees each named refinement a Slotted type carries; it changes nothing.
	named func(Named)
	// precondition rewrites the `requires` demand of each function type, with the parameter
	// names of that function and of those around it as bound.
	precondition func(*Precondition, []string) *Precondition
	// bound is the parameter names of the function types around the node being
	// mapped, sorted and without repeats. A name a function declares is its own
	// parameter inside that function, not a name of an enclosing scope.
	bound []string
	// boundKey is bound joined, the form a memo key holds. It changes only when
	// the scope does, so it is joined there, not once per node.
	boundKey string
	// polarity is +1 where the type is produced, -1 where it is consumed, and 0
	// under an invariant constructor argument. Instantiation opens Effect rows
	// only at positive polarity (design.md#effect-rows-open-at-each-use).
	polarity int
	// register is the unifier a copy belongs to: each union the copy makes
	// registers its Distinct constraint there. Resolve leaves it nil, because
	// following bindings makes no new union.
	register *Unifier
	// strip drops every slot, leaving the bare shape. solution replaces each qualifier
	// variable the solver has chosen a set for.
	strip    bool
	solution map[QVar][]Qualifier
}

// scopedKey is a node's memo key within one set of bound names and one polarity:
// one node may be reached under different bindings or polarities, and each reach
// maps it separately.
type scopedKey struct {
	node     nodeIdentity
	bound    string
	polarity int
}

// EachNamed calls f for each named refinement written anywhere in t.
func EachNamed(t Type, f func(Named)) {
	m := typeMapper{nodes: map[scopedKey]Type{}, named: f}
	m.variable = func(v Type) Type { return v }
	m.mapType(t)
}

// MapInlines rewrites every inline refinement in t with f, leaving the shape of t
// as it is. f receives the parameter names of the function types that enclose the
// refinement. A checker uses it to substitute names inside the predicates of a Proof.
func MapInlines(t Type, f func(in Where, below Type, bound []string) Where) Type {
	m := typeMapper{nodes: map[scopedKey]Type{}, inline: f}
	m.variable = func(v Type) Type { return v }
	return m.mapType(t)
}

// enterScope adds names to the bound set and returns the function that restores it.
func (m *typeMapper) enterScope(names []string) func() {
	if len(names) == 0 {
		return func() {}
	}
	saved, savedKey := m.bound, m.boundKey
	bound := append(append([]string(nil), saved...), names...)
	slices.Sort(bound)
	m.bound = slices.Compact(bound)
	m.boundKey = strings.Join(m.bound, ",")
	return func() { m.bound, m.boundKey = saved, savedKey }
}

// mapType rewrites t bottom up. A node whose children all come back as the same
// nodes comes back itself, not as a copy: most of a resolved type has no bound
// variable left, and rebuilding it allocates a graph equal to the one handed in.
func (m *typeMapper) mapType(t Type) Type {
	id, keyed := identity(t)
	var key scopedKey
	if keyed {
		key = scopedKey{node: id, bound: m.boundKey, polarity: m.polarity}
		if done, ok := m.nodes[key]; ok {
			return done
		}
	}
	// memo records what key maps to. A node is recorded before its children are
	// mapped, so a child that reaches the node again gets the copy; once the
	// children are known, the node itself replaces the copy if none changed.
	memo := func(result Type) Type {
		if keyed {
			m.nodes[key] = result
		}
		return result
	}
	switch node := t.(type) {
	case Var, RowVar:
		return m.variable(t)
	case ApplyVar:
		head := m.variable(node.Head)
		if app, ok := head.(Apply); ok {
			args := make([]Type, len(app.Args)+len(node.Args))
			copy(args, app.Args)
			result := memo(Apply{Con: app.Con, Args: args})
			saved := m.polarity
			for i, child := range polarizedChildren(ApplyVar{Head: node.Head, Args: node.Args}, saved)[1:] {
				m.polarity = child.polarity
				args[len(app.Args)+i] = m.mapType(child.typ)
			}
			m.polarity = saved
			return result
		}
		out := ApplyVar{Head: node.Head, Args: make([]Type, len(node.Args))}
		if variable, ok := head.(Var); ok {
			out.Head = variable
		}
		copied := memo(out)
		saved := m.polarity
		for i, child := range polarizedChildren(node, saved)[1:] {
			m.polarity = child.polarity
			out.Args[i] = m.mapType(child.typ)
		}
		m.polarity = saved
		if out.Head == node.Head && sameAll(out.Args, node.Args) {
			return memo(t)
		}
		return copied
	case Func:
		defer m.enterScope(node.ParameterNames())()
		out := Func{
			parts:        make([]Type, len(node.parts)),
			names:        append([]string(nil), node.names...),
			precondition: node.precondition,
			host:         node.host,
		}
		if m.precondition != nil && node.precondition != nil {
			out.precondition = m.precondition(node.precondition, m.bound)
		}
		copied := memo(out)
		saved := m.polarity
		for i, child := range polarizedChildren(node, saved) {
			m.polarity = child.polarity
			out.parts[i] = m.mapType(child.typ)
		}
		m.polarity = saved
		if sameAll(out.parts, node.parts) && out.precondition == node.precondition {
			return memo(t)
		}
		return copied
	case Slotted:
		if m.strip {
			return m.mapType(node.base)
		}
		members := node.members
		solved := false
		if m.solution != nil {
			members, solved = substituteSolution(members, m.solution)
		}
		if m.inline != nil {
			members = slices.Clone(members)
			for i, member := range members {
				if where, ok := member.(Where); ok {
					members[i] = m.inline(where, node.below(i), m.bound)
				}
			}
		}
		if m.named != nil {
			for _, member := range members {
				if named, ok := member.(Named); ok {
					m.named(named)
				}
			}
		}
		base := m.mapType(node.base)
		if m.inline == nil && !solved && same(base, node.base) {
			return t
		}
		return Qualify(base, members...)
	case Apply:
		out := Apply{Con: node.Con, Args: make([]Type, len(node.Args))}
		copied := memo(out)
		saved := m.polarity
		_, _, _, work := RowParts(node)
		for i, child := range polarizedChildren(node, saved) {
			m.polarity = child.polarity
			if work && i == 0 && m.strip {
				// A requirement row keeps its slots when the rest is stripped (Unqualified).
				m.strip = false
				out.Args[i] = m.mapType(child.typ)
				m.strip = true
				continue
			}
			out.Args[i] = m.mapType(child.typ)
		}
		m.polarity = saved
		result := copied
		if sameAll(out.Args, node.Args) {
			out, result = node, t
		}
		if m.effect != nil {
			return memo(m.effect(out))
		}
		return memo(result)
	case RecordType:
		out := RecordType{parts: make([]Type, len(node.parts))}
		copied := memo(out)
		saved := m.polarity
		for i, child := range polarizedChildren(node, saved) {
			m.polarity = child.polarity
			out.parts[i] = m.mapType(child.typ)
		}
		m.polarity = saved
		if sameAll(out.parts, node.parts) {
			return memo(t)
		}
		return copied
	case UnionType:
		saved := m.polarity
		m.polarity = polarizedChildren(node, saved)[0].polarity
		row := m.mapType(node.Row())
		m.polarity = saved
		if same(row, node.Row()) {
			// The row has no variable this mapper renamed, so the union is the
			// one already made, and its Distinct constraint is registered.
			return memo(t)
		}
		result := unionOf(row)
		if _, copied := result.(UnionType); copied && m.register != nil {
			m.register.CopiedUnion(row)
		}
		return memo(result)
	case RowExtend:
		out := RowExtend{Label: node.Label, Variance: node.Variance, parts: make([]Type, len(node.parts))}
		copied := memo(out)
		saved := m.polarity
		for i, child := range polarizedChildren(node, saved) {
			m.polarity = child.polarity
			out.parts[i] = m.mapType(child.typ)
		}
		m.polarity = saved
		if sameAll(out.parts, node.parts) {
			return memo(t)
		}
		return copied
	case RowCase:
		out := RowCase{Label: node.Label, Variance: node.Variance, parts: make([]Type, len(node.parts))}
		copied := memo(out)
		saved := m.polarity
		for i, child := range polarizedChildren(node, saved) {
			m.polarity = child.polarity
			out.parts[i] = m.mapType(child.typ)
		}
		m.polarity = saved
		if sameAll(out.parts, node.parts) {
			return memo(t)
		}
		return copied
	default:
		return t
	}
}

// same reports whether a and b are one node: the same storage for a node with
// children, the same fields for a leaf. It is identity, not equality, so a
// mapper can tell a child it left alone from one it rebuilt.
func same(a, b Type) bool {
	if id, ok := identity(a); ok {
		other, ok := identity(b)
		return ok && id == other
	}
	switch x := a.(type) {
	case Var:
		y, ok := b.(Var)
		return ok && x == y
	case RowVar:
		y, ok := b.(RowVar)
		return ok && x.Name == y.Name && x.Level == y.Level && len(x.Lacks) == len(y.Lacks) && sliceKey(x.Lacks) == sliceKey(y.Lacks)
	case Primitive:
		y, ok := b.(Primitive)
		return ok && x == y
	case RowEmpty:
		_, ok := b.(RowEmpty)
		return ok
	case Apply:
		y, ok := b.(Apply)
		return ok && len(y.Args) == 0 && x.Con.Module == y.Con.Module && x.Con.Name == y.Con.Name &&
			len(x.Con.Params) == len(y.Con.Params) && sliceKey(x.Con.Params) == sliceKey(y.Con.Params)
	case Slotted:
		y, ok := b.(Slotted)
		if !ok || len(x.members) != len(y.members) {
			return false
		}
		for i, member := range x.members {
			named, isNamed := member.(Named)
			if !isNamed || named != y.members[i] {
				return false
			}
		}
		return same(x.base, y.base)
	}
	return false
}

func sameAll(a, b []Type) bool {
	for i := range a {
		if !same(a[i], b[i]) {
			return false
		}
	}
	return true
}

// polarityUnder is the product of a walk's polarity and one declared variance
// (design.md#effect-rows-open-at-each-use). Invariant freezes the subtree so a
// closed row there stays closed.
func polarityUnder(polarity int, v Variance) int {
	switch v {
	case Covariant:
		return polarity
	case Contravariant:
		return -polarity
	default:
		return 0
	}
}

// a polarizedChild is one direct subtype at the polarity Instantiation and
// SimplifyEffectRows both use for that position.
type polarizedChild struct {
	typ      Type
	polarity int
}

// polarizedChildren lists the subtypes of t with the polarity of each position
// (design.md#effect-rows-open-at-each-use). Function parameters flip; constructor
// Params and row entries apply their Variance; Effect's R is Contravariant.
func polarizedChildren(t Type, polarity int) []polarizedChild {
	switch node := t.(type) {
	case Func:
		out := make([]polarizedChild, len(node.parts))
		for i := 0; i < len(node.parts)-1; i++ {
			out[i] = polarizedChild{node.parts[i], -polarity}
		}
		if len(node.parts) > 0 {
			out[len(node.parts)-1] = polarizedChild{node.parts[len(node.parts)-1], polarity}
		}
		return out
	case Apply:
		out := make([]polarizedChild, len(node.Args))
		for i, arg := range node.Args {
			v := Invariant
			if i < len(node.Con.Params) {
				v = node.Con.Params[i].Variance
			}
			out[i] = polarizedChild{arg, polarityUnder(polarity, v)}
		}
		return out
	case ApplyVar:
		out := make([]polarizedChild, 1+len(node.Args))
		out[0] = polarizedChild{node.Head, polarity}
		for i, arg := range node.Args {
			out[1+i] = polarizedChild{arg, polarity}
		}
		return out
	case RecordType:
		return []polarizedChild{{node.Row(), polarity}}
	case UnionType:
		return []polarizedChild{{node.Row(), polarity}}
	case RowExtend:
		return []polarizedChild{
			{node.Value(), polarityUnder(polarity, node.Variance)},
			{node.Tail(), polarity},
		}
	case RowCase:
		return []polarizedChild{
			{node.Value(), polarityUnder(polarity, node.Variance)},
			{node.Tail(), polarity},
		}
	case Slotted:
		return []polarizedChild{{node.Shape(), polarity}}
	}
	return nil
}

// walkPolarizedEffects visits every Effect and Layer in t with the polarity of its
// position. Instantiation opens and SimplifyEffectRows closes only where this
// walk reports positive polarity — one descent for both.
func walkPolarizedEffects(t Type, polarity int, visit func(app Apply, polarity int)) {
	seen := map[scopedKey]bool{}
	var walk func(Type, int)
	walk = func(t Type, pol int) {
		if t == nil {
			return
		}
		if id, ok := identity(t); ok {
			sk := scopedKey{node: id, polarity: pol}
			if seen[sk] {
				return
			}
			seen[sk] = true
		}
		if app, ok := t.(Apply); ok {
			if _, _, _, rows := RowParts(app); rows {
				visit(app, pol)
			}
		}
		for _, child := range polarizedChildren(t, pol) {
			walk(child.typ, child.polarity)
		}
	}
	walk(t, polarity)
}

// freshCopy is one variable of an instantiation, made once per name so that both
// uses of a variable come back as the same fresh variable.
// CopiedFrom is the variable that Instantiate copied into the variable called
// name, so a fact the checker keeps about the source can be read through an
// instance of it.
func (u *Unifier) CopiedFrom(name string) (string, bool) {
	source, ok := u.copiedFrom[name]
	return source, ok
}

func (u *Unifier) freshCopy(name string, row bool, lacks []string, fresh map[string]Type) Type {
	if f, ok := fresh[name]; ok {
		return f
	}
	v := u.fresh(row, lacks)
	if u.copiedFrom == nil {
		u.copiedFrom = map[string]string{}
	}
	u.copiedFrom[v.name] = name
	fresh[name] = v.typ()
	return fresh[name]
}

// variableName says what a type is when it is a variable: its name, whether it
// stands for a row, its level, and the labels it lacks. It reads them out of the
// value rather than out of the unifier's state, because a type can arrive from
// outside before the unifier has seen it.
func variableName(t Type) (name string, row bool, level int, lacks []string, ok bool) {
	switch t := t.(type) {
	case Var:
		return t.Name, false, t.Level, nil, true
	case RowVar:
		return t.Name, true, t.Level, t.Lacks, true
	}
	return "", false, 0, nil, false
}

// A rowNotation says which of the two row forms a row is written in. The head
// cell of a row says it for the whole row, so the two forms cannot be mixed in
// one row.
type rowNotation uint8

const (
	recordNotation rowNotation = iota
	unionNotation
)

// A rowView is a row read as its members in label order plus whatever stands for
// the rest of it.
type rowView struct {
	entries  []Entry
	rest     Type
	notation rowNotation
}

// splitRow reads a row as members in label order and the rest of it, and it is
// the unifier's normaliser. It makes three calls about the states the
// representation can hold but a row must not:
//
//   - a closed row in tail position is spliced in, because { a: A | { b: B } }
//     and { a: A, b: B } are one row and refusing the first would push the same
//     decision onto every other component;
//   - repeated record labels are refused; union labels are scoped and retain
//     their first-occurrence order;
//   - a chain that changes from record notation to union notation partway is
//     refused, because the head cell says how the whole row prints and a chain
//     with two answers has none.
func splitRow(t Type) (rowView, error) {
	view := rowView{rest: RowEmpty{}}

	switch head := t.(type) {
	case RowEmpty:
		return view, nil
	case RowVar:
		view.rest = head
		return view, nil
	case RowExtend:
		view.entries = append(view.entries, Entry{Label: head.Label, Type: head.Value(), Variance: head.Variance})
		view.rest = head.Tail()
		view.notation = recordNotation
	case RowCase:
		view.entries = append(view.entries, Entry{Label: head.Label, Type: head.Value(), Variance: head.Variance})
		view.rest = head.Tail()
		view.notation = unionNotation
	default:
		return rowView{}, fmt.Errorf("%s is not a row", Print(t))
	}

	// The rest of the row is read the same way and its members join this one's,
	// so a row nested in tail position is not a second row but a longer one.
	for {
		switch tail := view.rest.(type) {
		case RowEmpty:
			view.rest = RowEmpty{}
			return view.done()
		case RowVar:
			return view.done()
		case RowExtend:
			if view.notation != recordNotation {
				return rowView{}, errMixedNotation()
			}
			view.entries = append(view.entries, Entry{Label: tail.Label, Type: tail.Value(), Variance: tail.Variance})
			view.rest = tail.Tail()
		case RowCase:
			if view.notation != unionNotation {
				return rowView{}, errMixedNotation()
			}
			view.entries = append(view.entries, Entry{Label: tail.Label, Type: tail.Value(), Variance: tail.Variance})
			view.rest = tail.Tail()
		default:
			return rowView{}, fmt.Errorf("%s is not a row", Print(view.rest))
		}
	}
}

// done sorts labels stably, so scoped occurrences remain in spine order.
// Records retain the unique-label discipline.
func (v rowView) done() (rowView, error) {
	slices.SortStableFunc(v.entries, byLabel)
	for i := 1; i < len(v.entries); i++ {
		if v.notation == recordNotation && v.entries[i].Label == v.entries[i-1].Label {
			return rowView{}, fmt.Errorf("row label %s appears twice, and a row is a set", v.entries[i].Label)
		}
	}
	return v, nil
}

// joinRow builds a row from members and the rest of it, in the notation the head
// cell of the row already chose.
func joinRow(notation rowNotation, entries []Entry, rest Type) Type {
	row := rest
	if row == nil {
		row = RowEmpty{}
	}
	for i := len(entries) - 1; i >= 0; i-- {
		if notation == unionNotation {
			cell := Case(entries[i].Label, entries[i].Type, row)
			cell.Variance = entries[i].Variance
			row = cell
			continue
		}
		cell := Member(entries[i].Label, entries[i].Type, row)
		cell.Variance = entries[i].Variance
		row = cell
	}
	return row
}

// errMixedNotation reports a row that would print two ways. It is built here,
// where the row is being read, because this is the only place that knows which
// of the two notations the row started in.
func errMixedNotation() error {
	return fmt.Errorf("a row cannot be written as a record in front of a union of cases")
}

// unionLabels joins two sorted label sets into one sorted set, so a set of labels
// has one form however it was built.
func unionLabels(a, b []string) []string {
	if len(a) == 0 && len(b) == 0 {
		return nil
	}
	joined := slices.Concat(a, b)
	slices.Sort(joined)
	return slices.Compact(joined)
}

// labelsOf is the set of labels a set of row members carries.
func labelsOf(entries []Entry) []string {
	labels := make([]string, len(entries))
	for i, e := range entries {
		labels[i] = e.Label
	}
	slices.Sort(labels)
	return labels
}

// extendEffect opens closed R and E rows on an Effect that Instantiation reached
// at positive polarity (design.md#effect-rows-open-at-each-use). Koka's
// instantiateEx/extend in src/Type/Operations.hs opens only the outermost
// function effect (Koka puts effects on arrows); Quill puts Effect in the type,
// so Instantiation walks polarity and opens every positive occurrence instead.
func (u *Unifier) extendEffect(t Apply) Apply {
	r, e, a, ok := RowParts(t)
	if !ok {
		return t
	}
	record, ok := r.(RecordType)
	if !ok {
		return t
	}
	return Apply{Con: t.Con, Args: []Type{Record(u.OpenEffectRow(record.Row())), u.OpenEffectRow(e), a}}
}

// OpenEffectRow extends a closed effect row with a fresh tail, preserving its
// label discipline. Instantiation calls this for Effects at positive polarity;
// composeRows and other callers open each row independently here.
func (u *Unifier) OpenEffectRow(row Type) Type {
	view, err := splitRow(row)
	if err != nil {
		return row
	}
	if _, closed := view.rest.(RowEmpty); !closed {
		return row
	}
	var lacks []string
	if view.notation == recordNotation {
		lacks = labelsOf(view.entries)
	}
	return joinRow(view.notation, view.entries, u.fresh(true, lacks).typ())
}

// SimplifyEffectRows closes unconstrained Effect row tails at generalisation.
// Closing is sound only when that row variable is not constrained elsewhere in
// the type: a second reachable occurrence (another Effect, a record field, a
// nested surface, and so on) means later Instantiate must see the same row, not
// an unrelated closed-then-reopened copy. Rows reachable from function inputs
// stay open for the same reason — the caller still instantiates them.
// A row a constraint of the scheme mentions stays open too: the constraint
// relates it to the rest of the type, as a second occurrence would.
// Closing uses walkPolarizedEffects — the same polarity descent Instantiation
// opens with (design.md#effect-rows-open-at-each-use): only positive Effects are
// closed, so a nested Effect inside a consumed R keeps an open written tail.
func (u *Unifier) SimplifyEffectRows(t Type, constraints []Predicate) error {
	t = u.Resolve(t)
	protected := map[string]bool{}
	for _, constraint := range constraints {
		for _, argument := range constraint.Args {
			walkType(u.Resolve(argument), func(node Type) {
				if v, ok := node.(RowVar); ok {
					protected[v.Name] = true
				}
			})
		}
	}
	walkType(t, func(node Type) {
		if f, ok := node.(Func); ok {
			for _, parameter := range f.Parameters() {
				walkType(parameter, func(input Type) {
					if v, ok := input.(RowVar); ok {
						protected[v.Name] = true
					}
				})
			}
		}
	})
	for name, n := range rowVarOccurrences(t) {
		if n > 1 {
			protected[name] = true
		}
	}
	var failure error
	walkPolarizedEffects(t, 1, func(app Apply, polarity int) {
		if failure != nil || polarity <= 0 {
			return
		}
		failure = u.closeOneEffect(app, protected)
	})
	return failure
}

// rowVarOccurrences distinguishes one occurrence from sharing. Revisit a shared
// parent once so its row variables retain that relation, but cap each node at
// two visits to keep traversal linear in the graph rather than its expansion.
func rowVarOccurrences(t Type) map[string]int {
	counts := map[string]int{}
	visits := map[any]uint8{}
	var walk func(Type)
	walk = func(t Type) {
		if v, ok := t.(RowVar); ok {
			if counts[v.Name] < 2 {
				counts[v.Name]++
			}
			return
		}
		key := nodeKey(t)
		if key != nil {
			if visits[key] == 2 {
				return
			}
			visits[key]++
		}
		for _, child := range typeChildren(t) {
			walk(child)
		}
	}
	walk(t)
	return counts
}

// CloseEffectRows closes all remaining tails at an effect boundary.
func (u *Unifier) CloseEffectRows(t Type) error {
	return u.closeEffectTails(u.Resolve(t), nil)
}

func (u *Unifier) closeEffectTails(t Type, protected map[string]bool) error {
	var failure error
	walkType(t, func(node Type) {
		if failure != nil {
			return
		}
		failure = u.closeOneEffect(node, protected)
	})
	return failure
}

func (u *Unifier) closeOneEffect(node Type, protected map[string]bool) error {
	r, e, _, ok := RowParts(node)
	if !ok {
		return nil
	}
	record, ok := r.(RecordType)
	if !ok {
		return nil
	}
	for _, row := range []Type{record.Row(), e} {
		_, tail := collectRow(row)
		if v, ok := tail.(RowVar); ok && (protected == nil || !protected[v.Name]) {
			if err := u.Unify(v, RowEmpty{}); err != nil {
				return err
			}
		}
	}
	return nil
}

// walkType visits each node once, including graph sharing and cycles.
func walkType(t Type, visit func(Type)) {
	seen := map[any]bool{}
	var walk func(Type)
	walk = func(t Type) {
		key := nodeKey(t)
		if key != nil && seen[key] {
			return
		}
		if key != nil {
			seen[key] = true
		}
		visit(t)
		for _, child := range typeChildren(t) {
			walk(child)
		}
	}
	walk(t)
}

// typeChildren lists the types directly inside a node. Every walk over a type
// uses it, so a new node kind is added in one place.
func typeChildren(t Type) []Type {
	switch node := t.(type) {
	case Apply:
		return node.Args
	case ApplyVar:
		return append([]Type{node.Head}, node.Args...)
	case Func:
		return node.parts
	case RecordType:
		return node.parts
	case UnionType:
		return node.parts
	case RowExtend:
		return node.parts
	case RowCase:
		return node.parts
	case Slotted:
		return []Type{node.Shape()}
	}
	return nil
}

// NormalizeRowVariables returns t with every type variable that stands for a row
// rewritten as a row variable. A name used as a row is a row everywhere
// (design.md#protocols). The parser reads a declared constructor's argument as a
// plain variable before its kind is known, so the same name can reach the
// checker once as Var (in `Fiber<e, a>` or `Deferred<e, a>`) and once as RowVar
// (in Effect's E slot), or only as Var in a constructor argument whose parameter
// is already known to be a row. This pass makes those spellings one variable, so
// Instantiation freshes a row. It preserves node sharing, and returns t unchanged
// when no row name is present.
func NormalizeRowVariables(t Type) Type {
	rows := map[string]RowVar{}
	walkType(t, func(n Type) {
		switch n := n.(type) {
		case RowVar:
			rows[n.Name] = n
		case Apply:
			for i, arg := range n.Args {
				if i >= len(n.Con.Params) || !n.Con.Params[i].Row {
					continue
				}
				switch a := arg.(type) {
				case RowVar:
					rows[a.Name] = a
				case Var:
					if _, found := rows[a.Name]; !found {
						rows[a.Name] = RowVar{Name: a.Name, Level: a.Level}
					}
				}
			}
		}
	})
	if len(rows) == 0 {
		return t
	}
	m := typeMapper{nodes: map[scopedKey]Type{}}
	m.variable = func(v Type) Type {
		if variable, ok := v.(Var); ok {
			if row, found := rows[variable.Name]; found {
				return RowVar{Name: variable.Name, Level: variable.Level, Lacks: row.Lacks}
			}
		}
		return v
	}
	return m.mapType(t)
}

// MapPredicates rewrites every predicate a type states, in an inline refinement and in
// the `requires` demand of a function type, and leaves the shape of t as it is. f receives
// the parameter names of the function types that enclose the predicate. A demand's own
// parameters are in that set.
func MapPredicates(t Type, f func(pred PredicateExpr, bound []string) PredicateExpr) Type {
	m := typeMapper{nodes: map[scopedKey]Type{}}
	m.variable = func(v Type) Type { return v }
	m.inline = func(in Where, _ Type, bound []string) Where {
		in.Predicate = f(in.Predicate, bound)
		return in
	}
	m.precondition = func(p *Precondition, bound []string) *Precondition {
		return &Precondition{Params: p.Params, Predicate: f(p.Predicate, bound)}
	}
	return m.mapType(t)
}

// ExpandPreconditionFacts sets the function that expands a precondition's protocol facts
// where two function types are compared. The checker supplies it, since only the checker
// knows the implementations (design.md#preconditions).
func (u *Unifier) ExpandPreconditionFacts(expand func(p *Precondition, parameters []Type) (*Precondition, bool)) {
	u.expandFacts = expand
}

// IsRigid reports whether v is held as a skolem: a variable its declaration's
// signature leaves to the caller, which the body being checked cannot choose
// (design.md#rigid-and-flexible).
func (u *Unifier) IsRigid(v Var) bool {
	found, ok := u.vars[v.Name]
	return ok && found.rigid
}
