package emit

import (
	"sort"
	"strconv"
	"strings"

	"quill/internal/checker"
	"quill/internal/syntax"
	"quill/internal/types"
)

// A foreign member is DIRECT wherever the JavaScript shape and the Quill
// representation already agree, and converted only where the declared type says
// so (design.md#import-javascript). design.md#type-directed-emission made most shapes agree, so the conversions here are two: a
// declared Option result (design.md#nullable-option), and the boundary every Effect-returning member
// is wrapped in (design.md#effect-members, design.md#js-error, design.md#sync-or-async). S23 is what makes that last sentence
// checkable: the checker refuses any declaration that would need a conversion
// this file does not have.

// runtimeForeignModule is the canonical foreign specifier for the compiler's
// configured runtime. Emission resolves it to the emitter's runtime path before
// import keys are built, so stdlib and core share one module (design.md#import-javascript).
const runtimeForeignModule = "quill/runtime"

// foreignImport is one import clause an emitted module needs. Module is the
// resolved JavaScript specifier (quill/runtime already rewritten to the
// configured runtime path), Default says the clause binds the module's default
// export, and JSName is the export's name on the other side. One clause binds
// one local, so two Quill members naming one export share it.
type foreignImport struct {
	Module  string
	Default bool
	JSName  string
	Local   string
}

// clause is the clause as it appears in the import statement: the export's own
// name where that is the local, and an alias where the declaration renamed it.
func (i foreignImport) clause() string {
	name := jsName(i.JSName)
	if name == i.Local {
		return i.Local
	}
	return name + " as " + i.Local
}

// importKey is what makes two members share one clause: the same module, the
// same export, and the same kind of export, since a default export and a named
// export of the same spelling are different bindings.
func (i foreignImport) importKey() string {
	kind := "named"
	if i.Default {
		kind = "default"
	}
	return i.Module + "\x00" + kind + "\x00" + i.JSName
}

// jsName is a JavaScript name as it is written in source. A name that is not an
// identifier is a STRING name (ES2022), because a package may export one and
// `as "data-fns"` is how a program binds it. The string form is what the import
// statement needs, which is why such a name is always aliased rather than written
// bare.
func jsName(name string) string {
	if isJSIdentifier(name) {
		return name
	}
	return strconv.Quote(name)
}

// isJSIdentifier reports whether a name can be written bare in JavaScript. The
// test is a JavaScript one and not a Quill one: what matters is whether the
// emitted source parses.
func isJSIdentifier(name string) bool {
	if name == "" {
		return false
	}
	for i, r := range name {
		switch {
		case r == '_' || r == '$':
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z':
		case r >= '0' && r <= '9':
			if i == 0 {
				return false
			}
		default:
			return false
		}
	}
	return true
}

// bindForeignMembers records what emission may be asked to call and which names
// the module already spends. A member's name is a value name like any other, so
// the same names are reserved: a foreign local that collided with one of them
// would shadow it, and a module that shadows a helper is a module whose every
// other use of that helper reads the wrong value.
//
// A ForeignType binds no value, so it is not here: the prelude's Unknown is
// declared as one and names no JavaScript target. A public member's Quill export
// reuses its source name, so that name is taken before any JavaScript import
// local is chosen (design.md#foreign-export).
func (e *emitter) bindForeignMembers(program *checker.Program) {
	e.foreign = make(map[string]checker.ForeignBinding, len(program.Foreign))
	for _, binding := range program.Foreign {
		if binding.Kind == syntax.ForeignType || e.topLevel[binding.Name] {
			continue
		}
		e.foreign[binding.Name] = binding
	}
	e.taken = make(map[string]bool, len(e.topLevel)+len(emitterNeededGlobals())+1)
	for name := range e.topLevel {
		e.taken[name] = true
	}
	for _, name := range emitterNeededGlobals() {
		e.taken[name] = true
	}
	e.importLocals = map[string]string{}
	// main is the binding the hazard order does not carry.
	if program.Main != nil {
		e.taken["main"] = true
	}
	for _, binding := range program.Foreign {
		if binding.Public && binding.Kind != syntax.ForeignType {
			e.taken[binding.Name] = true
		}
	}
}

// emitPublicForeignExports writes one Quill value export per public foreign
// member. The JavaScript import stays in this module; importers receive these
// wrappers, not a second host binding (design.md#foreign-export). separated is true
// when earlier module text already occupies the body, so the first export is
// separated by a blank line.
func (e *emitter) emitPublicForeignExports(program *checker.Program, separated bool) {
	wrote := false
	for _, binding := range program.Foreign {
		if !binding.Public || binding.Kind == syntax.ForeignType {
			continue
		}
		if separated || wrote {
			e.str("\n")
		}
		wrote = true
		mark := &checker.Name{Text: binding.Name}
		e.str(e.bindingHead(binding.Name))
		use, _ := e.foreignUse(mark, binding, nil, nil)
		e.str(use)
		e.str(";\n")
	}
}

// emitForeignImports writes one statement per module the emitted code imports
// from, named exports sorted so the file reads the same on two runs, and the
// default export of a module on its own statement because it is a different
// binding of the same module rather than another name in the same clause.
func (e *emitter) emitForeignImports() {
	named := map[string][]string{}
	defaults := map[string][]string{}
	for _, imp := range e.imports {
		if imp.Default {
			defaults[imp.Module] = append(defaults[imp.Module], imp.Local)
			continue
		}
		named[imp.Module] = append(named[imp.Module], imp.clause())
	}
	modules := make([]string, 0, len(named)+len(defaults))
	for module := range named {
		modules = append(modules, module)
	}
	for module := range defaults {
		if _, hasNamed := named[module]; !hasNamed {
			modules = append(modules, module)
		}
	}
	sort.Strings(modules)
	for _, module := range modules {
		if locals := defaults[module]; len(locals) > 0 {
			sort.Strings(locals)
			e.f("import %s from %s;\n", strings.Join(locals, ", "), strconv.Quote(module))
		}
		clauses := named[module]
		if len(clauses) == 0 {
			continue
		}
		sort.Strings(clauses)
		e.f("import { %s } from %s;\n", strings.Join(clauses, ", "), strconv.Quote(module))
	}
}

// foreignMember is the binding a name refers to, when it refers to a foreign
// member. A local of the same name shadows the member, so the call passes the
// local and none of the member's arguments cross.
func (e *emitter) foreignMember(name string) (checker.ForeignBinding, bool) {
	if e.locals[name] {
		return checker.ForeignBinding{}, false
	}
	binding, isForeign := e.foreign[name]
	return binding, isForeign
}

// memberName is a member's name on the other side: the `as` target when the
// declaration gave one and the member's own name when it did not (design.md#js-names). A
// default member's `as` names the local its default import binds, because a
// default export has no name to overload.
func memberName(binding checker.ForeignBinding) string {
	if binding.JSName != "" {
		return binding.JSName
	}
	return binding.Name
}

// readMember is the JavaScript that reads one member off something: the dotted
// form where the name is an identifier, the computed form where it is a string
// name.
func readMember(receiver, name string) string {
	if isJSIdentifier(name) {
		return receiver + "." + name
	}
	return receiver + "[" + strconv.Quote(name) + "]"
}

// Global declarations name properties of the host global object, not lexical
// Quill bindings. Each path segment may also be a string property name.
func readPath(path string) string {
	segments := strings.Split(path, ".")
	out := "globalThis"
	for _, segment := range segments {
		out = readMember(out, segment)
	}
	return out
}

// foreignReference is the JavaScript that names a member's target: a global
// member's path written in place, or the local a module member's import binds.
func (e *emitter) foreignReference(binding checker.ForeignBinding) string {
	if binding.Module == "" {
		return readPath(memberName(binding))
	}
	return e.foreignLocal(binding)
}

// resolveForeignModule maps the canonical runtime foreign specifier to the
// emitter's configured runtime path. Every other module string is unchanged.
func (e *emitter) resolveForeignModule(module string) string {
	if module == runtimeForeignModule {
		return e.runtime
	}
	return module
}

// foreignLocal names a module member in the emitted module's scope, and records
// the import that binds it. The local is the member's own name where that name
// is free, and a fresh one where it is not, which is the emitter's temp scheme
// used for a name it cannot have.
func (e *emitter) foreignLocal(binding checker.ForeignBinding) string {
	imp := foreignImport{
		Module:  e.resolveForeignModule(binding.Module),
		Default: binding.Kind == syntax.ForeignDefault,
		JSName:  memberName(binding),
	}
	if local, already := e.importLocals[imp.importKey()]; already {
		return local
	}
	imp.Local = binding.Name
	if e.taken[imp.Local] {
		imp.Local = e.temp("foreign")
	}
	e.taken[imp.Local] = true
	e.importLocals[imp.importKey()] = imp.Local
	e.imports = append(e.imports, imp)
	return imp.Local
}

// foreignUse emits a member operation with its full declared parameter list. A member value
// with parameters is represented by a function of that full arity.
func (e *emitter) foreignUse(mark checker.Expr, binding checker.ForeignBinding, given []checker.Expr, stmts *[]string) (string, int) {
	declared := checker.DeclaredParams(binding.Type)
	arity := len(declared)
	if len(given) > arity {
		// The member's result is a function, so the later call applies to that result.
		extra := e.callArgs(given[arity:], stmts)
		saturated, _ := e.foreignUse(mark, binding, given[:arity], stmts)
		return saturated + applySingly(extra), precPostfix
	}
	// Host members that take Effect-returning callbacks need CurrentDispatcher so the
	// host's later call runs as a fiber (design.md#effect-callbacks). An `effect` member
	// is different: Quill's own runtime calls those callbacks and expects Effect values
	// back, so wrapping them would hand the runtime a Promise-producing arrow instead
	// (design.md#effect-members).
	dispatch := ""
	if binding.Kind != syntax.ForeignEffect {
		for _, param := range declared {
			if checker.ReturnsEffect(param) {
				dispatch = e.temp("d")
				break
			}
		}
	}
	// Callback wrapping follows declared parameter positions, including when a member value
	// is passed as a function. ForeignEffect leaves those positions unchanged.
	values := e.callArgs(given, stmts)
	rest := make([]string, arity-len(given))
	for i := range rest {
		rest[i] = e.temp("p")
	}
	// An assumed member's result passes through the test of its declared facts in a checked
	// build. The facts may name the parameters, so the given arguments are bound once, to the
	// names the test reads (design.md#assume).
	names := map[string]string{}
	supplied := values
	boundArguments := append([]string(nil), values...)
	for i, name := range declaredParameterNames(binding.Type) {
		if name == "" {
			continue
		}
		if i < len(values) {
			boundArguments[i] = e.temp("g")
			names[name] = boundArguments[i]
		} else if i-len(values) < len(rest) {
			names[name] = rest[i-len(values)]
		}
	}
	guard, guarded := e.assumedGuard(binding.Name, checker.DeclaredResult(binding.Type), names)
	if guarded {
		values = boundArguments
	}
	operation := e.foreignOperation(binding, e.foreignArgs(append(append([]string(nil), values...), rest...), declared, dispatch), declared, deferredResult(binding))
	performs := binding.Kind != syntax.ForeignEffect && checker.IsEffectResult(checker.DeclaredResult(binding.Type))
	if performs {
		// Both boundary steps on one call: a throw captured on the channel the
		// declared E picks, and the answer adopted on the same channel (design.md#js-error, design.md#sync-or-async).
		operation = e.use("Perform") + "(() => " + e.foreignConversion(binding, operation) + ", " + strconv.FormatBool(typedChannel(binding.Type)) + ")"
	} else {
		// An `effect` member returns a runtime Effect value and a pure member returns
		// its own, so neither is wrapped (design.md#effect-members).
		operation = e.foreignConversion(binding, operation)
	}
	if guarded {
		operation = "(" + guard + ")(" + operation + ")"
		if len(supplied) > 0 {
			operation = "((" + strings.Join(values, ", ") + ") => " + operation + ")(" + strings.Join(supplied, ", ") + ")"
		}
	}
	if dispatch != "" {
		// The dispatcher read goes OUTSIDE the boundary, and that order is the whole
		// of it: a dispatcher is an Effect, so reading one inside the thunk a Perform
		// calls hands Perform a description of the read rather than the host's answer,
		// and the run settles on the description. It goes outside the CLOSURE too, or a
		// callback invocation reads one dispatcher for that call.
		operation = "(" + dispatch + ") => " + operation
		operation = e.marked(e.use("FlatMap"), mark) + "(" + e.use("CurrentDispatcher") + "(), " + operation + ")"
	}
	// A partial application is an arrow over the arguments the call does not supply;
	// every other form is a call, so it binds tightest.
	if len(rest) > 0 {
		return "(" + strings.Join(rest, ", ") + ") => " + operation, precConditional
	}
	return operation, precPostfix
}

// deferredResult reports whether a member's result is a runtime Effect, which is
// what makes it a CALL rather than a read.
func deferredResult(binding checker.ForeignBinding) bool {
	return binding.Kind == syntax.ForeignEffect || checker.IsEffectResult(checker.DeclaredResult(binding.Type))
}

// foreignOperation is the JavaScript the call makes, before any boundary: the
// member applied to its arguments, or the receiver read through. A method is a
// member of its receiver and the receiver is its first argument (design.md#foreign-methods), so the
// member is applied to what is left; a property is a read of the receiver and
// takes nothing else.
//
// A member with NO DECLARED PARAMETER is a READ of the JavaScript value, not a
// call. `Math.PI` is a number and `Math.PI()` throws, so a nullary declaration
// names something to read whatever its kind. A member whose result is an Effect is
// the exception, because an Effect is a DEFERRED computation and a read has to
// happen when it runs rather than when it is named: `Perform(() => Date.now(), ...)`
// is the only reading that stays lazy, and it is what a nullary performing member
// emits. The same holds for an `effect` member, which the runtime calls.
func (e *emitter) foreignOperation(binding checker.ForeignBinding, values []string, declared []types.Type, deferred bool) string {
	switch binding.Kind {
	case syntax.ForeignProperty:
		return readMember(values[0], memberName(binding))
	case syntax.ForeignMethod:
		return readMember(values[0], memberName(binding)) + "(" + strings.Join(values[1:], ", ") + ")"
	}
	reference := e.foreignReference(binding)
	if len(declared) == 0 && !deferred {
		return reference
	}
	return reference + "(" + strings.Join(values, ", ") + ")"
}

// foreignArgs runs host Effect callbacks through the captured dispatcher.
// An empty dispatcher leaves all arguments unchanged. The list holds this use's
// complete argument list.
func (e *emitter) foreignArgs(values []string, declared []types.Type, dispatch string) []string {
	if dispatch == "" {
		return values
	}
	for i := range values {
		if i < len(declared) && checker.ReturnsEffect(declared[i]) {
			parameter := e.temp("x")
			callback := values[i]
			// A partially applied callback is an arrow, and an arrow's body extends
			// over a following call, so it is parenthesised before it is applied.
			if !isJSIdentifier(callback) {
				callback = "(" + callback + ")"
			}
			values[i] = "(" + parameter + ") => " + dispatch + "(" + callback + "(" + parameter + "))"
		}
	}
	return values
}

// foreignConversion applies the one conversion a declared result can ask for. An
// Option is Quill's tagged node and JavaScript's is a nullable, so a declared
// Option reads null and undefined as None (design.md#nullable-option); every other shape crosses as it
// stands. S23 is what guarantees this is the only conversion a declaration can need,
// so there is no table of conversions here and no case that refuses.
func (e *emitter) foreignConversion(binding checker.ForeignBinding, operation string) string {
	if !checker.OptionAtResult(binding.Type) {
		return operation
	}
	return e.useEmitter("fromNullable", "fromNullable") + "(" + operation + ")"
}

// typedChannel reports whether a host failure in this member is a typed failure
// or a defect, which design.md#js-error gives to the member's DECLARED error row: a host
// failure is typed when that row holds the JsError case, and a defect otherwise.
// The row read here is the author's, with P26's union holes already filled in
// (checker.resolvedForeign), so `(JsError)` is that case and `e` is not.
//
// A bare `e` is a DEFECT on purpose. The member promises whatever the caller
// instantiates e to, and the caller chose it; dropping a JsError into that choice
// breaks the promise, so a member that left its row open is a member that said it
// cannot fail in any channel it can be used at.
func typedChannel(declared types.Type) bool {
	_, errorRow, _, isEffect := types.EffectParts(checker.DeclaredResult(declared))
	if !isEffect {
		return false
	}
	return checker.HoldsCase(errorRow, "JsError")
}

// declaredParameterNames are the names a member's written signature gives its parameters.
func declaredParameterNames(declared types.Type) []string {
	if fn, isFunction := declared.(types.Func); isFunction {
		return fn.ParameterNames()
	}
	return nil
}
