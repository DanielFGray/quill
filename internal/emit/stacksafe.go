package emit

import (
	"slices"
	"strings"

	"quill/internal/checker"
)

// Unsupported, and owned by the export slice (design.md#stacksafe-exports): a marked
// function is emitted under its own name `f(args, $d)`, not as the deep entry `f$d`
// beside a plain-arity `f(args)`. Quill callers in this module are correct (an
// unmarked caller passes 0). A JavaScript caller, or `xs.map(f)`, that reaches a
// marked export gets no depth, or the array index as the depth. Until that slice
// lands, do not publish a marked function to JavaScript.

// depthLimit is LIMIT of design.md#stacksafe-limit: a marked function that
// receives a deeper `$d` continues in its generator copy under the driver.
const depthLimit = "1000"

// The body of a marked function is lowered once, to text that holds these
// tokens where the plain form and the generator copy differ. renderDeep then
// writes the two forms from that one text, so they cannot drift apart
// (design.md#stacksafe-mechanism). The emitter never emits a control byte, so a
// token cannot collide with real output.
const (
	callOpen  = "\x01" // callOpen ref callSep arguments callClose: a call to a marked function
	callSep   = "\x02"
	callClose = "\x03"
	iifeOpen  = "\x04" // iifeOpen body iifeClose: an arrow the emitter calls at once
	iifeClose = "\x05"
)

// stacksafeNames maps each marked top-level function of the program to the local
// name it is emitted under.
func stacksafeNames(program *checker.Program, renamed map[string]string) map[string]bool {
	names := map[string]bool{}
	for source, marked := range program.Marked {
		if !marked {
			continue
		}
		if local, ok := renamed[source]; ok {
			source = local
		}
		names[source] = true
	}
	return names
}

// markedCallee reports whether a call head names a marked top-level function of
// this module, as opposed to a local that shadows its name.
func (e *emitter) markedCallee(head checker.Expr) (*checker.Name, bool) {
	name, ok := head.(*checker.Name)
	if !ok || e.locals[name.Text] {
		return nil, false
	}
	if e.importedMarked[name.Text] && e.deepFrame {
		refuse("stacksafe: %s is imported with the stacksafe mark, and a marked function cannot call it until the deep entry of an export exists (design.md#stacksafe-exports)", name.Text)
	}
	return name, e.stacksafe[name.Text]
}

// markedCall emits a call to a marked function. Inside a marked function's own
// frame it writes a token that both forms render: `f(args, $d + 1 | 0)` in the
// plain form and `(yield f$g(args))` in the copy. Anywhere else the caller has
// no depth to pass, so the call starts a fresh count at 0.
func (e *emitter) markedCall(name *checker.Name, args []checker.Expr, stmts *[]string) string {
	values := make([]string, 0, len(name.Info().Dictionaries)+len(args)+1)
	for _, source := range name.Info().Dictionaries {
		values = append(values, e.dictionaryValue(source))
	}
	values = append(values, e.callArgs(args, stmts)...)
	ref := e.referenceName(name)
	if !e.deepFrame {
		return ref + "(" + strings.Join(append(values, "0"), ", ") + ")"
	}
	return callOpen + ref + callSep + strings.Join(values, ", ") + callClose
}

// iife writes an arrow called at once around inner, the text between its braces.
// In a marked function's frame, an arrow that holds a marked call must become a
// generator delegated to with `yield*` in the copy, because `yield` is not legal
// inside an arrow; the token lets renderDeep write that form.
func (e *emitter) iife(inner string) string {
	if e.deepFrame && strings.Contains(inner, callOpen) {
		return iifeOpen + inner + iifeClose
	}
	return "(() => {" + inner + "})()"
}

// markedFunction emits a marked top-level function: the plain form with a
// trailing `$d`, and (held in e.generatorCopy until the binding's line ends) the
// generator copy. Both come from one lowering of the body.
func (e *emitter) markedFunction(bind checker.Binding) {
	if _, ok := bind.Value.(*checker.Lambda); !ok {
		refuse("stacksafe: %s is marked but is not a function literal", bind.Name)
	}
	params, body := lambdaChain(bind.Value)
	if isEffectType(body.Info().Type) {
		refuse("stacksafe: %s returns an Effect, and a marked function must compute a value", bind.Name)
	}
	e.refuseMarkedClosures(bind.Name, body)

	self := map[string]bool{bind.Name: true}
	body = checker.ResolveMemberAliases(checker.UniquifyLocals(body, self, e.temp), self, params)
	oldDictionaryParams := e.dictionaryParams
	dictionaryParams := make([]string, len(bind.Dictionaries))
	for i := range dictionaryParams {
		dictionaryParams[i] = e.fresh("dictarg")
	}
	e.dictionaryParams = dictionaryParams
	defer func() { e.dictionaryParams = oldDictionaryParams }()
	allParams := append(append([]string{}, dictionaryParams...), params...)

	// The body is lowered into a scratch writer: its text holds tokens until
	// renderDeep writes it twice.
	e.entryChecks = e.demandChecks(bind, params)
	lowering := e.beginDeepLowering(true)
	var block bool
	e.withLocals(allParams, func() {
		e.stack = append(e.stack, tailContext{name: bind.Name, params: params, dictionaries: dictionaryParams})
		defer func() { e.stack = e.stack[:len(e.stack)-1] }()
		block = e.blockBody(body)
	})
	plain, generatorCopy := e.deepForms(bind.Name, allParams, lowering.finish(block))
	e.str(plain)
	e.generatorCopy = generatorCopy
}

// deepLowering is the scratch state of lowering one marked body: the writer the
// body's text goes to, and the writer to restore. A nil deepLowering is an
// unmarked body, which writes where it always did.
type deepLowering struct {
	e     *emitter
	saved *writer
}

// beginDeepLowering redirects output into a scratch writer and enters the marked
// function's own frame. The scratch writer has no origin, so source-map marks
// inside the body are not recorded, as for a lambda.
func (e *emitter) beginDeepLowering(marked bool) *deepLowering {
	if !marked {
		return nil
	}
	l := &deepLowering{e: e, saved: e.w}
	e.w = newWriter(nil)
	e.deepFrame = true
	return l
}

// finish restores the writer and returns the lowered body as a block. block is
// blockBody's report of whether it wrote a block or a concise expression.
func (l *deepLowering) finish(block bool) string {
	l.e.deepFrame = false
	lowered := l.e.w.text.String()
	l.e.w = l.saved
	if !block {
		return "{\n  return " + lowered + ";\n}"
	}
	return lowered
}

// deepForms renders a lowered block body (one that starts with "{\n") as the
// plain form of the function called name and its generator copy. The copy is a
// whole statement; the plain form is the arrow that follows `export const name =`.
func (e *emitter) deepForms(name string, params []string, lowered string) (plain, generatorCopy string) {
	list := strings.Join(params, ", ")
	prologue := "  if ($d > " + depthLimit + ") return $d === $S ? " + name + "$g(" + list + ") : $deep(" + name + "$g(" + list + "));\n"
	e.stacksafeUsed = true
	e.useEmitter("deep", "deep")
	e.useEmitter("deepGen", "deepGen")
	plain = "(" + strings.Join(append(slices.Clone(params), "$d"), ", ") + ") => {\n" + prologue + strings.TrimPrefix(renderDeep(lowered, false), "{\n")
	generatorCopy = "const " + name + "$g = $deepGen(function* (" + list + ") " + renderDeep(lowered, true) + ");\n"
	return plain, generatorCopy
}

// refuseMarkedClosures stops a marked call that sits inside a function the
// marked function makes, or inside an Effect. A closure runs later and outside
// the frame that holds the depth, so it needs the deep-function convention of
// the closure slice (design.md#stacksafe-calls); emitting a plain call there would
// restart the count at 0 on every level.
func (e *emitter) refuseMarkedClosures(function string, body checker.Expr) {
	walk(body, func(n checker.Expr) bool {
		if !isClosure(n) {
			return true
		}
		walk(n, func(inner checker.Expr) bool {
			if call, ok := inner.(*checker.Call); ok {
				if name, isMarked := e.markedCallee(call.Function); isMarked {
					refuse("stacksafe: %s calls the marked function %s inside a closure or an Effect; the closure slice has not been built", function, name.Text)
				}
			}
			return true
		})
		return false
	})
}

// isClosure reports whether an expression is emitted as a function that runs
// after its enclosing frame returns: a lambda, an Effect, or a monad block.
func isClosure(x checker.Expr) bool {
	switch x.(type) {
	case *checker.Lambda, *checker.Do, *checker.Provide:
		return true
	}
	t := x.Info().Type
	return t != nil && isEffectType(t)
}

// renderDeep writes one form of a lowered body: the plain form when generator is
// false, the generator copy when true.
func renderDeep(text string, generator bool) string {
	type frame struct {
		call      bool
		ref       string
		argsStart int
	}
	var out strings.Builder
	var stack []frame
	for i := 0; i < len(text); i++ {
		switch c := text[i]; string(c) {
		case callOpen:
			end := strings.Index(text[i:], callSep)
			ref := text[i+1 : i+end]
			i += end
			if generator {
				out.WriteString("(yield " + ref + "$g(")
			} else {
				out.WriteString(ref + "(")
			}
			stack = append(stack, frame{call: true, ref: ref, argsStart: out.Len()})
		case callClose:
			top := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			switch {
			case generator:
				out.WriteString("))")
			case out.Len() > top.argsStart:
				out.WriteString(", $d + 1 | 0)")
			default:
				out.WriteString("$d + 1 | 0)")
			}
		case iifeOpen:
			stack = append(stack, frame{})
			if generator {
				out.WriteString("(yield* (function* () {")
			} else {
				out.WriteString("(() => {")
			}
		case iifeClose:
			stack = stack[:len(stack)-1]
			if generator {
				out.WriteString("})())")
			} else {
				out.WriteString("})()")
			}
		default:
			out.WriteByte(c)
		}
	}
	return out.String()
}
