package gen

// This file holds the five operators on refinement facts. Each weakens a fact that a
// call of a guarded function relies on (design.md#narrowing), or strengthens a demand
// the call meets (design.md#refinement-decider). Their judgement is Validate's: it runs
// the generator's own difference-bound closure (refine.go), so a mutant is kept exactly
// when a demand no longer follows from the facts in scope. An edit that leaves every
// demand following is Discarded. The checker must reject a kept mutant, so one it
// accepts is a decider soundness finding.

// weakenGuard turns a strict comparison in a narrowing condition into a non-strict one:
// `<` to `<=`, `>` to `>=`.
func weakenGuard(sites []site, p *Program, src *Source) *Expr {
	var picks []*Expr
	for _, s := range narrowingIfs(sites, p) {
		for _, c := range conjuncts(s.node().Kids[0]) {
			if c.Name == "<" || c.Name == ">" {
				picks = append(picks, c)
			}
		}
	}
	cmp, ok := selectPick(src, picks, func(c *Expr) *Expr { return c })
	if !ok {
		return nil
	}
	cmp.Name += "="
	return cmp
}

// widenOffset moves an int literal of a narrowing condition one step in the direction
// that makes the fact weaker: x + 2 >= y becomes x + 3 >= y, and x - 2 >= y becomes
// x - 1 >= y.
func widenOffset(sites []site, p *Program, src *Source) *Expr {
	type pick struct{ cmp, lit *Expr }
	var picks []pick
	for _, s := range narrowingIfs(sites, p) {
		for _, c := range conjuncts(s.node().Kids[0]) {
			for _, l := range intLiterals(c) {
				picks = append(picks, pick{c, l})
			}
		}
	}
	chosen, ok := selectPick(src, picks, func(k pick) *Expr { return k.lit })
	if !ok {
		return nil
	}
	chosen.lit.Int -= literalSign(chosen.cmp, chosen.lit)
	return chosen.lit
}

// dropConjunct removes one conjunct from a narrowing condition that has several. The
// site is the if, which exists before and after the edit.
func dropConjunct(sites []site, p *Program, src *Source) *Expr {
	type pick struct {
		cond  *Expr
		index int
	}
	var picks []pick
	for _, s := range narrowingIfs(sites, p) {
		for i := range conjuncts(s.node().Kids[0]) {
			if len(conjuncts(s.node().Kids[0])) > 1 {
				picks = append(picks, pick{s.node(), i})
			}
		}
	}
	chosen, ok := selectPick(src, picks, func(k pick) *Expr { return k.cond })
	if !ok {
		return nil
	}
	var rest []*Expr
	for i, c := range conjuncts(chosen.cond.Kids[0]) {
		if i != chosen.index {
			rest = append(rest, c)
		}
	}
	chosen.cond.Kids[0] = conjoin(rest)
	return chosen.cond
}

// dropNarrowing takes a narrowing if away and keeps its then-branch, so the calls in
// it meet their demands with the facts of the enclosing scope alone.
func dropNarrowing(sites []site, p *Program, src *Source) *Expr {
	s := choose(src, narrowingIfs(sites, p))
	if s == nil {
		return nil
	}
	then := s.node().Kids[1]
	*s.slot = then
	return then
}

// strengthenRequires makes the requires clause of a guarded function stricter, and
// names a call of that function as the site, because a requires clause is no node of
// a declaration body. The clause changes in place, so every call of the function meets
// the stricter demand. An edit is either `<=` to `<` (`>=` to `>`) in one comparison,
// or one int literal moved one step toward the stricter fact.
func strengthenRequires(sites []site, p *Program, src *Source) *Expr {
	type pick struct {
		call *Expr
		cmp  *Expr
		// lit is the literal to move, or nil to make the comparison strict.
		lit *Expr
	}
	var picks []pick
	for _, s := range sites {
		call := s.node()
		if call.Tag != NCall {
			continue
		}
		f := p.funcNamed(call.Name)
		if f == nil || f.Requires == nil {
			continue
		}
		for _, c := range conjuncts(f.Requires) {
			if c.Name == "<=" || c.Name == ">=" {
				picks = append(picks, pick{call, c, nil})
			}
			for _, l := range intLiterals(c) {
				picks = append(picks, pick{call, c, l})
			}
		}
	}
	chosen, ok := selectPick(src, picks, func(k pick) *Expr { return k.call })
	if !ok {
		return nil
	}
	if chosen.lit == nil {
		chosen.cmp.Name = chosen.cmp.Name[:1]
	} else {
		chosen.lit.Int += literalSign(chosen.cmp, chosen.lit)
	}
	return chosen.call
}

// narrowingIfs lists the ifs whose condition lies wholly in the decided fragment (so it
// gives facts) and whose then-branch calls a guarded function: the places a fact
// edit can change whether a demand follows.
func narrowingIfs(sites []site, p *Program) []site {
	return where(sites, func(s site) bool {
		e := s.node()
		if e.Tag != NIf {
			return false
		}
		if _, ok := atomsOf(e.Kids[0], nil, false); !ok {
			return false
		}
		calls := false
		e.Kids[1].Walk(func(x *Expr) {
			if f := p.funcNamed(x.Name); x.Tag == NCall && f != nil && f.guarded() {
				calls = true
			}
		})
		return calls
	})
}

func (p *Program) funcNamed(name string) *Func {
	for _, f := range p.Funcs {
		if f.Name == name {
			return f
		}
	}
	return nil
}

// intLiterals lists the int literals of a comparison, in tree order.
func intLiterals(cmp *Expr) []*Expr {
	var out []*Expr
	cmp.Walk(func(x *Expr) {
		if x.Tag == NIntLit {
			out = append(out, x)
		}
	})
	return out
}

// literalSign is the coefficient of the literal lit in the fact the comparison cmp
// states as `lhs <= 0`: the left side minus the right for `<` and `<=`, the right
// minus the left for `>` and `>=`. Raising the literal by one raises the left-hand side
// by that coefficient, which makes the fact stricter when it is positive.
func literalSign(cmp, lit *Expr) int64 {
	sign := termSign(cmp.Kids[0], lit) - termSign(cmp.Kids[1], lit)
	if cmp.Name == ">" || cmp.Name == ">=" {
		sign = -sign
	}
	return sign
}

// termSign is the coefficient of lit in the int term e, which is a sum of variables
// and literals.
func termSign(e, lit *Expr) int64 {
	switch {
	case e == lit:
		return 1
	case e.Tag == NBin && (e.Name == "+" || e.Name == "-"):
		right := termSign(e.Kids[1], lit)
		if e.Name == "-" {
			right = -right
		}
		return termSign(e.Kids[0], lit) + right
	}
	return 0
}
