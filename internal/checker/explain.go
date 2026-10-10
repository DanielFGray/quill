package checker

import (
	"fmt"
	"io"
	"strings"
	"sync"

	"quill/internal/syntax"
)

// ExplainUnfold, when set, receives a plain-text block for each demand the facts
// in hand failed to entail: the calls the unfolder spent steps on, whether a cap
// was hit, and the facts at the final entailment (design.md#lemmas). The checker
// computes nothing for it when it is nil. A caller sets it before checking and
// clears it after; checks run while it is set share the one writer.
var ExplainUnfold io.Writer

var explainLock sync.Mutex

// unfoldTrace records one unfoldEntailment pass. A nil trace is the off state:
// every method returns at once, so the unfolder pays one nil test per event.
type unfoldTrace struct {
	checker *Checker
	label   string
	lines   []string
	round   int
	spent   int
	capKind string
	facts   []syntax.Expr
}

func (c *Checker) newUnfoldTrace(label string) *unfoldTrace {
	if ExplainUnfold == nil {
		return nil
	}
	return &unfoldTrace{checker: c, label: label}
}

func (t *unfoldTrace) startRound(round int) {
	if t == nil {
		return
	}
	t.round = round + 1
	t.lines = append(t.lines, fmt.Sprintf("  round %d:", t.round))
}

// attempt records the step spent on a call that has a definition.
func (t *unfoldTrace) attempt(call *syntax.Call, step int, expanded bool) {
	if t == nil {
		return
	}
	t.spent = step
	outcome := "unfolded"
	if !expanded {
		outcome = "no expansion"
	}
	t.lines = append(t.lines, fmt.Sprintf("    step %d: %s: %s", step, t.checker.exprText(call), outcome))
}

// finish records how the unfolding ended and the facts the last entailment saw.
func (t *unfoldTrace) finish(work *unfoldBudget, roundCapped bool, facts []syntax.Expr) {
	if t == nil {
		return
	}
	switch {
	case work.exhausted:
		t.capKind = fmt.Sprintf("step budget exhausted (%d steps)", maxUnfoldSteps)
	case roundCapped:
		t.capKind = fmt.Sprintf("round cap reached (%d rounds) with calls still unfolded", maxUnfoldRounds)
	}
	t.facts = append([]syntax.Expr(nil), facts...)
}

// keep stores a pass that failed, so entails can print it if every pass fails.
func (c *Checker) keepTrace(t *unfoldTrace) {
	if t != nil {
		c.unfoldTraces = append(c.unfoldTraces, t)
	}
}

// flushTraces prints the passes kept for one demand and clears them. A demand that
// was proved prints only when a pass hit a cap.
func (c *Checker) flushTraces(demand syntax.Expr, proved bool) {
	traces := c.unfoldTraces
	c.unfoldTraces = nil
	if len(traces) == 0 || ExplainUnfold == nil {
		return
	}
	if proved {
		capped := false
		for _, t := range traces {
			capped = capped || t.capKind != ""
		}
		if !capped {
			return
		}
	}
	var out strings.Builder
	verdict := "not proved"
	if proved {
		verdict = "proved, but a cap was hit"
	}
	fmt.Fprintf(&out, "== demand: %s (%s)\n", c.exprText(demand), verdict)
	fmt.Fprintf(&out, "   made at: %s\n", c.demandPlace(demand))
	for _, t := range traces {
		fmt.Fprintf(&out, "-- %s\n", t.label)
		for _, line := range t.lines {
			out.WriteString(line + "\n")
		}
		fmt.Fprintf(&out, "  steps spent: %d of %d\n", t.spent, maxUnfoldSteps)
		if t.capKind == "" {
			out.WriteString("  cap hit: no\n")
		} else {
			fmt.Fprintf(&out, "  cap hit: %s\n", t.capKind)
		}
		fmt.Fprintf(&out, "  facts at the final entailment (%d):\n", len(t.facts))
		for _, fact := range t.facts {
			fmt.Fprintf(&out, "    - %s\n", c.exprText(fact))
		}
	}
	explainLock.Lock()
	defer explainLock.Unlock()
	_, _ = io.WriteString(ExplainUnfold, out.String()+"\n")
}

// demandPlace names the first source position found in the demand. A demand the
// checker built from a type has the span of the predicate it came from.
func (c *Checker) demandPlace(demand syntax.Expr) string {
	var span syntax.Span
	walkSyntaxUntil(demand, func(node syntax.Expr) bool {
		if s := node.Info().Span; s.Start.Line != 0 {
			span = s
			return true
		}
		return false
	})
	if span.Start.Line == 0 {
		return c.file + " (no source position)"
	}
	return fmt.Sprintf("%s:%d:%d", c.file, span.Start.Line, span.Start.Column)
}

// exprText prints an expression as the decider reads it. A name that has a
// binding id shows it as name@id: two bindings of one spelling are two terms.
func (c *Checker) exprText(e syntax.Expr) string {
	switch n := e.(type) {
	case *syntax.Name:
		text := n.Text
		// An unfolded call is named "\x00unfold:<module>\x00<name>"; the reader wants the name.
		if strings.HasPrefix(text, "\x00unfold:") {
			text = text[strings.LastIndex(text, "\x00")+1:]
		}
		if id := c.bindings[n]; id != 0 {
			return fmt.Sprintf("%s@%d", text, id)
		}
		return text
	case *syntax.Literal:
		return n.Value
	case *syntax.Call:
		args := make([]string, len(n.Arguments))
		for i, argument := range n.Arguments {
			args[i] = c.exprText(argument)
		}
		return c.exprText(n.Function) + "(" + strings.Join(args, ", ") + ")"
	case *syntax.Binary:
		return "(" + c.exprText(n.Left) + " " + operatorText(n.Operator) + " " + c.exprText(n.Right) + ")"
	case *syntax.Unary:
		return operatorText(n.Operator) + " " + c.exprText(n.Operand)
	case *syntax.Construct:
		fields := make([]string, len(n.Fields))
		for i, field := range n.Fields {
			fields[i] = field.Name + ": " + c.exprText(field.Value)
		}
		return c.exprText(n.Constructor) + " { " + strings.Join(fields, ", ") + " }"
	case *syntax.Array:
		elements := make([]string, len(n.Elements))
		for i, element := range n.Elements {
			elements[i] = c.exprText(element.Value)
			if element.Spread {
				elements[i] = "..." + elements[i]
			}
		}
		return "[" + strings.Join(elements, ", ") + "]"
	case *syntax.Select:
		return c.exprText(n.Value) + "." + n.Field
	}
	return fmt.Sprintf("<%T>", e)
}

func operatorText(k syntax.Kind) string {
	return k.String()
}
