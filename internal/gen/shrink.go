package gen

import "slices"

// Shrink returns a smaller program for which still reports true, found by editing
// a copy of p. still is called only with programs that Validate, and p itself must
// satisfy it. At most budget calls to still are made, because each call may compile
// and run a program.
//
// The edits work on the tree, so every candidate keeps the type each position
// requires: a subtree is replaced by the smallest inhabitant of its own type, by
// one of its own children of that type, or, for a literal, by its zero. Then whole
// declarations that nothing needs are dropped. A change is kept only when still
// stays true, which is how the failure class is preserved.
func Shrink(p *Program, still func(*Program) bool, budget int) *Program {
	s := &shrinker{current: p.Clone(), still: still, budget: budget}
	for progress := true; progress && s.budget > 0; {
		progress = s.dropDeclarations()
		progress = s.weakenDemands() || progress
		progress = s.simplifyExpressions() || progress
	}
	return s.current
}

type shrinker struct {
	current *Program
	still   func(*Program) bool
	budget  int
}

// accepts reports whether the current program, after an edit, is valid and still
// fails the same way. It spends one unit of the budget on a valid program.
func (s *shrinker) accepts() bool {
	if s.budget <= 0 || s.current.Validate() != nil {
		return false
	}
	s.budget--
	return s.still(s.current)
}

// simplifyExpressions makes one pass that restarts after each kept edit, because a
// kept edit detaches the subtree that later sites pointed into.
func (s *shrinker) simplifyExpressions() bool {
	progress := false
	for edited := true; edited && s.budget > 0; {
		edited = false
		var sites []*Expr
		for _, root := range s.current.Roots() {
			root.Walk(func(e *Expr) { sites = append(sites, e) })
		}
		for _, site := range sites {
			if s.replaceSite(site) {
				edited, progress = true, true
				break
			}
		}
	}
	return progress
}

// replaceSite tries each smaller replacement for site and keeps the first that is
// accepted. It restores site when none is.
func (s *shrinker) replaceSite(site *Expr) bool {
	original := *site
	for _, candidate := range s.candidates(site) {
		candidate.Want = original.Want
		*site = *candidate
		if s.accepts() {
			return true
		}
		*site = original
	}
	return false
}

// candidates lists the replacements for site that are smaller than it, smallest
// first.
func (s *shrinker) candidates(site *Expr) []*Expr {
	var out []*Expr
	size := site.Size()
	if zero := zeroLiteral(site); zero != nil {
		out = append(out, zero)
	} else if inhabited := inhabitant(s.current, site.Type); inhabited != nil && size > inhabited.Size() {
		out = append(out, inhabited)
	}
	if site.Type.Kind == KEff && len(site.Type.Errs) > 0 {
		// A handler needs a guarded effect that can fail, which ok(...) cannot be.
		message := mk(NStrLit, StrT())
		out = append(out, mk(NFail, site.Type, message).named(site.Type.Errs[0]))
	}
	for _, child := range children(site) {
		if Equal(child.Type, site.Type) && child.Size() < size {
			out = append(out, child.Clone())
		}
	}
	return out
}

// zeroLiteral returns the zero of a literal that is not already its type's zero.
func zeroLiteral(e *Expr) *Expr {
	switch {
	case e.Tag == NIntLit && e.Int != 0, e.Tag == NStrLit && e.Str != "", e.Tag == NBoolLit && e.Bool:
		return mk(e.Tag, e.Type)
	}
	return nil
}

// children lists every direct sub-expression of e, in any role.
func children(e *Expr) []*Expr {
	out := append([]*Expr(nil), e.Kids...)
	for _, a := range e.Arms {
		out = append(out, a.Body)
	}
	for _, step := range e.Steps {
		out = append(out, step.Expr)
	}
	return out
}

// dropDeclarations removes functions, entries and data types, one at a time, last
// first so a later declaration goes before the earlier one it depends on.
func (s *shrinker) dropDeclarations() bool {
	progress := false
	for i := len(s.current.Lemmas) - 1; i >= 0 && s.budget > 0; i-- {
		saved := s.current
		s.current = saved.WithoutLemmas(map[string]bool{saved.Lemmas[i].Name: true})
		if s.accepts() {
			progress = true
		} else {
			s.current = saved
		}
	}
	for i := len(s.current.Funcs) - 1; i >= 0 && s.budget > 0; i-- {
		saved := s.current.Funcs
		s.current.Funcs = append(append([]*Func(nil), saved[:i]...), saved[i+1:]...)
		if s.accepts() {
			progress = true
		} else {
			s.current.Funcs = saved
		}
	}
	for i := len(s.current.Entries) - 1; i >= 1 && s.budget > 0; i-- {
		entries, steps := s.current.Entries, s.current.Main
		s.current.Entries = append(append([]*Entry(nil), entries[:i]...), entries[i+1:]...)
		s.current.Main = append(append([]*Expr(nil), steps[:i]...), steps[i+1:]...)
		if s.accepts() {
			progress = true
		} else {
			s.current.Entries, s.current.Main = entries, steps
		}
	}
	for i := len(s.current.Services) - 1; i >= 0 && s.budget > 0; i-- {
		services := s.current.Services
		s.current.Services = append(append([]*Service(nil), services[:i]...), services[i+1:]...)
		if s.accepts() {
			progress = true
		} else {
			s.current.Services = services
		}
	}
	for i := len(s.current.Datas) - 1; i >= 0 && s.budget > 0; i-- {
		if s.dropData(i) {
			progress = true
		}
	}
	return progress
}

// dropData removes data type i with the functions whose signature names it, and
// keeps the edit only when the result is accepted.
func (s *shrinker) dropData(i int) bool {
	saved := s.current
	name := saved.Datas[i].Name
	lemmas := map[string]bool{}
	for _, l := range saved.Lemmas {
		if funcMentions(l, name) {
			lemmas[l.Name] = true
		}
	}
	// A copy without the lemmas that name the type, so saved stays what to return to.
	next := saved.WithoutLemmas(lemmas)
	next.Datas = append(append([]Data(nil), next.Datas[:i]...), next.Datas[i+1:]...)
	next.Funcs = nil
	for _, f := range saved.Funcs {
		if !funcMentions(f, name) {
			next.Funcs = append(next.Funcs, f.Clone())
		}
	}
	s.current = next
	if s.accepts() {
		return true
	}
	s.current = saved
	return false
}

func funcMentions(f *Func, data string) bool {
	if typeMentions(f.Result, data) {
		return true
	}
	for _, p := range f.Params {
		if typeMentions(p.Type, data) {
			return true
		}
	}
	return false
}

func typeMentions(t Type, data string) bool {
	if t.Kind == KData && t.Name == data {
		return true
	}
	for _, f := range t.Fields {
		if typeMentions(f.Type, data) {
			return true
		}
	}
	for _, a := range t.Args {
		if typeMentions(a, data) {
			return true
		}
	}
	return t.Elem != nil && typeMentions(*t.Elem, data)
}

// weakenDemands makes the demands of the guarded functions smaller: a refined type
// goes from a parameter, a requires clause loses a conjunct, and a refined type that
// no parameter names is dropped. A call that needed the demand then still holds, so
// the failure the program shows keeps its smaller cause.
func (s *shrinker) weakenDemands() bool {
	progress := false
	for _, f := range s.current.Funcs {
		for i := range f.Params {
			if f.Params[i].Refined == "" || s.budget <= 0 {
				continue
			}
			saved := f.Params[i]
			f.Params[i].Refined = ""
			if s.accepts() {
				progress = true
			} else {
				f.Params[i] = saved
			}
		}
		for i := 0; f.Requires != nil && s.budget > 0 && i < len(conjuncts(f.Requires)); {
			saved := f.Requires
			parts := conjuncts(saved)
			f.Requires = conjoin(slices.Delete(slices.Clone(parts), i, i+1))
			if s.accepts() {
				progress = true
			} else {
				f.Requires = saved
				i++
			}
		}
	}
	for i := len(s.current.Refined) - 1; i >= 0 && s.budget > 0; i-- {
		saved := s.current.Refined
		s.current.Refined = slices.Delete(slices.Clone(saved), i, i+1)
		if s.accepts() {
			progress = true
		} else {
			s.current.Refined = saved
		}
	}
	return progress
}

// conjuncts lists the operands of a tree of `and`.
func conjuncts(e *Expr) []*Expr {
	if e.Tag == NBin && e.Name == "and" {
		return append(conjuncts(e.Kids[0]), conjuncts(e.Kids[1])...)
	}
	return []*Expr{e}
}

// conjoin is the `and` of parts, or nil for none.
func conjoin(parts []*Expr) *Expr {
	if len(parts) == 0 {
		return nil
	}
	out := parts[0]
	for _, p := range parts[1:] {
		out = compare("and", out, p)
	}
	return out
}
