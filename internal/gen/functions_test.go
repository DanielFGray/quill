package gen

import "testing"

// functionForms says which function forms a generated program uses and the run
// applied. A form that sits in a branch the run never takes does not count: O2 only
// compares what ran, so the evaluator's record of applied lambdas is the witness.
type functionForms struct {
	letLambda        bool // a let-bound lambda, applied
	recordField      bool // a function read from a record field
	lambdaArgument   bool // a lambda passed to a declared function, applied
	paramApplied     bool // a function-typed parameter applied inside its function
	capturesLocal    bool // a lambda that reads a local name written outside it, applied
	returnedLambda   bool // a lambda a declared function returns, applied
	partial          bool // a partial application with `_`, applied
	effectLambda     bool // a lambda that returns an effect with its own rows, applied
	appliedInPlace   bool // a lambda applied where it is written
	multiParamLambda bool // a lambda of two parameters, applied
}

func functionFormsOf(p *Program, applied map[*Expr]bool) functionForms {
	var f functionForms
	entries := map[string]bool{}
	for _, e := range p.Entries {
		entries[e.Name] = true
	}
	funcs := map[string]*Func{}
	for _, fn := range p.Funcs {
		funcs[fn.Name] = fn
	}
	params := map[string]bool{}
	for _, fn := range p.Funcs {
		for _, param := range fn.Params {
			if param.Type.Kind == KFun {
				params[param.Name] = true
			}
		}
	}
	for _, root := range p.Roots() {
		root.Walk(func(e *Expr) {
			switch e.Tag {
			case NLet:
				value := e.Kids[0]
				f.letLambda = f.letLambda || value.Tag == NLam && applied[value]
			case NField:
				f.recordField = f.recordField || e.Type.Kind == KFun
			case NCall:
				fn := funcs[e.Name]
				for i, arg := range e.Kids {
					if arg.Tag == NLam && fn != nil && fn.Params[i].Type.Kind == KFun && applied[arg] {
						f.lambdaArgument = true
					}
				}
			case NApply:
				head := e.Kids[0]
				f.paramApplied = f.paramApplied || head.Tag == NVar && params[head.Name]
				f.appliedInPlace = f.appliedInPlace || head.Tag == NLam && applied[head]
			case NCapture:
				f.partial = f.partial || applied[e]
			case NLam:
				if !applied[e] {
					return
				}
				f.effectLambda = f.effectLambda || e.Type.Elem.Kind == KEff
				f.multiParamLambda = f.multiParamLambda || len(e.Names) > 1
				f.capturesLocal = f.capturesLocal || capturesLocal(e, entries)
			}
		})
	}
	for _, fn := range p.Funcs {
		if fn.Result.Kind != KFun {
			continue
		}
		fn.Body.Walk(func(e *Expr) { f.returnedLambda = f.returnedLambda || e.Tag == NLam && applied[e] })
	}
	return f
}

// capturesLocal reports whether the lambda reads a name that is bound outside it and
// is not an entry: a parameter, a let, a do step or an arm of the code around it.
func capturesLocal(lam *Expr, entries map[string]bool) bool {
	inside := map[string]bool{}
	lam.Walk(func(e *Expr) {
		for _, n := range e.Names {
			inside[n] = true
		}
		if e.Tag == NLet {
			inside[e.Bind] = true
		}
		for _, a := range e.Arms {
			for _, v := range a.Vars {
				inside[v] = true
			}
		}
		for _, s := range e.Steps {
			inside[s.Bind] = true
		}
	})
	captured := false
	lam.Walk(func(e *Expr) {
		captured = captured || e.Tag == NVar && !inside[e.Name] && !entries[e.Name]
	})
	return captured
}

// firstFunctionProgram returns the first generated program whose forms satisfy want.
func firstFunctionProgram(t *testing.T, what string, want func(functionForms) bool) *Result {
	t.Helper()
	for seed := uint64(0); seed < 800; seed++ {
		result, _, err := Generate(seedBytes(seed, 120+int(seed%100)*3))
		if err != nil {
			continue
		}
		_, applied, err := result.Program.Trace()
		if err == nil && want(functionFormsOf(result.Program, applied)) {
			return result
		}
	}
	t.Fatalf("none of 800 generated programs applies %s", what)
	return nil
}

// Each function form appears in a generated program, the run applies it, and the
// compiled program prints what the evaluator printed (O2).
func TestGeneratedProgramsApplyEachFunctionForm(t *testing.T) {
	forms := []struct {
		name string
		want func(functionForms) bool
	}{
		{"a let-bound lambda", func(f functionForms) bool { return f.letLambda }},
		{"a function read from a record field", func(f functionForms) bool { return f.recordField }},
		{"a lambda passed to a declared function", func(f functionForms) bool { return f.lambdaArgument }},
		{"a function-typed parameter applied", func(f functionForms) bool { return f.paramApplied }},
		{"a lambda that captures a local name", func(f functionForms) bool { return f.capturesLocal }},
		{"a lambda returned from a function", func(f functionForms) bool { return f.returnedLambda }},
		{"a partial application", func(f functionForms) bool { return f.partial }},
		{"a lambda that returns an effect", func(f functionForms) bool { return f.effectLambda }},
		{"a lambda applied where it is written", func(f functionForms) bool { return f.appliedInPlace }},
		{"a lambda of two parameters", func(f functionForms) bool { return f.multiParamLambda }},
	}
	for _, form := range forms {
		t.Run(form.name, func(t *testing.T) {
			result := firstFunctionProgram(t, form.name, form.want)
			if got := check(result.Program, result.Expected); got.Class != classOK {
				t.Fatalf("oracle says %s: %s\n%s", got.Class, got.Detail, result.Program.Source())
			}
		})
	}
}

// The arity operator reaches the two sites a function value has: the application that
// passes too few or too many arguments, and the lambda that takes a parameter its
// type does not list. Each mutant is ill-typed by Validate and rejected by the checker.
func TestArityOperatorReachesFunctionValues(t *testing.T) {
	arity := operatorNamed(t, "arity")
	seen := map[Tag]bool{}
	for pick := byte(0); pick < 8; pick++ {
		m, status := Mutate(withLambda(), arity, NewSource([]byte{pick}))
		if status != Made {
			t.Fatalf("pick %d: status %d", pick, status)
		}
		if v := judge(m); v.Unparsed || !v.Rejected {
			t.Fatalf("pick %d: checker verdict %+v\n%s", pick, v, m.Program.Source())
		}
		seen[m.Site.Tag] = true
	}
	if !seen[NApply] || !seen[NLam] {
		t.Fatalf("arity edited %v, want an application and a lambda among them", seen)
	}
}
