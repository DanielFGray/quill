package emit

import (
	"fmt"
	"strings"

	"quill/internal/checker"
)

// A core kernel is a member of a core namespace whose JavaScript target the
// compiler knows, so the emitter writes that target in place and the call costs
// no runtime helper (design.md#core-kernels). A kernel is a FUNCTION of its
// declared arguments, which is what a call applies and what a bare reference is:
// `String.length` on its own is the same JavaScript as the call, lifted to a
// function of one argument, so a kernel reaches a higher-order function whole
// instead of through a name that reads something else on the other side.
//
// Template is the JavaScript, with one %[n]s per argument in order, and Arity is
// how many those are.
type coreKernel struct {
	Template string
	Arity    int
}

// coreKernels is what each core namespace's members emit as, and a namespace is a
// kernel namespace because every one of its members is a kernel. A method kernel
// reads as the JavaScript method it is, with the receiver first, and a global kernel
// names its own target. Every member here is one JavaScript expression, so none of
// them needs a runtime helper; the added zero on min and max is the one int `/` and `%`
// use (design.md#int-division), because Math.max of two negative zeros is a negative
// zero and no int may be -0.
//
// Three entries are not the JavaScript a reader would guess, and each is here for the
// reason the core states. words cuts at a run of whitespace and reads as none at all
// when it finds none, so the words of " " are an empty array. lines drops the one
// newline that ends the last line, so the lines of "a\nb\n" are two and not three.
// dropEnd is substring and not slice, because a count past the end of the string is a
// count of what is left, and slice reads a negative remainder from the other end and
// keeps the beginning instead.
//
// A member this table does not name is refused rather than emitted as a read of the
// namespace name: that name is the JavaScript global of the spelling, and a read of it
// is a call that silently does something else.
var coreKernels = map[checker.DeclarationID]map[string]coreKernel{
	checker.CoreStringDeclarationID: {
		"length":     {"%[1]s.length", 1},
		"contains":   {"%[1]s.includes(%[2]s)", 2},
		"startsWith": {"%[1]s.startsWith(%[2]s)", 2},
		"take":       {"%[1]s.slice(0, %[2]s)", 2},
		"drop":       {"%[1]s.slice(%[2]s)", 2},
		"dropEnd":    {"%[1]s.substring(0, %[1]s.length - %[2]s)", 2},
		"chars":      {"%[1]s.split(\"\")", 1},
		"lines":      {"%[1]s.replace(/\\n$/, \"\").split(\"\\n\")", 1},
		"words":      {"%[1]s.match(/\\S+/g) || []", 1},
		"split":      {"%[1]s.split(%[2]s)", 2},
		"join":       {"%[1]s.join(%[2]s)", 2},
		"repeat":     {"%[1]s.repeat(%[2]s)", 2},
		"padStart":   {"%[1]s.padStart(%[2]s, %[3]s)", 3},
		"padEnd":     {"%[1]s.padEnd(%[2]s, %[3]s)", 3},
		"trim":       {"%[1]s.trim()", 1},
		"toUpper":    {"%[1]s.toUpperCase()", 1},
		"replace":    {"%[1]s.replaceAll(%[2]s, %[3]s)", 3},
		// head is a prelude member, not a core one: its type names Option, which
		// the core cannot (design.md#core-kernels), so the checker merges the type
		// in when a file imports the prelude. Its emission is still inline, as a
		// String member's is, because the namespace has no runtime object to hang a
		// helper on. The tagged nodes are Option's representation (design.md#nullable-option).
		"head": {"(%[1]s.length === 0 ? { _tag: \"None\" } : { _tag: \"Some\", value: %[1]s.slice(0, 1) })", 1},
	},
	checker.CoreIntDeclarationID: {
		"max": {"(Math.max(%[1]s, %[2]s) + 0)", 2},
		"min": {"(Math.min(%[1]s, %[2]s) + 0)", 2},
		// A numeral is an optional minus, then decimal digits, then a value within
		// the safe-integer range (design.md#int-parse). fromNumeral reads the int a
		// numeral names; the checker proves isNumeral before the runtime reads it,
		// as Array.at's bound is proved before the runtime reads the array.
		"isNumeral":   {"(/^-?\\d+$/.test(%[1]s) && Number.isSafeInteger(Number(%[1]s)))", 1},
		"fromNumeral": {"(Number(%[1]s) + 0)", 1},
		// parse is a prelude member over isNumeral and fromNumeral, merged in when
		// a file imports the prelude, emitted inline for the same reason as head.
		"parse": {"(/^-?\\d+$/.test(%[1]s) && Number.isSafeInteger(Number(%[1]s)) ? { _tag: \"Some\", value: Number(%[1]s) + 0 } : { _tag: \"None\" })", 1},
		// Every safe int is a binary64 value, so toFloat is the value itself.
		"toFloat": {"(%[1]s)", 1},
		// No int is -0 and every int is safe, so String gives the plain numeral.
		"toString": {"String(%[1]s)", 1},
		// fromFloat is a prelude member that truncates, and answers None for the
		// floats Float.trunc refuses: NaN fails both comparisons.
		"fromFloat": {"(%[1]s >= -9007199254740991 && %[1]s <= 9007199254740991 ? { _tag: \"Some\", value: Math.trunc(%[1]s) + 0 } : { _tag: \"None\" })", 1},
	},
	// Each conversion to int adds 0, because Math.trunc, Math.ceil and Math.round
	// of a small negative float make -0 and no int may be -0 (design.md#numbers-and-conditions).
	// round rounds half away from zero, which Math.round does not (it rounds half up).
	checker.CoreFloatDeclarationID: {
		"trunc": {"(Math.trunc(%[1]s) + 0)", 1},
		"round": {"(Math.sign(%[1]s) * Math.round(Math.abs(%[1]s)) + 0)", 1},
		"floor": {"(Math.floor(%[1]s) + 0)", 1},
		"ceil":  {"(Math.ceil(%[1]s) + 0)", 1},
		// parse is a prelude member: an optional minus, decimal digits, an optional
		// fraction and an optional exponent, whose value is finite.
		"parse": {"(/^-?\\d+(\\.\\d+)?([eE][+-]?\\d+)?$/.test(%[1]s) && Number.isFinite(Number(%[1]s)) ? { _tag: \"Some\", value: Number(%[1]s) } : { _tag: \"None\" })", 1},
	},
}

// apply fills the template's arguments, which are the values in declaration
// order.
func (k coreKernel) apply(values []string) string {
	arguments := make([]any, len(values))
	for i, value := range values {
		arguments[i] = value
	}
	return fmt.Sprintf(k.Template, arguments...)
}

// kernelCall emits a call of a core kernel: the JavaScript its declaration
// names, with the checked arguments in place. It reports the precedence of the
// text it wrote and whether the head named a kernel namespace at all, so a
// namespace whose members are all kernels is never emitted as a read of its
// own name.
//
// A template places its arguments bare: a method kernel's receiver stands
// before the dot, and Int.fromFloat's argument stands in comparisons. A
// substituted value must therefore be self-delimiting, or JavaScript
// precedence rebinds it: String.length("ab" ++ "cde") emitted
// "ab" + "cde".length and answered "ab3". Every argument is parenthesised to
// postfix level, which leaves atoms, calls and member reads as they are. The
// one template whose own outermost operator binds looser than a call is
// String.words, whose `|| []` is an or-expression.
func (e *emitter) kernelCall(base *checker.Name, field string, args []checker.Expr, stmts *[]string) (string, int, bool) {
	members, isNamespace := coreKernels[base.Declaration]
	if !isNamespace {
		return "", precPostfix, false
	}
	kernel := kernelOf(members, field, base.Text)
	values := make([]string, len(args))
	for i, arg := range args {
		text, prec := e.jsLowered(arg, stmts)
		values[i] = e.parenthesizeOperand(text, prec, precPostfix, false)
	}
	if len(values) != kernel.Arity {
		refuse("emit: %s.%s takes %d arguments and the call has %d", base.Text, field, kernel.Arity, len(values))
	}
	if base.Declaration == checker.CoreStringDeclarationID && field == "words" {
		return kernel.apply(values), precOr, true
	}
	return kernel.apply(values), precPostfix, true
}

// kernelValue emits a core kernel that is not called, as the function of its
// declared arity that applies it.
func (e *emitter) kernelValue(n *checker.Select) (string, bool) {
	base, isName := n.Value.(*checker.Name)
	if !isName {
		return "", false
	}
	members, isNamespace := coreKernels[base.Declaration]
	if !isNamespace {
		return "", false
	}
	kernel := kernelOf(members, n.Field, base.Text)
	params := make([]string, kernel.Arity)
	for i := range params {
		params[i] = e.temp("k")
	}
	return "(" + strings.Join(params, ", ") + ") => " + kernel.apply(params), true
}

// kernelOf is the one member of a namespace, or a refusal naming the member: a
// core namespace and this table are written together, so a member missing here
// is a compiler gap and not a program's mistake to accommodate.
func kernelOf(members map[string]coreKernel, field, namespace string) coreKernel {
	kernel, named := members[field]
	if !named {
		refuse("emit: %s.%s has no JavaScript target; the core and the emitter disagree", namespace, field)
	}
	return kernel
}
