package gen

import "fmt"

// Lemmas (design.md#lemmas). A lemma is a Func in Program.Lemmas whose result is Proof
// and whose Claim is the predicate P of Proof<P>. Its parameters stand for every value,
// its Requires is the hypothesis, and its body is a case split (if, match), calls of
// earlier lemmas (the induction step is a call of the lemma itself on a field of its
// first parameter) and NProof at each leaf.
//
// The checker accepts or rejects a lemma. The generator never knows which, so a lemma
// the checker rejects is dropped from the program the oracle builds (WithoutLemmas),
// and only an accepted lemma has an oracle: a claim the reference evaluator finds
// false on the arguments of an accepted call, or that the checked run refuses, is a
// finding about the checker.

// LemmaViolation is the first lemma clause the evaluator finds false: the requires
// clause of a call, tested when the call starts, or the claim, tested when it returns.
// The checked run tests the same two places in the same order.
type LemmaViolation struct {
	Lemma string
	// What is "requires" or "claims", the word the checked run's message puts after the
	// lemma's name.
	What string
}

func (v LemmaViolation) String() string { return v.Lemma + " " + v.What }

// LemmaViolation runs the program and returns the first lemma clause that is false, or
// nil when every lemma call the run makes holds.
func (p *Program) LemmaViolation() (*LemmaViolation, error) {
	_, _, violation, err := p.run()
	return violation, err
}

// lemmaCall runs a lemma on its arguments, bound in inner. A false requires clause
// ends the call, as the checked run does at entry. Otherwise the body runs, so the
// calls it makes are tested, and the claim is tested last.
func (ev *evaluator) lemmaCall(fn *Func, inner *frame) (Value, error) {
	if fn.Requires != nil {
		held, err := ev.eval(fn.Requires, inner)
		if err != nil {
			return Value{}, err
		}
		if !held.B {
			ev.violate(fn, "requires")
			return Value{Kind: KProof}, nil
		}
	}
	if _, err := ev.eval(fn.Body, inner); err != nil {
		return Value{}, err
	}
	held, err := ev.eval(fn.Claim, inner)
	if err != nil {
		return Value{}, err
	}
	if !held.B {
		ev.violate(fn, "claims")
	}
	return Value{Kind: KProof}, nil
}

func (ev *evaluator) violate(fn *Func, what string) {
	if ev.violation == nil {
		ev.violation = &LemmaViolation{Lemma: fn.Name, What: what}
	}
}

// LemmaCalls counts the entries that call a lemma.
func (p *Program) LemmaCalls() int {
	n := 0
	for _, e := range p.Entries {
		if len(callsOf(e.Body, p.lemmaNames())) > 0 {
			n++
		}
	}
	return n
}

func (p *Program) lemmaNames() map[string]bool {
	names := map[string]bool{}
	for _, l := range p.Lemmas {
		names[l.Name] = true
	}
	return names
}

// callsOf lists the names in set that a call under e names.
func callsOf(e *Expr, set map[string]bool) []string {
	var out []string
	e.Walk(func(x *Expr) {
		if x.Tag == NCall && set[x.Name] {
			out = append(out, x.Name)
		}
	})
	return out
}

// WithoutLemmas returns a copy of p without the lemmas in drop, without every lemma
// whose body calls one dropped, and without the entries that call any of them (with
// their lines of main). A nil drop removes every lemma. What remains validates when p
// does.
func (p *Program) WithoutLemmas(drop map[string]bool) *Program {
	gone := map[string]bool{}
	for _, l := range p.Lemmas {
		if drop == nil || drop[l.Name] {
			gone[l.Name] = true
		}
	}
	for grew := true; grew; {
		grew = false
		for _, l := range p.Lemmas {
			if !gone[l.Name] && len(callsOf(l.Body, gone)) > 0 {
				gone[l.Name], grew = true, true
			}
		}
	}
	c := p.Clone()
	c.Lemmas, c.Entries, c.Main = nil, nil, nil
	for _, l := range p.Lemmas {
		if !gone[l.Name] {
			c.Lemmas = append(c.Lemmas, l.Clone())
		}
	}
	for i, e := range p.Entries {
		if len(callsOf(e.Body, gone)) == 0 {
			c.Entries = append(c.Entries, e.Clone())
			c.Main = append(c.Main, p.Main[i].Clone())
		}
	}
	return c
}

// Clone deep-copies the function, its requires clause and its claim included.
func (f *Func) Clone() *Func {
	copied := *f
	copied.Params = append([]Param(nil), f.Params...)
	copied.Body = f.Body.Clone()
	if f.Requires != nil {
		copied.Requires = f.Requires.Clone()
	}
	if f.Claim != nil {
		copied.Claim = f.Claim.Clone()
	}
	return &copied
}

// Clone deep-copies the entry.
func (e *Entry) Clone() *Entry {
	copied := *e
	copied.Body = e.Body.Clone()
	return &copied
}

// lemmaNamed returns the lemma in p whose violation text mentions: "<name> claims " or
// "<name> requires ", the words the checked run's refusal starts with.
func (p *Program) lemmaNamed(text string) (string, bool) {
	for _, l := range p.Lemmas {
		for _, what := range []string{" claims ", " requires "} {
			if containsWord(text, l.Name+what) {
				return l.Name, true
			}
		}
	}
	return "", false
}

// containsWord reports whether text holds s at the start of a word, so that l1 does not
// match inside l11.
func containsWord(text, s string) bool {
	for i := 0; i+len(s) <= len(text); i++ {
		if text[i:i+len(s)] == s && (i == 0 || !isIdentByte(text[i-1])) {
			return true
		}
	}
	return false
}

func isIdentByte(b byte) bool {
	return b == '_' || b >= '0' && b <= '9' || b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z'
}

// validateLemmas holds each lemma to the rules of a function and to the rules of a
// lemma: it takes plain values, its requires clause is in the decided fragment, its
// claim is a bool over its parameters, and its body is a Proof. A lemma may call the
// lemmas before it, and itself on a field of its first parameter.
func (v *validator) validateLemmas() error {
	for i, l := range v.p.Lemmas {
		v.callable = append(append([]*Func(nil), v.p.Funcs...), v.p.Lemmas[:i]...)
		v.self, v.sub = l, map[string]bool{}
		if l.Claim == nil || !Equal(l.Result, ProofT()) || len(l.Params) == 0 {
			return fmt.Errorf("lemma %s is not a claim with a Proof result and a parameter", l.Name)
		}
		env := scope{}
		for _, param := range l.Params {
			if param.Refined != "" || !isSimple(param.Type) {
				return fmt.Errorf("lemma %s takes %s as parameter %s", l.Name, param.Type, param.Name)
			}
			env = env.with(param.Name, param.Type)
		}
		if l.Requires != nil {
			if err := v.check(l.Requires, BoolT(), env); err != nil {
				return fmt.Errorf("requires of lemma %s: %w", l.Name, err)
			}
			if _, ok := atomsOf(l.Requires, nil, false); !ok {
				return fmt.Errorf("requires of lemma %s is outside the decided fragment", l.Name)
			}
		}
		env.facts = v.p.bodyFacts(l)
		if err := v.check(l.Claim, BoolT(), env); err != nil {
			return fmt.Errorf("claim of lemma %s: %w", l.Name, err)
		}
		if err := v.check(l.Body, ProofT(), env); err != nil {
			return fmt.Errorf("lemma %s: %w", l.Name, err)
		}
	}
	return nil
}
