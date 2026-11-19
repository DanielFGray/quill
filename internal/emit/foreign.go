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
// so (design.md#import-javascript). design.md#type-directed-emission made most shapes
// agree, so the one conversion here is a declared Option result
// (design.md#nullable-option). A host call becomes an Effect only where the program
// writes an entry form around it (design.md#effect-members). S23 is what makes the
// sentence above checkable: the checker refuses any declaration that would need a
// conversion this file does not have.

// foreignImport is one import clause an emitted module needs. Module is the
// resolved JavaScript specifier (the configured runtime path
// for a runtime-block member), Default says the clause binds the module's default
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

// readPath reads a dotted path off receiver, one member per segment. Each
// segment may be a string property name.
func readPath(receiver, path string) string {
	for _, segment := range strings.Split(path, ".") {
		receiver = readMember(receiver, segment)
	}
	return receiver
}

// foreignReference is the JavaScript that names a member's target. A path names
// a member of an object (design.md#js-names). A global member's path starts at the
// host global object and is written in place, importing nothing. A module
// member's path starts at the export its first segment names: the module imports
// that export, once for every member under it, and the call reads the rest of the
// path off it, so the object stays the receiver of a method.
func (e *emitter) foreignReference(binding checker.ForeignBinding) string {
	if binding.Module == "" && !binding.Runtime {
		return readPath("globalThis", memberName(binding))
	}
	// A default member's `as` names its local, not a path (memberName).
	if binding.Kind == syntax.ForeignDefault {
		return e.foreignLocal(binding, memberName(binding), binding.Name)
	}
	export, rest, isPath := strings.Cut(memberName(binding), ".")
	if !isPath {
		return e.foreignLocal(binding, export, binding.Name)
	}
	return readPath(e.foreignLocal(binding, export, export), rest)
}

// foreignModule is the JavaScript specifier a member imports from: the emitter's
// configured runtime for a runtime-block member, so the core and the stdlib share
// one module (design.md#runtime-block), and the declared package otherwise.
func (e *emitter) foreignModule(binding checker.ForeignBinding) string {
	if binding.Runtime {
		return e.runtime
	}
	return binding.Module
}

// foreignLocal names one export of a member's module in the emitted module's
// scope, and records the import that binds it. The local is preferred where that
// is a free identifier: the member's own name when the import binds the member,
// and the export's name when it binds an object a path reads, since several
// members may read off it. Otherwise it is a fresh one, which is the emitter's
// temp scheme used for a name it cannot have.
func (e *emitter) foreignLocal(binding checker.ForeignBinding, export, preferred string) string {
	imp := foreignImport{
		Module:  e.foreignModule(binding),
		Default: binding.Kind == syntax.ForeignDefault,
		JSName:  export,
	}
	if local, already := e.importLocals[imp.importKey()]; already {
		return local
	}
	imp.Local = preferred
	if e.taken[imp.Local] || !isJSIdentifier(imp.Local) {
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
	values := e.callArgs(given, stmts)
	rest := make([]string, arity-len(given))
	for i := range rest {
		rest[i] = e.temp("p")
	}
	// An assumed member's result passes through the test of its declared facts in a checked
	// build. The facts may name the parameters, so the given arguments are bound once, to the
	// names the test reads (design.md#assume).
	names := guardScope{}
	supplied := values
	boundArguments := append([]string(nil), values...)
	declaredTypes := checker.DeclaredParams(binding.Type)
	for i, name := range declaredParameterNames(binding.Type) {
		if name == "" {
			continue
		}
		if i < len(values) {
			boundArguments[i] = e.temp("g")
			names[name] = guardName{js: boundArguments[i], kind: declaredTypes[i]}
		} else if i-len(values) < len(rest) {
			names[name] = guardName{js: rest[i-len(values)], kind: declaredTypes[i]}
		}
	}
	guard, guarded := e.foreignResultGuard(binding.Name, e.instanceResult(mark, binding, len(given)), names)
	if guarded {
		// An unnamed argument is an arbitrary expression, so it gets a name too: the wrapper
		// takes every argument as an arrow parameter.
		for i := range boundArguments {
			if boundArguments[i] == values[i] {
				boundArguments[i] = e.temp("g")
			}
		}
		values = boundArguments
	}
	operation := e.foreignOperation(binding, e.callbackArguments(binding, append(append([]string(nil), values...), rest...), declared), declared)
	operation = e.foreignConversion(binding, operation)
	if guarded {
		operation = "(" + guard + ")(" + operation + ")"
		if len(supplied) > 0 {
			operation = "((" + strings.Join(values, ", ") + ") => " + operation + ")(" + strings.Join(supplied, ", ") + ")"
		}
	}
	// A partial application is an arrow over the arguments the call does not supply;
	// every other form is a call, so it binds tightest.
	if len(rest) > 0 {
		return "(" + strings.Join(rest, ", ") + ") => " + operation, precConditional
	}
	return operation, precPostfix
}

// foreignOperation is the JavaScript the call makes: the
// member applied to its arguments, or the receiver read through. A method is a
// member of its receiver and the receiver is its first argument (design.md#foreign-methods), so the
// member is applied to what is left; a property is a read of the receiver and
// takes nothing else.
//
// A member with NO DECLARED PARAMETER is a READ of the JavaScript value, not a
// call. `Math.PI` is a number and `Math.PI()` throws, so a nullary declaration
// names something to read. A runtime member is the exception: its value is an
// Effect the runtime builds by calling the export, so a nullary one is called.
func (e *emitter) foreignOperation(binding checker.ForeignBinding, values []string, declared []types.Type) string {
	switch binding.Kind {
	case syntax.ForeignProperty:
		return readMember(values[0], memberName(binding))
	case syntax.ForeignMethod:
		return readMember(values[0], memberName(binding)) + "(" + strings.Join(values[1:], ", ") + ")"
	}
	reference := e.foreignReference(binding)
	if len(declared) == 0 && !binding.Runtime {
		return reference
	}
	return reference + "(" + strings.Join(values, ", ") + ")"
}

// foreignConversion applies the one conversion a declared result can ask for. An
// Option is Quill's tagged node and JavaScript's is a nullable, so a declared
// Option reads null and undefined as None (design.md#nullable-option); every other shape crosses as it
// stands. S23 is what guarantees this is the only conversion a declaration can need,
// so there is no table of conversions here and no case that refuses.
func (e *emitter) foreignConversion(binding checker.ForeignBinding, operation string) string {
	if binding.Runtime || !checker.OptionAtResult(binding.Type) {
		return operation
	}
	convert := e.useEmitter("fromNullable", "fromNullable")
	if checker.IsPromise(checker.DeclaredResult(binding.Type)) {
		// The Promise settles later: its value is the one that may be absent.
		return operation + ".then(" + convert + ")"
	}
	return convert + "(" + operation + ")"
}

// declaredParameterNames are the names a member's written signature gives its parameters.
func declaredParameterNames(declared types.Type) []string {
	if fn, isFunction := declared.(types.Func); isFunction {
		return fn.ParameterNames()
	}
	return nil
}
