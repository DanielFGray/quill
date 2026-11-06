package gen

// This file holds the two operators on lemmas. Their judgement is not Validate's: a
// mutant that edits a lemma stays well typed. Its rule is "a lemma's claim holds for
// every argument its requires admits (design.md#lemmas)", and the generator's proof that
// the edit breaks it is the reference evaluator, which finds an argument tuple that
// meets the requires clause and makes the claim false. The checker must then reject the
// lemma, so a lemma it accepts is a soundness finding.

// Search bounds for a counterexample. Integers range over the span the generator draws
// entry arguments from (generator.argument), with the literals of the requires clause
// and their neighbours added. Other types take refutationSamples closed values.
const (
	refutationSamples = 6
	refutationTuples  = 1200
)

// falseClaim edits an accepted lemma into a false one: it changes one literal or
// operator in the claim, or in the body of a function the claim calls, to another of
// the same type. The edit is kept when the evaluator finds a counterexample.
func falseClaim(sites []site, p *Program, src *Source) *Expr {
	var picks []*Expr
	seen := map[*Expr]bool{}
	for _, l := range p.Lemmas {
		for _, root := range claimTerms(p, l) {
			root.Walk(func(x *Expr) {
				if perturbable(x) && !seen[x] {
					seen[x] = true
					picks = append(picks, x)
				}
			})
		}
	}
	node, ok := selectPick(src, picks, func(e *Expr) *Expr { return e })
	if !ok {
		return nil
	}
	switch node.Tag {
	case NIntLit:
		node.Int++
	case NBoolLit:
		node.Bool = !node.Bool
	case NStrLit:
		node.Str += "a"
	case NBin:
		node.Name = swapped[node.Name]
	}
	return node
}

// dropRequires removes one conjunct of an accepted lemma's requires clause, or the whole
// clause. The edit is kept when the evaluator finds a counterexample among the arguments
// the weaker clause now admits. A call that met the clause still meets the weaker one,
// so no entry changes. The site is the lemma's claim, the statement that no longer
// follows from the hypothesis.
func dropRequires(sites []site, p *Program, src *Source) *Expr {
	type pick struct {
		lemma *Func
		// conjunct is the index of the conjunct to remove, or -1 for the whole clause.
		conjunct int
	}
	var picks []pick
	for _, l := range p.Lemmas {
		if l.Requires == nil {
			continue
		}
		picks = append(picks, pick{l, -1})
		if n := len(conjuncts(l.Requires)); n > 1 {
			for i := 0; i < n; i++ {
				picks = append(picks, pick{l, i})
			}
		}
	}
	chosen, ok := selectPick(src, picks, func(k pick) *Expr { return k.lemma.Claim })
	if !ok {
		return nil
	}
	l := chosen.lemma
	if chosen.conjunct < 0 {
		l.Requires = nil
		return l.Claim
	}
	var rest []*Expr
	for i, c := range conjuncts(l.Requires) {
		if i != chosen.conjunct {
			rest = append(rest, c)
		}
	}
	l.Requires = conjoin(rest)
	return l.Claim
}

// refutedBy is the judgement of the lemma operators: it names the lemma the edit at site made false. The edited
// program must still validate, and a lemma counts only when its claim reads the site: the
// site is the claim, or lies under it, or lies under the body of a function it calls.
func refutedBy(p *Program, site *Expr) (string, bool) {
	if p.Validate() != nil {
		return "", false
	}
	for _, l := range p.Lemmas {
		for _, root := range claimTerms(p, l) {
			if holdsNode(root, site) && p.refuted(l) {
				return l.Name, true
			}
		}
	}
	return "", false
}

// claimTerms lists the trees whose meaning a lemma's claim has: the claim, and the body
// of each function it calls by name.
func claimTerms(p *Program, l *Func) []*Expr {
	terms := []*Expr{l.Claim}
	called := map[string]bool{}
	l.Claim.Walk(func(x *Expr) {
		if x.Tag != NCall || called[x.Name] {
			return
		}
		called[x.Name] = true
		for _, f := range p.Funcs {
			if f.Name == x.Name {
				terms = append(terms, f.Body)
			}
		}
	})
	return terms
}

func holdsNode(root, node *Expr) bool {
	found := false
	root.Walk(func(x *Expr) { found = found || x == node })
	return found
}

// perturbable reports whether perturb has an edit for the node: a literal, or an
// operator with a partner of the same operand and result types.
func perturbable(e *Expr) bool {
	switch e.Tag {
	case NIntLit, NBoolLit, NStrLit:
		return true
	case NBin:
		_, ok := swapped[e.Name]
		return ok
	}
	return false
}

// swapped maps an operator to one with the same operand and result types.
var swapped = map[string]string{
	"+": "-", "-": "+", "*": "+", "<": "<=", "<=": "<", ">": ">=", ">=": ">", "==": "!=", "!=": "==", "and": "or", "or": "and",
}

// refuted reports whether the evaluator finds arguments that meet the requires clause of
// l and make its claim false. The search is bounded (refutationTuples), so false means
// "none found", not "none exists".
func (p *Program) refuted(l *Func) bool {
	ev := p.newEvaluator()
	candidates := p.candidateArguments(l)
	index := make([]int, len(candidates))
	for tried := 0; tried < refutationTuples; tried++ {
		ev.fuel = fuelSize
		var env *frame
		bound := true
		for i, param := range l.Params {
			v, err := ev.eval(candidates[i][index[i]], nil)
			if err != nil {
				bound = false
				break
			}
			env = &frame{name: param.Name, val: v, up: env}
		}
		if bound && ev.holds(l.Requires, env) && ev.fails(l.Claim, env) {
			return true
		}
		if !advance(index, candidates) {
			return false
		}
	}
	return false
}

// holds reports whether e, a requires clause that may be absent, evaluates to true.
func (ev *evaluator) holds(e *Expr, env *frame) bool {
	if e == nil {
		return true
	}
	v, err := ev.eval(e, env)
	return err == nil && v.B
}

// fails reports whether the claim evaluates to false. A claim the evaluator cannot run
// is not a counterexample.
func (ev *evaluator) fails(claim *Expr, env *frame) bool {
	v, err := ev.eval(claim, env)
	return err == nil && !v.B
}

// advance steps index to the next tuple of candidates, the last parameter first, and
// reports false when every tuple has been visited.
func advance(index []int, candidates [][]*Expr) bool {
	for i := len(index) - 1; i >= 0; i-- {
		if index[i]++; index[i] < len(candidates[i]) {
			return true
		}
		index[i] = 0
	}
	return false
}

// candidateArguments lists, for each parameter of l, the closed values the search tries.
// The values come from a fixed byte stream, so a search is the same every time it runs.
func (p *Program) candidateArguments(l *Func) [][]*Expr {
	var pool []int64
	if l.Requires != nil {
		l.Requires.Walk(func(e *Expr) {
			if e.Tag == NIntLit {
				pool = append(pool, e.Int-1, e.Int, e.Int+1)
			}
		})
	}
	g := &generator{src: NewSource(refutationBytes()), p: p, stats: &Stats{}}
	out := make([][]*Expr, len(l.Params))
	for i, param := range l.Params {
		if param.Type.Kind == KInt {
			for n := int64(-10); n <= 10; n++ {
				out[i] = append(out[i], intLit(n))
			}
			for _, n := range pool {
				out[i] = append(out[i], intLit(n))
			}
			continue
		}
		for k := 0; k < refutationSamples; k++ {
			out[i] = append(out[i], g.closed(param.Type, 2))
		}
	}
	return out
}

// refutationBytes is the fixed choice stream of the argument search.
func refutationBytes() []byte {
	data := make([]byte, 256)
	for i := range data {
		data[i] = byte(i*73 + 41)
	}
	return data
}
