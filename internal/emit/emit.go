// Package emit lowers a checked Quill program to an ES module that runs against
// the shipped JavaScript runtime.
package emit

import (
	"fmt"
	"sort"
	"strconv"
	"strings"

	"quill/internal/checker"
	"quill/internal/modulepath"
	"quill/internal/syntax"
	"quill/internal/types"
)

// Module is one emitted ES module. Map is nil when the emission had no Origin.
type Module struct {
	JS  string
	Map *SourceMap
	// Refused lists each demand or result guard a checked build could not test, in the
	// order the emitter met them. JS is not a faithful checked module when it is not empty.
	Refused []Unlowerable
}

// Emit renders program as an ES module. runtimeSpecifier is the specifier the
// module imports the runtime from: an absolute file path or a URL, typically the
// path of runtime/js/index.js. The one import form runs under node and in a
// browser, so the output names no node built-in.
//
// Lowering is type-directed (design.md#plain-js-for-pure-code): an expression whose type is not Effect
// emits as plain JavaScript, and only Effect-typed expressions build runtime
// nodes. An Effect value is a plain JS value and is never run because of where
// it sits, so a generic function carries one through unchanged. Functions use
// their declared parameter list (design.md#parameter-lists, design.md#arity-from-type), and each call supplies that list in
// one JavaScript call. Top-level bindings are plain exported consts in
// the hazard order the checker's Program.Order carries (design.md#top-level-order): no IIFE.
func Emit(program *checker.Program, runtimeSpecifier string) string {
	return emit(program, runtimeSpecifier, nil, Options{}).JS
}

// EmitModule emits JavaScript and a separate source map with the selected checks.
func EmitModule(program *checker.Program, runtimeSpecifier string, origin Origin, options Options) Module {
	return emit(program, runtimeSpecifier, &origin, options)
}

// Options selects independent development checks. The zero value emits release code.
type Options struct {
	Tests    bool // Export test Effects and their source-order list.
	Checked  bool // Assert discharged demands at run time.
	CheckInt bool // Check each int arithmetic result against the safe-integer contract.
}

func emit(program *checker.Program, runtimeSpecifier string, origin *Origin, options Options) Module {
	program = specialiseOperators(program)
	program, renamedTop := renameReserved(program)
	outputs, err := modulepath.OutputNames(program.ModulePaths)
	if err != nil {
		refuse("module output: %s", err)
	}
	moduleName := ""
	if origin != nil {
		moduleName = origin.Name
	}
	e := &emitter{
		runtime:           runtimeSpecifier,
		moduleName:        moduleName,
		locals:            map[string]bool{},
		localNames:        map[string]string{},
		topLevel:          map[string]bool{},
		linear:            map[string]linearPlan{},
		dictionaryNames:   map[string]string{},
		dictionaryImports: map[string]dictionaryImport{},
		modulePath:        program.ModulePath,
		moduleOutputs:     outputs,
		w:                 newWriter(origin),
		checked:           options.Checked,
		checkInt:          options.CheckInt,
		data:              program.DataShape,
		dataGuards:        map[string]string{},
		wrappers:          map[string]string{},
		exportGuards:      map[string]exportGuard{},
		refinements:       program.Refinements,
		bodilessFacts:     program.BodilessFacts,
		inlineTests:       program.InlineTests,
		primitiveFacts:    program.PrimitiveFacts,
		assumed:           assumedNames(program),
		renamedTop:        renamedTop,
	}
	e.stacksafe = stacksafeNames(program, renamedTop)
	e.importedMarked = renameKeys(program.ImportedMarked, renamedTop)
	e.lemmas = program.Lemmas
	e.linear = analyzeLinear(program)
	e.file(program, options.Tests)
	return Module{JS: e.w.text.String(), Map: e.w.sourceMap(), Refused: e.refused}
}

type emitter struct {
	moduleOutputs map[string]string
	runtime       string
	moduleName    string
	// Only names referenced by emitted code need a JavaScript import. Types and
	// inline constructors leave no such reference.
	valueReferences map[checker.DeclarationID]bool
	// checked selects a checked build: entryChecks returns the run-time assertions.
	checked bool
	// refused collects the refusals attempt recorded.
	refused       []Unlowerable
	checkInt      bool
	intChecksUsed bool
	// data answers checker.Program.DataShape, which the boundary walk reads declared types through.
	data func(types.Apply) (*checker.Derivation, bool)
	// dataGuards maps a data type at a position of the boundary walk to the named function that
	// guards it, and guardDefs holds those functions, which the module defines before its body.
	dataGuards map[string]string
	// needs memoises the boundary walk's classification of each type, and wrappers names the
	// WeakMap that gives a function value one wrapper per direction.
	needs     needMemo
	wrappers  map[string]string
	guardDefs []string
	// exportGuards holds the guard of each public binding that a -check-int build tests at the
	// boundary (design.md#guarantee condition 1), by the binding's local name.
	exportGuards map[string]exportGuard
	// refinements maps each refined type this module can name to its declaring
	// module and predicate text (checker.Program.Refinements).
	refinements map[string]checker.Refinement
	// bodilessFacts names the facts a checked build cannot test (checker.Program.BodilessFacts).
	bodilessFacts map[checker.FactKey]bool
	// inlineTests are the checker's typed tests of the inline refinements a checked build
	// tests (checker.Program.InlineTests).
	inlineTests map[checker.InlineSite]*checker.CheckedClause
	// primitiveFacts are the facts of the inline operator dictionaries, which a checked
	// build adds to them (checker.Program.PrimitiveFacts).
	primitiveFacts map[checker.ImplementationKey][]checker.CheckedFact
	// assumed names the bindings and foreign members the module declares with `assume`; a checked
	// build tests the result facts of their declared types (design.md#assume).
	assumed map[string]bool
	// renamedTop maps each top-level binding renameReserved renamed to its new name.
	renamedTop map[string]string
	// entryPicks is the $build pick of each entry the build makes (design.md#run-entry).
	entryPicks map[string]int
	// built holds the module's values that each build makes (checker.Program.Built).
	// They are consts of the $build generator, not of the module, and main and each
	// test read them from a build they run first (design.md#build-steps).
	built map[string]bool
	// layerImports maps each module whose default layer this module builds to the
	// local name it imports that layer under.
	layerImports map[string]string
	// entryChecks holds the assertions the next blockBody writes before the body.
	// blockBody takes them when it starts, so a nested body never sees them.
	entryChecks []string
	// entryEffect is the clause a function tests inside its own Effect; blockBody takes it with entryChecks.
	entryEffect *entryEffect
	// locals holds every name the current scope binds: parameters, match
	// bindings, lifted let bindings, imports.
	locals map[string]bool
	// localNames maps shadowed source bindings to distinct JavaScript names.
	localNames map[string]string
	// topLevel reserves module names while foreign members are bound.
	topLevel map[string]bool
	linear   map[string]linearPlan
	// stack maps the enclosing recursive functions to their parameter names, so
	// a self tail call in tail position becomes a loop.
	stack []tailContext
	// foreign is every foreign member a use can reach, by its Quill name. See
	// foreign.go, which is where everything about a foreign call is emitted.
	foreign map[string]checker.ForeignBinding
	// imports accumulates the foreign modules the emitted body uses, one clause
	// per JavaScript target, in the order the members were first referenced.
	imports []foreignImport
	// importLocals maps a foreign import target to the local that already binds it,
	// so two members naming one export share the one clause.
	importLocals map[string]string
	// taken holds the module-scope names the emission has already spent, so a
	// foreign member never binds a local that shadows one of them.
	taken map[string]bool
	// fresh names for lifted consts and scrutinee temporaries.
	tempID int
	// dictionaryNames gives each checked implementation one module local.
	dictionaryNames   map[string]string
	dictionaryImports map[string]dictionaryImport
	modulePath        string
	// dictionaryParams are the active dictionary parameters in checker order.
	dictionaryParams []string
	// spans holds the source spans the mark tokens name (see marked).
	spans []syntax.Span
	// imports accumulates the runtime names this module uses, per module.
	runtimeImports map[string]bool
	// emitterImports maps each compiler-only local to the emitter-module export
	// it aliases (design.md#emitted-compiler-names).
	emitterImports map[string]string
	// stacksafe names the marked top-level functions of this module
	// (checker.Program.Marked, by emitted name); importedMarked names the imported
	// bindings whose interface carries the mark.
	stacksafe      map[string]bool
	importedMarked map[string]bool
	// lemmas is checker.Program.Lemmas: the declarations a default build erases calls of.
	lemmas map[checker.DeclarationID]bool
	// deepFrame is set while a marked function's own frame is lowered; its calls to
	// marked functions are tokens (see stacksafe.go). generatorCopy holds the copy
	// markedFunction wrote, for binding to place after the plain form's line.
	deepFrame bool
	// markedScope is set while any part of a marked function is lowered, including
	// the lambdas it makes: a lambda there is a deep function when it holds a call
	// that takes the depth convention (design.md#stacksafe-calls).
	markedScope bool
	// callHead is the head of the call being lowered, so a native that takes a
	// callback can tell a call from a use as a value.
	callHead      checker.Expr
	generatorCopy string
	stacksafeUsed bool
	w             *writer
}

type dictionaryImport struct {
	module string
	key    checker.ImplementationKey
	local  string
}

type tailContext struct {
	name         string
	params       []string
	dictionaries []string
	linear       bool
	worker       string
	output       string
	arrayParam   string
	restOffsets  map[string]arrayOffset
	matchOffsets map[*checker.Match]arrayOffset
	paramOffsets map[string]arrayOffset
	restArrays   map[string]string
	// mutual, when set, is the whole recursive group this body belongs to. A call
	// to any member is then a tail call: it sets the driver's tag and jumps.
	mutual *mutualGroup
}

// array returns the array a consumed parameter's rest reads from: the name the
// pattern matched, which for a rest of the root match is the parameter itself.
func (c *tailContext) array(rest string) string {
	if name, found := c.restArrays[rest]; found {
		return name
	}
	return rest
}

// offsetOf returns the offset a match expression reads at, and the parameter
// whose argument position that offset's base came from. A match on a consumed
// parameter reads at that parameter's own current offset; a match on a rest
// reads at the offset the enclosing pattern left it, and keeps the same
// parameter, because a self call that continues the recursion passes the rest
// at that parameter's position.
func (c *tailContext) offsetOf(scrutinee checker.Expr) (arrayOffset, string, bool) {
	name, isName := scrutinee.(*checker.Name)
	if !isName {
		return noOffset, "", false
	}
	if offset, found := c.restOffsets[name.Text]; found {
		return offset, c.arrayParam, true
	}
	if offset, found := c.paramOffsets[name.Text]; found {
		return offset, name.Text, true
	}
	return noOffset, "", false
}

func (e *emitter) str(s string) { e.write(s) }

// write emits text into the current writer, stripping and recording any source
// map marks the text carries.
func (e *emitter) write(s string) { e.w.str(e.carry(s)) }

func (e *emitter) f(format string, args ...any) { e.write(fmt.Sprintf(format, args...)) }

// withLocals binds names as locals under their own names while action runs.
func (e *emitter) withLocals(names []string, action func()) {
	e.withRenamedLocals(names, func(_ int, name string) string { return name }, action)
}

// withPatternLocals gives a shadowing pattern binding a distinct JavaScript
// name. This preserves the outer binding while a match evaluates its scrutinee.
func (e *emitter) withPatternLocals(names []string, action func()) {
	e.withRenamedLocals(names, func(_ int, name string) string { return e.freshIf(e.locals[name], name) }, action)
}

// withStepLocal binds a block step's name for the steps after it and passes
// action the JavaScript name its const takes. The const shares a scope with the
// steps before it, and its own value may read the binding it replaces, so a name
// already visible (an earlier step, a parameter, a top-level or foreign name)
// takes a fresh one: the source name would be a second const of one scope, or a
// read of the const before it is initialised.
func (e *emitter) withStepLocal(name string, action func(local string)) {
	rename := func(_ int, name string) string {
		_, foreign := e.foreign[name]
		return e.freshIf(e.locals[name] || e.topLevel[name] || foreign, name)
	}
	e.withRenamedLocals([]string{name}, rename, func() { action(e.localName(name)) })
}

// freshIf is a fresh JavaScript name for name when it collides, and name itself
// when it does not.
func (e *emitter) freshIf(collides bool, name string) string {
	if collides {
		return e.fresh(name)
	}
	return name
}

// withRenamedLocals binds names as locals while action runs, each read as the
// JavaScript name rename gives it (by position and name), and restores the
// bindings they replaced when action returns. A name listed twice keeps its
// first binding.
func (e *emitter) withRenamedLocals(names []string, rename func(int, string) string, action func()) {
	type prior struct {
		local bool
		name  string
	}
	saved := make(map[string]prior, len(names))
	for i, name := range names {
		if _, exists := saved[name]; exists {
			continue
		}
		saved[name] = prior{local: e.locals[name], name: e.localNames[name]}
		emitted := rename(i, name)
		e.locals[name] = true
		e.localNames[name] = emitted
	}
	defer func() {
		for name, previous := range saved {
			if previous.local {
				e.locals[name] = true
			} else {
				delete(e.locals, name)
			}
			if previous.name == "" {
				delete(e.localNames, name)
			} else {
				e.localNames[name] = previous.name
			}
		}
	}()
	action()
}

func (e *emitter) localName(name string) string {
	if emitted := e.localNames[name]; emitted != "" {
		return emitted
	}
	return name
}

// compilerLocal is a JavaScript identifier the compiler invents. Quill source
// names cannot contain `$`, so these locals never collide with a binding the
// program wrote (design.md#emitted-compiler-names). Generated entry points,
// runtime imports and emitter helpers all use this one form.
func compilerLocal(name string) string {
	return "$" + name
}

// use records a reference to a runtime export and returns the compiler-only
// local the emitted module binds for it.
func (e *emitter) use(name string) string {
	e.runtimeImports[name] = true
	return compilerLocal(name)
}

// marked ties a source span to the text of one runtime constructor so the
// source map records where that constructor is written.
//
// Emission builds an expression's text bottom-up into a string and writes it
// once, so a mark made while building would land at the wrong column. The mark
// therefore travels inside the text: marked wraps the text in a token carry
// strips while recording the mark at the exact generated offset. The emitter
// never emits a NUL byte, so the token cannot collide with real output.
func (e *emitter) marked(text string, node checker.Expr) string {
	e.spans = append(e.spans, node.Info().Span)
	return markOpen + text + markClose + strconv.Itoa(len(e.spans)-1) + markClose
}

// carry records a source-map mark for every mark token in s and returns s
// without them. It runs on the text one write emits, so every mark lands at its
// own generated position however the expression was assembled.
func (e *emitter) carry(s string) string {
	if !strings.Contains(s, markOpen) {
		return s
	}
	var out strings.Builder
	out.Grow(len(s))
	// column is the generated column of the next byte out writes. It starts at
	// the writer's own column and follows out, not s, so a mark lands where its
	// text actually reaches the module.
	line, column := e.w.line, e.w.col
	write := func(text string) {
		for _, r := range text {
			switch {
			case r == '\n':
				line++
				column = 0
			case r >= 0x10000:
				column += 2
			default:
				column++
			}
		}
		out.WriteString(text)
	}
	for {
		open := strings.Index(s, markOpen)
		if open < 0 {
			write(s)
			return out.String()
		}
		write(s[:open])
		s = s[open+len(markOpen):]
		// The token is the constructor text, then the span index. The mark is
		// recorded at the column the constructor starts, which is the column
		// before write advances past its name.
		nameEnd := strings.Index(s, markClose)
		if nameEnd < 0 {
			write(s)
			return out.String()
		}
		name := s[:nameEnd]
		rest := s[nameEnd+len(markClose):]
		indexEnd := strings.Index(rest, markClose)
		if indexEnd >= 0 {
			if index, err := strconv.Atoi(rest[:indexEnd]); err == nil && index < len(e.spans) {
				e.w.atLineColumn(e.spans[index], line, column)
			}
			rest = rest[indexEnd+len(markClose):]
		}
		write(name)
		s = rest
	}
}

const (
	markOpen  = "\x00<"
	markClose = "\x00>"
)

func (e *emitter) useEmitter(exported, local string) string {
	local = compilerLocal(local)
	e.emitterImports[local] = exported
	return local
}

func (e *emitter) temp(base string) string {
	name := fmt.Sprintf("$%s%d", base, e.tempID)
	e.tempID++
	return name
}

func (e *emitter) fresh(base string) string {
	for {
		name := e.temp(base)
		if e.topLevel[name] || e.taken[name] || e.locals[name] {
			continue
		}
		e.taken[name] = true
		return name
	}
}

// walk calls fn on every node of x, depth first in source order. Returning
// false from fn skips that node's children, which is how a query stops at a
// scope boundary. It is the emitter's one traversal of the checked tree: every
// question the emitter asks of an expression is written on top of it.
func walk(x checker.Expr, fn func(checker.Expr) bool) {
	if x == nil || !fn(x) {
		return
	}
	switch n := x.(type) {
	case *checker.Lambda:
		walk(n.Body, fn)
	case *checker.Call:
		walk(n.Function, fn)
		for _, arg := range n.Arguments {
			walk(arg, fn)
		}
	case *checker.Construct:
		walkFields(n.Fields, fn)
	case *checker.Record:
		walkFields(n.Fields, fn)
	case *checker.Update:
		walk(n.Base, fn)
		walkFields(n.Fields, fn)
	case *checker.Select:
		walk(n.Value, fn)
	case *checker.Unary:
		walk(n.Operand, fn)
	case *checker.Binary:
		walk(n.Left, fn)
		walk(n.Right, fn)
	case *checker.Range:
		walk(n.Lo, fn)
		walk(n.Hi, fn)
	case *checker.If:
		walk(n.Condition, fn)
		walk(n.Then, fn)
		walk(n.Else, fn)
	case *checker.Match:
		walk(n.Value, fn)
		for _, arm := range n.Arms {
			walk(arm.Body, fn)
		}
	case *checker.Do:
		for _, step := range n.Steps {
			walk(step.Value, fn)
		}
	case *checker.Let:
		for _, b := range n.Bindings {
			walk(b.Value, fn)
		}
		walk(n.Body, fn)
	case *checker.Provide:
		walk(n.LayersExpr, fn)
		walk(n.Body, fn)
	case *checker.Array:
		for _, element := range n.Elements {
			walk(element.Value, fn)
		}
	case *checker.Tuple:
		for _, element := range n.Elements {
			walk(element, fn)
		}
	}
}

func walkFields(fields []checker.RecordField, fn func(checker.Expr) bool) {
	for _, field := range fields {
		walk(field.Value, fn)
	}
}

func (e *emitter) file(program *checker.Program, withTests bool) {
	e.refuseUntestedExpressions(program)
	bindings := make(map[string]checker.Binding, len(program.Bindings)+1)
	e.valueReferences = map[checker.DeclarationID]bool{}
	for _, imp := range program.Imports {
		for _, name := range imp.Names {
			e.valueReferences[checker.DeclarationID{Module: imp.Path, Name: syntax.DeclaredName(name)}] = false
		}
	}
	for _, bind := range program.Bindings {
		e.topLevel[bind.Name] = true
		if bind.Imported {
			continue
		}
		bindings[bind.Name] = bind
	}
	if program.Main != nil {
		bindings["main"] = *program.Main
		e.topLevel["main"] = true
	}
	e.built = map[string]bool{}
	e.entryPicks = map[string]int{}
	for _, name := range program.Built {
		e.built[name] = true
	}
	if len(e.built) > 0 && program.Main != nil {
		e.built["main"] = true
	}
	for _, step := range program.BuildSteps {
		bindings[step.Name] = step
		e.topLevel[step.Name] = true
	}
	// After the top-level names, because a foreign member's local must not
	// shadow one of them.
	e.bindForeignMembers(program)

	// Body first: which runtime names are used is known only after emission,
	// and the import block must precede it, so emit into a buffer.
	module := e.w
	scratch := module.scratch()
	e.w = scratch
	e.runtimeImports = map[string]bool{}
	e.emitterImports = map[string]string{}
	e.planExportGuards(program)

	first := true
	for _, refined := range program.RefinedTypes {
		if !first {
			e.str("\n")
		}
		first = false
		e.emitRefinedType(refined)
	}
	if len(program.Implementations) > 0 {
		e.registerImplementations(program.Implementations)
	}
	var built []checker.Binding
	for _, item := range e.initializerOrder(program, bindings) {
		if item.implementation != nil {
			if !first {
				e.str("\n")
			}
			first = false
			e.emitImplementation(*item.implementation)
			continue
		}
		// A `let bounded` group the checker accepted runs as one driver loop, so
		// its members are emitted together and not one declaration each. The
		// emitter plans the group again here, over the checked tree it is about to
		// write, because the checker's walk saw the syntax tree; a group the
		// checker promised and the emitter cannot plan is refused rather than
		// emitted as calls that overflow (design.md#stack-safe-recursion).
		if plan := e.mutualDriver(program, item.bindings, bindings); plan != nil {
			for _, name := range item.bindings {
				if e.built[name] {
					refuse("build: %s is in a let bounded group that reads the module's build; a driver loop inside a build is not built yet (design.md#build-steps)", name)
				}
			}
			for _, name := range item.bindings {
				if bind, ok := bindings[name]; ok {
					e.refuseUncheckedLoop(bind)
				}
			}
			if !first {
				e.str("\n")
			}
			first = false
			e.emitMutual(plan)
			for _, name := range item.bindings {
				e.emitExportGuard(name)
			}
			continue
		}
		for _, name := range item.bindings {
			if bind, ok := bindings[name]; ok && bind.Value != nil {
				if e.built[name] {
					built = append(built, bind)
					continue
				}
				if !first {
					e.str("\n")
				}
				first = false
				text := e.bindingText(bind)
				e.str(text)
				e.emitExportGuard(name)
			}
		}
	}
	e.emitBuild(program, built)
	if len(program.LayerMembers) > 0 && len(e.built) == 0 {
		e.str("\nexport const $layer = " + e.layerValue(program) + ";\n")
	}
	e.emitPublicForeignExports(program, !first)
	if withTests {
		e.emitTests(program, program.DefaultLayers)
	}
	locals := e.exportedLocals()
	exportNames := make([]string, 0, len(locals))
	for source := range locals {
		exportNames = append(exportNames, source)
	}
	sort.Strings(exportNames)
	for _, source := range exportNames {
		local := locals[source]
		if e.built[local] {
			// A built value lives in a build; an importer reaches it through the
			// module's label (design.md#module-label).
			continue
		}
		if _, emitted := bindings[local]; emitted {
			exported := local
			if guard, guarded := e.exportGuards[local]; guarded {
				exported = guard.local
			}
			e.f("export { %s as %s };\n", exported, source)
			continue
		}
		if binding, isForeign := e.foreign[local]; isForeign && binding.Public {
			e.f("export { %s as %s };\n", local, source)
		}
	}
	e.emitEntry(program)
	if program.Main != nil {
		e.str("\n")
		e.str("export function $run($host = new Map()) {\n")
		e.str("  const $services = new Map($host);\n")
		e.emitHostContractCheck(program.HostServices)
		e.emitHostServices(program.HostServices)
		e.f("  return %s($entry(\"main\"), $services);\n", e.use("Run"))
		e.str("}\n")
	}
	bodyText := e.w.text.String()
	e.w = module

	// Foreign imports come first: they are the module's own dependencies on the
	// outside world, and a relative Quill module is nearer to hand than either.
	e.emitForeignImports()
	for _, imp := range program.Imports {
		if len(imp.Names) == 0 {
			continue
		}
		names := make([]string, 0, len(imp.Names))
		for _, local := range imp.Names {
			// A name a namespace binds is imported under its declared name.
			name := syntax.DeclaredName(local)
			if !e.valueReferences[checker.DeclarationID{Module: imp.Path, Name: name}] {
				continue
			}
			if emitted, renamed := e.renamedTop[local]; renamed {
				names = append(names, name+" as "+emitted)
			} else {
				names = append(names, name)
			}
		}
		if len(names) == 0 {
			continue
		}
		e.f("import { %s } from %s;\n", strings.Join(names, ", "), strconv.Quote(e.moduleSpecifier(imp.Path)))
	}
	e.emitModuleLayerImports()
	e.emitDictionaryImports()
	if len(e.emitterImports) > 0 {
		locals := make([]string, 0, len(e.emitterImports))
		for local := range e.emitterImports {
			locals = append(locals, local)
		}
		sort.Strings(locals)
		parts := make([]string, len(locals))
		for i, local := range locals {
			exported := e.emitterImports[local]
			parts[i] = exported + " as " + local
		}
		e.f("import { %s } from %s;\n", strings.Join(parts, ", "), strconv.Quote(emitterModulePath(e.runtime)))
	}
	if len(e.runtimeImports) > 0 {
		names := make([]string, 0, len(e.runtimeImports))
		for name := range e.runtimeImports {
			names = append(names, name)
		}
		sort.Strings(names)
		parts := make([]string, len(names))
		for i, name := range names {
			parts[i] = name + " as " + compilerLocal(name)
		}
		e.f("import { %s } from %s;\n", strings.Join(parts, ", "), strconv.Quote(e.runtime))
	}
	if len(e.imports) > 0 || len(program.Imports) > 0 || len(e.emitterImports) > 0 || len(e.runtimeImports) > 0 {
		e.str("\n")
	}
	if e.stacksafeUsed {
		e.str("const $S = Infinity;\n\n")
	}
	if e.intChecksUsed {
		e.str(`const $checkInt = (op, a, b) => {
  const value = op === "+" ? a + b : op === "-" ? a - b : a * b + 0;
  if (!Number.isSafeInteger(value)) throw new Error("int " + op + " out of range: " + String(a) + " " + op + " " + String(b));
  return value;
};

`)
	}
	for _, definition := range e.guardDefs {
		e.str(definition + "\n")
	}
	// The body was written above the import block's line count, so its source
	// map marks shift down by exactly that many lines.
	e.w.appendMarksFrom(scratch, e.w.line)
	e.str(bodyText)
}

// emitHostContractCheck throws before main runs when the host did not pass a
// label the contract needs. A missing host service is the embedder's mistake
// rather than a program's typed failure, so it is a JS throw here and not an
// Effect. The checker hands the labels over sorted and filter keeps that order,
// so the message names the missing labels sorted.
func (e *emitter) emitHostContractCheck(services []checker.HostService) {
	if len(services) == 0 {
		return
	}
	labels := make([]string, len(services))
	for i, service := range services {
		labels[i] = strconv.Quote(e.labelKey(service.Label))
	}
	e.f("  const $missing = [%s].filter(($label) => !$services.has($label));\n", strings.Join(labels, ", "))
	e.str("  if ($missing.length > 0) throw new Error(`run: the host did not supply ${$missing.join(\", \")}`);\n")
}

func (e *emitter) emitHostServices(services []checker.HostService) {
	for i, service := range services {
		capability := fmt.Sprintf("$host%d", i)
		e.f("  const %s = $services.get(%s);\n", capability, strconv.Quote(e.labelKey(service.Label)))
		// The contract check has already thrown unless the host passed this label,
		// so the adaptation is unconditional: there is no undefined case left to
		// guard, and the test would cost every run to prove nothing.
		e.f("  $services.set(%s, { ", strconv.Quote(e.labelKey(service.Label)))
		for methodIndex, method := range service.Methods {
			if methodIndex > 0 {
				e.str(", ")
			}
			domains := funcDomains(method.Type)
			e.f("%s: ", strconv.Quote(method.Label))
			if len(domains) == 0 {
				e.str("() => ")
			}
			args := make([]string, len(domains))
			for argIndex := range domains {
				args[argIndex] = fmt.Sprintf("$a%d", argIndex)
			}
			e.f("(%s) => ", strings.Join(args, ", "))
			// The host value crosses raw: the declared method type decides at the
			// call site whether the result is an Effect (design.md#foreign-purity). No run-time test
			// of the value here: a read of the member tests its ints when -check-int is on (serviceBody), which design.md#type-directed-emission leaves alone.
			e.f("%s[%s](%s)", capability, strconv.Quote(method.Label), strings.Join(args, ", "))
		}
		e.str(" });\n")
	}
}

// emitEntry writes $entry(name): the Effect a runner runs for the entry the source
// names, or undefined for a name that is not an entry (design.md#run-entry).
func (e *emitter) emitEntry(program *checker.Program) {
	if len(program.Entries) == 0 {
		e.str("\nexport function $entry() {}\n")
		return
	}
	e.str("\nexport function $entry($binding) {\n  switch ($binding) {\n")
	for _, entry := range program.Entries {
		e.f("    case %s: return %s;\n", strconv.Quote(entry.Name), e.entryRun(program, entry))
	}
	e.str("  }\n}\n")
}

// entryRun is the Effect that runs entry with the defaults its run reads. The run
// builds each of them before the binding, in dependency order, as a test does
// (design.md#memoized-defaults), so a build error fails the run before the binding
// starts, and a default shadows a host entry of the same label. An entry the build
// makes is that build's pick; one that supplies its own label outside the build builds
// the module's layer, in a Scope when the layer is a build.
func (e *emitter) entryRun(program *checker.Program, entry checker.Entry) string {
	local := entry.Name
	if renamed, ok := e.renamedTop[local]; ok {
		local = renamed
	}
	run := local
	switch {
	case e.built[local] && local == "main":
		// main is exported as its pick, so it reads as itself.
	case e.built[local]:
		run = e.use("Scoped") + "($build(" + strconv.Itoa(e.entryPicks[local]) + "))"
	case entry.SuppliesOwnLabel && len(e.built) > 0:
		run = e.use("Scoped") + "(" + e.ownSupplied("$layer", local) + ")"
	case entry.SuppliesOwnLabel:
		run = e.ownSupplied("$layer", local)
	}
	if built := checker.DefaultsBuilt(entry.Requirements, program.DefaultLayers); len(built) > 0 {
		run = e.withDefaults(built, run)
	}
	return run
}

type layerEffectEmitter func(checker.Layer, int)

func (e *emitter) wireLayers(layers []checker.Layer, index int, emitLayer layerEffectEmitter, continuation func()) {
	if index == len(layers) {
		continuation()
		return
	}
	layer := layers[index]
	value := fmt.Sprintf("$provided%d", index)
	e.f("%s(", e.use("FlatMap"))
	emitLayer(layer, index)
	e.f(", (%s) => ", value)
	e.wireLayerServices(layers, index, layer, value, 0, emitLayer, continuation)
	e.str(")")
}

func (e *emitter) wireLayerServices(layers []checker.Layer, layerIndex int, layer checker.Layer, value string, serviceIndex int, emitLayer layerEffectEmitter, continuation func()) {
	if serviceIndex == len(layer.Provides) {
		e.wireLayers(layers, layerIndex+1, emitLayer, continuation)
		return
	}
	provided := layer.Provides[serviceIndex]
	e.f("%s(", e.use("Provide"))
	e.wireLayerServices(layers, layerIndex, layer, value, serviceIndex+1, emitLayer, continuation)
	// A module's Layer gives its members; a layer of services gives a record of them
	// (design.md#layer-type).
	supplied := value
	if !types.IsModuleLabel(provided.Label) {
		supplied += "." + provided.Label
	}
	e.f(", %s, %s)", strconv.Quote(e.labelKey(provided.Label)), supplied)
}

func emitterModulePath(runtimeSpecifier string) string {
	if strings.HasSuffix(runtimeSpecifier, "index.js") {
		return strings.TrimSuffix(runtimeSpecifier, "index.js") + "emitter.js"
	}
	if slash := strings.LastIndex(runtimeSpecifier, "/"); slash >= 0 {
		return runtimeSpecifier[:slash+1] + "emitter.js"
	}
	return "./emitter.js"
}

// --- top-level bindings ---------------------------------------------------

// bindingText emits one `export const name = <expr>;\n` binding into a scratch
// buffer, so the file layout can see whether the body spans lines before
// deciding on a separating blank line. The scratch writer inherits the origin
// so the marks recorded inside the binding survive.
func (e *emitter) bindingText(bind checker.Binding) string {
	saved := e.w
	e.w = saved.scratch()
	e.binding(bind)
	text := e.w.text.String()
	saved.appendMarksFrom(e.w, saved.line)
	e.w = saved
	return text
}

// emitTests builds each test Effect when the runner starts it, then runs that
// Effect. A throw from a pure expression in the test then becomes a runtime
// defect instead of escaping while Node imports the module. A Quill name cannot
// start with `$`, so the generated names cannot collide with program bindings.
// A rejects form has no Value: its effect is the verdict the checker decided,
// and its braced code is not written.
func (e *emitter) emitTests(program *checker.Program, defaults []checker.Layer) {
	tests := program.Tests
	entries := make([]string, len(tests))
	for i, test := range tests {
		name := "$test" + strconv.Itoa(i)
		e.str("\n")
		// A test reads its own module as an importer does, so the module's default
		// layer is one of the defaults it builds (design.md#test-is-an-effect).
		if built := testDefaults(test, defaults); len(built) > 0 {
			e.str("export const " + name + " = " + e.withDefaults(built, e.testText(i, test)) + ";\n")
		} else {
			e.str("export const " + name + " = ")
			e.testEffect(i, test)
			e.str(";\n")
		}
		entries[i] = "  { name: " + strconv.Quote(test.Name) + ", effect: " + name + " },\n"
	}
	e.str("\nexport const $tests = [\n")
	for _, entry := range entries {
		e.str(entry)
	}
	e.str("];\n")
}

// verdict is the effect of a rejects form whose result the checker decided. It is
// Succeed when the form passed, and otherwise Fail with the message as an
// ExpectFailed error, the shape expect lowers to.
func (e *emitter) verdict(failure string) string {
	if failure == "" {
		return e.use("Succeed") + "(null)"
	}
	return e.use("Fail") + "({ _tag: \"ExpectFailed\", message: " + strconv.Quote(failure) + " })"
}

// binding emits `export const name = <expr>;`. A call initializer carries the
// purity annotation; literals, lambdas and constructor values do not (golden
// convention). Recursive groups need no wrapper: the hazard order never reads
// a const before its line (design.md#top-level-order).
func (e *emitter) binding(bind checker.Binding) {
	e.str(dictionaryContract(bind.Name, bind.Dictionaries))
	declaration := e.declaration(bind)
	line, col := e.w.line, e.w.col
	e.w.at(declaration)
	if plan, optimized := e.linear[bind.Name]; optimized && plan.nonTail {
		e.linearTopBinding(bind, plan)
		e.w.replaceAtLineColumn(declaration, line, col)
		return
	}
	e.initializer(bind)
	// Initializer rendering can mark its value before the binding text is written.
	// The declaration owns the first generated column, so restore that mapping.
	e.w.replaceAtLineColumn(declaration, line, col)
	e.str(";\n")
	if e.generatorCopy != "" {
		e.str(e.generatorCopy)
		e.generatorCopy = ""
	}
}

// initializer emits `export const name = <expr>` for a binding. A function-typed
// binding is emitted at its definition arity; an Effect-typed binding is the
// Effect value itself; any other value lifts its own statements first, so the
// binding's own text stays on one line and every statement is a const of the
// module rather than a wrapper the reader has to look through. A call initializer
// carries the purity annotation; literals, lambdas and constructor values do not
// (golden convention). Recursive groups need no wrapper: the hazard order never
// reads a const before its line (design.md#top-level-order).
func (e *emitter) initializer(bind checker.Binding) {
	// An assumed binding's value passes through the test of its declared result facts in a
	// checked build (design.md#assume).
	guard, guarded := e.assumedGuard(bind)
	if guarded {
		defer e.str(")")
	}
	head := func() {
		e.str(e.bindingHead(bind.Name))
		if guarded {
			e.str("(" + guard + ")(")
		}
	}
	switch {
	case isEffectType(bind.Type):
		head()
		e.str(e.eff(bind.Value))
	case arrowArity(bind.Type) > 0:
		head()
		e.topFunction(bind)
	default:
		var stmts []string
		text := e.jsWith(bind.Value, &stmts)
		e.writeStatements(stmts)
		head()
		if _, isCall := bind.Value.(*checker.Call); isCall {
			e.str("/* @__PURE__ */ ")
		}
		e.str(text)
	}
}

// Reserved source names are valid export names but need distinct local identifiers.
func (e *emitter) bindingHead(name string) string {
	if e.built[name] {
		return "const " + name + " = "
	}
	if _, guarded := e.exportGuards[name]; guarded {
		return "const " + name + " = "
	}
	for _, local := range e.renamedTop {
		if local == name {
			return "const " + name + " = "
		}
	}
	return "export const " + name + " = "
}

// writeStatements writes lifted consts, each on its own line.
func (e *emitter) writeStatements(stmts []string) {
	for _, stmt := range stmts {
		e.str(stmt)
		e.str("\n")
	}
}

// topFunction emits a top-level function binding with the parameter list in its type.
func (e *emitter) topFunction(bind checker.Binding) {
	plan, linear := e.linear[bind.Name]
	if e.stacksafe[bind.Name] && !linear {
		e.markedFunction(bind)
		return
	}
	if linear {
		e.refuseUncheckedLoop(bind)
		e.linearFunction(bind, plan)
		return
	}
	if _, ok := bind.Value.(*checker.Lambda); !ok {
		if len(bind.Dictionaries) > 0 {
			oldDictionaryParams := e.dictionaryParams
			params := make([]string, len(bind.Dictionaries))
			for i := range params {
				params[i] = e.fresh("dictarg")
			}
			e.dictionaryParams = params
			defer func() {
				e.dictionaryParams = oldDictionaryParams
			}()
			if name, isName := bind.Value.(*checker.Name); isName {
				arguments := make([]string, arrowArity(bind.Type))
				for i := range arguments {
					arguments[i] = e.fresh("arg")
				}
				allParams := append(append([]string{}, params...), arguments...)
				e.withLocals(allParams, func() {
					e.f("(%s) => ", strings.Join(allParams, ", "))
					values := make([]string, 0, len(name.Info().Dictionaries)+len(arguments))
					for _, source := range name.Info().Dictionaries {
						values = append(values, e.dictionaryValue(source))
					}
					values = append(values, arguments...)
					e.f("%s(%s)", e.referenceName(name), strings.Join(values, ", "))
				})
			} else {
				arguments := make([]string, arrowArity(bind.Type))
				for i := range arguments {
					arguments[i] = e.fresh("arg")
				}
				allParams := append(append([]string{}, params...), arguments...)
				e.withLocals(allParams, func() {
					e.f("(%s) => {\n", strings.Join(allParams, ", "))
					var stmts []string
					value := e.jsWith(bind.Value, &stmts)
					for _, stmt := range stmts {
						e.f("  %s\n", stmt)
					}
					e.f("  return (%s)(%s);\n}", value, strings.Join(arguments, ", "))
				})
			}
			return
		}
		// A binding whose value is a USE of a foreign member emits that use, which
		// already closes over the arguments the declaration leaves open. It is asked
		// before the Quill forms because the declared arity of a foreign member is the
		// arity of the operation, not of the function value the binding holds.
		if text, ok := e.foreignBindingUse(bind); ok {
			e.str(text)
			return
		}
		var stmts []string
		e.str(e.jsWith(bind.Value, &stmts))
		return
	}
	params, body := lambdaChain(bind.Value)
	// A call through a transparent local alias is the same self call, so the
	// loop analysis sees the resolved representation, as the mutual driver
	// does for its members. Locals reusing the member's name are renamed
	// first, so a substituted reference cannot land in a local's scope. The
	// binding stays: the alias is dead but harmless, and removing it would be
	// a second representation of the same call.
	self := map[string]bool{bind.Name: true}
	body = checker.ResolveMemberAliases(checker.UniquifyLocals(body, self, e.temp), self, params)
	oldDictionaryParams := e.dictionaryParams
	dictionaryParams := make([]string, len(bind.Dictionaries))
	for i := range dictionaryParams {
		dictionaryParams[i] = e.fresh("dictarg")
	}
	e.dictionaryParams = dictionaryParams
	defer func() {
		e.dictionaryParams = oldDictionaryParams
	}()
	checks, effect := e.demandChecks(bind, params)
	e.withLocals(append(append([]string{}, dictionaryParams...), params...), func() {
		e.stack = append(e.stack, tailContext{name: bind.Name, params: params, dictionaries: dictionaryParams})
		defer func() { e.stack = e.stack[:len(e.stack)-1] }()
		allParams := append(append([]string{}, dictionaryParams...), params...)
		e.f("(%s) => ", strings.Join(allParams, ", "))
		e.entryChecks, e.entryEffect = checks, effect
		e.blockBody(body)
	})
}

// refuseUncheckedLoop refuses a checked build at a function the emitter runs as a
// loop shared with other code (a linear loop, or a let bounded group) and that
// has demands. A linear loop reassigns array parameters through offsets, so an
// entry assertion written there would read the wrong value. The build names the
// function rather than dropping its checks.
func (e *emitter) refuseUncheckedLoop(bind checker.Binding) {
	if !e.checked {
		return
	}
	if _, isLambda := bind.Value.(*checker.Lambda); !isLambda {
		return
	}
	params, _ := lambdaChain(bind.Value)
	// The dictionary names only stand in: the checks are counted, not written.
	oldDictionaryParams := e.dictionaryParams
	e.dictionaryParams = make([]string, len(bind.Dictionaries))
	defer func() { e.dictionaryParams = oldDictionaryParams }()
	checks, effect := e.demandChecks(bind, params)
	if len(checks) > 0 || effect != nil {
		e.attempt(func() {
			refuse("checked build: %s is emitted as a shared loop, and its demands are not checked there yet", bind.Name)
		})
	}
}

// lambdaChain flattens nested lambdas into the parameter list and the
// innermost body. A definition's arity is the length of its lambda chain,
// which equals the count of leading arrows of its type.
func lambdaChain(x checker.Expr) ([]string, checker.Expr) {
	var params []string
	for {
		lambda, ok := x.(*checker.Lambda)
		if !ok {
			return params, x
		}
		params = append(params, lambda.Parameters...)
		return params, lambda.Body
	}
}

// blockBody emits a function body as a block when the shape needs statements
// (a value match's switch, a self tail-recursive loop, a branch) and as a bare
// arrow expression otherwise. It reports whether it wrote a block.
func (e *emitter) blockBody(body checker.Expr) bool {
	// The entry checks belong to this body only. Taking them here, before any
	// nested body is written, keeps a lambda inside the body from claiming them.
	checks, effect := e.entryChecks, e.entryEffect
	e.entryChecks, e.entryEffect = nil, nil
	if effect != nil {
		return e.guardedBody(body, checks, effect)
	}
	// A self tail call in any tail position becomes a loop, so pure tail
	// recursion is not bounded by the JavaScript stack (design.md#stack-safe-recursion). The trial run
	// is the same walk that rewrites, so `while (true)` appears only around a
	// body where a call was actually converted. Only a plain body qualifies:
	// Effect-typed recursion stays on the runtime's trampoline.
	if len(e.stack) > 0 && !isEffectType(body.Info().Type) {
		loop := e.stack[len(e.stack)-1]
		oldDictionaryParams, _, dictionaryDeclarations := e.snapshotDictionaries(loop.dictionaries)
		if stmts, captures, converted := e.loopStmts(body, &loop); converted {
			e.dictionaryParams = oldDictionaryParams
			// The checks sit inside the loop, so each iteration tests the arguments
			// of the self tail call that reached it.
			e.str("{\n  while (true) {\n")
			for _, check := range checks {
				e.f("    %s\n", check)
			}
			for _, declaration := range dictionaryDeclarations {
				e.f("    %s\n", declaration)
			}
			for _, declaration := range captures {
				e.f("    %s\n", declaration)
			}
			for _, stmt := range stmts {
				e.str("    " + stmt + "\n")
			}
			e.str("  }\n")
			e.str("  throw new Error(\"unreachable: tail loop\");\n")
			e.str("}")
			return true
		}
		e.dictionaryParams = oldDictionaryParams
	}
	// A match is a statement position whatever it returns: its arms are
	// expressions, and a switch dispatches on the tag without a comparison per
	// arm. An Effect-typed arm is still a plain Effect value, because a value
	// position keeps a description (design.md#plain-js-for-pure-code).
	if reachesValueMatch(body) {
		// Only a linear worker needs its arms bound as consts, because its
		// arguments are evaluated in the caller's scope. Every other function
		// reads its pattern fields through the scrutinee, which keeps each
		// emitted frame small, and a match deep enough to overflow the stack is
		// one frame per level.
		var loop *tailContext
		if len(e.stack) > 0 && e.stack[len(e.stack)-1].linear {
			loop = &e.stack[len(e.stack)-1]
		}
		stmts, _ := e.stmts(body, loop)
		e.str("{\n")
		for _, check := range checks {
			e.str(indent(check, "  "))
		}
		for _, stmt := range stmts {
			e.str(indent(stmt, "  "))
		}
		e.str("}")
		return true
	}
	if isEffectType(body.Info().Type) {
		return e.effBody(body, checks)
	}
	var stmts []string
	text := e.jsWith(body, &stmts)
	stmts = append(checks, stmts...)
	if len(stmts) == 0 {
		e.str(arrowBody(text))
		return false
	}
	e.str("{\n")
	for _, stmt := range stmts {
		e.str(indent(stmt, "  "))
	}
	e.str("  return " + text + ";\n")
	e.str("}")
	return true
}

func (e *emitter) snapshotDictionaries(parameters []string) ([]string, []string, []string) {
	old := e.dictionaryParams
	snapshots := make([]string, len(parameters))
	declarations := make([]string, len(parameters))
	for i, parameter := range parameters {
		snapshots[i] = e.fresh("dictcap")
		declarations[i] = "const " + snapshots[i] + " = " + parameter + ";"
	}
	e.dictionaryParams = snapshots
	return old, snapshots, declarations
}

// patternBindings writes the consts one element pattern binds, reading out of the
// JavaScript expression for the value it matches. body is the arm's body, because
// a rest binding nobody reads is not worth the copy it names: the pattern still
// states the shape, and the copy is elided.
func (e *emitter) patternBindings(pattern syntax.Pattern, target string, body checker.Expr) []string {
	switch pattern.Kind {
	case syntax.VariablePattern:
		return []string{"const " + e.localName(pattern.Binding.Name) + " = " + target + ";"}
	case syntax.TypedPattern:
		// `_ : int` binds nothing. The test that took the case out is the match's.
		if pattern.Binding == nil {
			return nil
		}
		return []string{"const " + e.localName(pattern.Binding.Name) + " = " + target + ";"}
	case syntax.ConstructorPattern:
		out := make([]string, 0, len(pattern.Fields))
		for _, field := range pattern.Fields {
			fieldTarget := target + "." + field.Name
			if field.Pattern != nil {
				out = append(out, e.patternBindings(*field.Pattern, fieldTarget, body)...)
				continue
			}
			if field.Binding.Name != "" {
				out = append(out, "const "+e.localName(field.Binding.Name)+" = "+fieldTarget+";")
			}
		}
		return out
	case syntax.ArrayPattern:
		var out []string
		for i, element := range pattern.Elements {
			if element.Kind == syntax.RestPattern {
				if element.Binding != nil && exprReads(body, element.Binding.Name) {
					out = append(out, "const "+e.localName(element.Binding.Name)+" = "+target+".slice("+strconv.Itoa(i)+");")
				}
				continue
			}
			out = append(out, e.patternBindings(element, target+"["+strconv.Itoa(i)+"]", body)...)
		}
		return out
	case syntax.TuplePattern:
		var out []string
		for i, element := range pattern.Elements {
			out = append(out, e.patternBindings(element, target+"["+strconv.Itoa(i)+"]", body)...)
		}
		return out
	}
	return nil
}

// linearRestSlices returns the arm body with each escaping read of a rest
// binding rewritten to read the array at the rest's own offset, as
// `xs.slice($offset + k)`. The copy lands where the source made it (design.md#arrays) and
// nowhere else, so a loop whose rest is only carried onward holds no slice at
// all. A rest with no escaping read comes back unchanged.
func linearRestSlices(body checker.Expr, rest, target string, offset arrayOffset, loop *tailContext) checker.Expr {
	escaping := escapingUses(body, rest, loop, indexOf(loop.params, loop.arrayParam))
	if len(escaping) == 0 {
		return body
	}
	escapes := make(map[*checker.Name]bool, len(escaping))
	for _, use := range escaping {
		escapes[use] = true
	}
	return substituteNames(body, func(ref *checker.Name) bool { return escapes[ref] },
		target+".slice("+offset.value()+")")
}

// escapingUses lists the Name nodes a rest binding is read at where the read is
// a value the emitter must produce rather than an offset it can carry: the
// array argument of a saturated self call and the scrutinee of a nested array
// match both travel as an offset, and a bare rest standing as a whole branch is
// the base case a building worker's loop pushes from the offset. A read inside a
// lambda always escapes, because the lambda has no loop to carry it.
func escapingUses(body checker.Expr, rest string, loop *tailContext, arrayIndex int) []*checker.Name {
	nested := map[*checker.Name]bool{}
	walk(body, func(expr checker.Expr) bool {
		if match, ok := expr.(*checker.Match); ok && isArrayMatch(match) {
			if scrutinee, ok := match.Value.(*checker.Name); ok {
				nested[scrutinee] = true
			}
		}
		return true
	})
	carried := map[*checker.Name]bool{}
	for _, call := range maximalCalls(body) {
		if call.name != loop.name || len(call.args) != len(loop.params) || arrayIndex >= len(call.args) {
			continue
		}
		if ref, ok := call.args[arrayIndex].(*checker.Name); ok && ref.Text == rest {
			carried[ref] = true
		}
	}
	baseCase := baseCaseRests(body, rest, loop.output != "")
	captured := lambdaNames(body)
	var escaping []*checker.Name
	walk(body, func(expr checker.Expr) bool {
		ref, ok := expr.(*checker.Name)
		if !ok || ref.Text != rest || (!captured[ref] && (nested[ref] || carried[ref] || baseCase[ref])) {
			return true
		}
		escaping = append(escaping, ref)
		return true
	})
	return escaping
}

// baseCaseRests lists the rest bindings that stand as a whole leaf branch in a
// building worker, where the loop pushes the array from the offset and the
// binding never exists.
func baseCaseRests(body checker.Expr, rest string, builds bool) map[*checker.Name]bool {
	out := map[*checker.Name]bool{}
	if !builds {
		return out
	}
	for _, leaf := range leafBranches(body) {
		if ref, ok := leaf.(*checker.Name); ok && ref.Text == rest {
			out[ref] = true
		}
	}
	return out
}

func restPattern(pattern syntax.Pattern) *syntax.Pattern {
	if pattern.Kind != syntax.ArrayPattern || len(pattern.Elements) == 0 {
		return nil
	}
	last := &pattern.Elements[len(pattern.Elements)-1]
	if last.Kind == syntax.RestPattern {
		return last
	}
	return nil
}

func restPatterns(pattern syntax.Pattern) []*syntax.Pattern {
	var rests []*syntax.Pattern
	if pattern.Kind != syntax.ArrayPattern {
		return rests
	}
	for i := range pattern.Elements {
		element := &pattern.Elements[i]
		if element.Kind == syntax.RestPattern {
			rests = append(rests, element)
			continue
		}
		rests = append(rests, restPatterns(*element)...)
	}
	return rests
}

// armBindings writes the const declarations that bind an arm's pattern fields.
func (e *emitter) armBindings(arm checker.Arm, target string) string {
	var b strings.Builder
	for i, f := range arm.Pattern.Fields {
		if i > 0 {
			b.WriteString(" ")
		}
		b.WriteString("const " + e.localName(f.Binding.Name) + " = " + target + "." + f.Name + ";")
	}
	return b.String()
}

// readsFieldsDirectly reports whether an arm can read its pattern fields
// through the scrutinee instead of binding consts.
//
// The scrutinee must be a plain name: reading `expr.field` would evaluate expr
// again, and a non-trivial scrutinee is not free to repeat. The fields
// themselves are flat data, so reading one more than once is safe; what is not
// safe is a binding a nested lambda captures, because the rewritten read would
// close over the scrutinee.
func readsFieldsDirectly(body checker.Expr, arm checker.Arm, scrutineeIsName bool) bool {
	if len(arm.Pattern.Fields) == 0 || !scrutineeIsName {
		return false
	}
	captured := capturedByLambda(body)
	for _, f := range arm.Pattern.Fields {
		if f.Pattern != nil {
			return false
		}
		if captured[f.Binding.Name] {
			return false
		}
	}
	return true
}

// capturedByLambda names the bindings of enclosing scopes that a lambda inside
// x closes over. Each lambda is read in the scope around it, so a name a
// nested binder rebinds is that binder's, never an enclosing one.
func capturedByLambda(x checker.Expr) map[string]bool {
	captured := map[string]bool{}
	checker.ForEachLambdaFree(x, nil, func(_ *checker.Lambda, free map[string]bool) {
		for name := range free {
			captured[name] = true
		}
	})
	return captured
}

// freeNames names the identifiers x reads from outside its own scope. bound is
// the enclosing scope's names. Sequential let and do bindings apply from the
// binding after their own initializer on, and each match arm binds only its
// own body: one lexical rule, shared with the bounded audit and planner.
func freeNames(x checker.Expr, bound map[string]bool) map[string]bool {
	return checker.FreeNames(x, bound)
}

// armTextThrough emits an arm body with each pattern binding rewritten to a
// field read on the scrutinee.
// armBodyThrough copies an arm body with its pattern fields read through the
// scrutinee, so the arm needs no const bindings for them.
func armBodyThrough(arm checker.Arm, target string) checker.Expr {
	if len(arm.Pattern.Fields) == 0 {
		return arm.Body
	}
	subst := map[string]string{}
	for _, f := range arm.Pattern.Fields {
		subst[f.Binding.Name] = target + "." + f.Name
	}
	return rewriteNames(arm.Body, subst)
}

// rewriteNames copies x, replacing free references to the given names with
// pre-emitted text.
func rewriteNames(x checker.Expr, subst map[string]string) checker.Expr {
	return rewriteAt(x, map[string]bool{}, false, func(n *checker.Name, _ bool) (string, bool) {
		text, ok := subst[n.Text]
		return text, ok
	})
}

// substituteNames copies x, replacing each Name the predicate chooses with
// text. The predicate sees the node itself, so it can tell one occurrence of a
// name from another.
func substituteNames(x checker.Expr, choose func(*checker.Name) bool, text string) checker.Expr {
	return rewriteAt(x, map[string]bool{}, false, func(n *checker.Name, _ bool) (string, bool) {
		if choose(n) {
			return text, true
		}
		return "", false
	})
}

// rewriteAt copies x, replacing each Name the callback claims with the text it
// returns. shadowed holds the names bound inside x, so a reference to a name the
// copy rebinds is left alone: that occurrence is a different binding, and for a
// predicate over nodes it is not the node the caller chose. The callback also
// learns whether the reference sits inside a lambda, where it is read when the
// closure is called rather than where it was written.
func rewriteAt(x checker.Expr, shadowed map[string]bool, inLambda bool, at func(*checker.Name, bool) (string, bool)) checker.Expr {
	// bound extends shadowed with names for the region a subtree binds.
	bound := func(extra map[string]bool) map[string]bool {
		if len(extra) == 0 {
			return shadowed
		}
		out := make(map[string]bool, len(shadowed)+len(extra))
		for name := range shadowed {
			out[name] = true
		}
		for name := range extra {
			out[name] = true
		}
		return out
	}
	switch n := x.(type) {
	case *checker.Name:
		if shadowed[n.Text] {
			return x
		}
		if text, ok := at(n, inLambda); ok {
			return &rewrittenName{ExprInfo: n.ExprInfo, text: text}
		}
		return x
	case *checker.Lambda:
		// A parameter shadows only its own body. A parameter that is already
		// shadowed outside changes nothing about the other parameters or the
		// free names beside them, so the body is still rewritten under all of
		// them: skipping the whole lambda would leave free references behind.
		boundNames := map[string]bool{}
		for _, name := range n.Parameters {
			boundNames[name] = true
		}
		return &checker.Lambda{ExprInfo: n.ExprInfo, Parameters: n.Parameters, Body: rewriteAt(n.Body, bound(boundNames), true, at)}
	case *checker.Call:
		// Every list below is copied rather than shared. A rewrite that writes into
		// a slice it shares with its input mutates the caller's checked tree, and
		// the emitter may run over the same program more than once.
		args := make([]checker.Expr, len(n.Arguments))
		for i, arg := range n.Arguments {
			args[i] = rewriteAt(arg, shadowed, inLambda, at)
		}
		return &checker.Call{ExprInfo: n.ExprInfo, Function: rewriteAt(n.Function, shadowed, inLambda, at), Arguments: args}
	case *checker.Construct:
		fields := make([]checker.RecordField, len(n.Fields))
		for i, f := range n.Fields {
			copied := f
			copied.Value = rewriteAt(f.Value, shadowed, inLambda, at)
			fields[i] = copied
		}
		return &checker.Construct{ExprInfo: n.ExprInfo, Constructor: n.Constructor, Representation: n.Representation, Fields: fields}
	case *checker.Record:
		fields := make([]checker.RecordField, len(n.Fields))
		for i, f := range n.Fields {
			copied := f
			copied.Value = rewriteAt(f.Value, shadowed, inLambda, at)
			fields[i] = copied
		}
		return &checker.Record{ExprInfo: n.ExprInfo, Fields: fields}
	case *checker.Update:
		fields := make([]checker.RecordField, len(n.Fields))
		for i, f := range n.Fields {
			copied := f
			copied.Value = rewriteAt(f.Value, shadowed, inLambda, at)
			fields[i] = copied
		}
		return &checker.Update{ExprInfo: n.ExprInfo, Base: rewriteAt(n.Base, shadowed, inLambda, at), Fields: fields}
	case *checker.Select:
		return &checker.Select{ExprInfo: n.ExprInfo, Value: rewriteAt(n.Value, shadowed, inLambda, at), Field: n.Field, Protocol: n.Protocol, ServiceLabel: n.ServiceLabel}
	case *checker.Unary:
		return &checker.Unary{ExprInfo: n.ExprInfo, Operator: n.Operator, Operand: rewriteAt(n.Operand, shadowed, inLambda, at)}
	case *checker.Binary:
		return &checker.Binary{ExprInfo: n.ExprInfo, Operator: n.Operator, Left: rewriteAt(n.Left, shadowed, inLambda, at), Right: rewriteAt(n.Right, shadowed, inLambda, at)}
	case *checker.Range:
		return &checker.Range{ExprInfo: n.ExprInfo, Lo: rewriteAt(n.Lo, shadowed, inLambda, at), Hi: rewriteAt(n.Hi, shadowed, inLambda, at)}
	case *checker.If:
		return &checker.If{ExprInfo: n.ExprInfo, Condition: rewriteAt(n.Condition, shadowed, inLambda, at), Then: rewriteAt(n.Then, shadowed, inLambda, at), Else: rewriteAt(n.Else, shadowed, inLambda, at)}
	case *checker.Match:
		// Each arm's own pattern bindings shadow the substitution in that arm's
		// body only. Every name the pattern binds participates: stopping at the
		// first would rewrite a reference the pattern rebinds.
		out := &checker.Match{ExprInfo: n.ExprInfo, Value: rewriteAt(n.Value, shadowed, inLambda, at), Arms: n.Arms}
		out.Arms = make([]checker.Arm, len(n.Arms))
		for i := range n.Arms {
			arm := &n.Arms[i]
			inner := shadowed
			for _, name := range arm.Pattern.BoundNames() {
				inner = extended(inner, name)
			}
			// Whole-node copy: an arm carries metadata beside its body
			// (ElementRepresentation), and rebuilding it field by field
			// dropped that metadata and miscompiled tag tests.
			out.Arms[i] = *arm
			out.Arms[i].Body = rewriteAt(arm.Body, inner, inLambda, at)
			out.Arms[i].ElementRepresentation = checker.RemapRepresentations(&arm.Pattern, &out.Arms[i].Pattern, arm.ElementRepresentation)
		}
		return out
	case *checker.Do:
		// Steps are sequential: a step's value sees the bindings of the steps
		// before it, never its own or a later one.
		out := &checker.Do{ExprInfo: n.ExprInfo, Steps: n.Steps}
		out.Steps = make([]checker.Step, len(n.Steps))
		inner := shadowed
		for i, step := range n.Steps {
			out.Steps[i] = checker.Step{Name: step.Name, Value: rewriteAt(step.Value, inner, inLambda, at), Kind: step.Kind}
			if step.Name != "" {
				inner = extended(inner, step.Name)
			}
		}
		return out
	case *checker.Let:
		// Bindings are sequential: an initializer sees the bindings before it,
		// never its own or a later one, and the body sees them all.
		inner := shadowed
		letBindings := make([]checker.LetBinding, len(n.Bindings))
		for i, binding := range n.Bindings {
			copied := binding
			copied.Value = rewriteAt(binding.Value, inner, inLambda, at)
			letBindings[i] = copied
			inner = extended(inner, binding.Name)
		}
		return &checker.Let{ExprInfo: n.ExprInfo, Bindings: letBindings, Body: rewriteAt(n.Body, inner, inLambda, at)}
	case *checker.Array:
		out := &checker.Array{ExprInfo: n.ExprInfo, Elements: make([]checker.ArrayElement, len(n.Elements))}
		for i, element := range n.Elements {
			out.Elements[i] = checker.ArrayElement{Value: rewriteAt(element.Value, shadowed, inLambda, at), Spread: element.Spread}
		}
		return out
	case *checker.Tuple:
		out := &checker.Tuple{ExprInfo: n.ExprInfo, Elements: make([]checker.Expr, len(n.Elements))}
		for i, element := range n.Elements {
			out.Elements[i] = rewriteAt(element, shadowed, inLambda, at)
		}
		return out
	}
	return x
}

// extended returns base plus name, without modifying base. Binders accumulate
// one name at a time, so each region sees exactly the bindings around it.
func extended(base map[string]bool, name string) map[string]bool {
	if base[name] {
		return base
	}
	out := make(map[string]bool, len(base)+1)
	for key := range base {
		out[key] = true
	}
	out[name] = true
	return out
}

// copySubst copies a substitution so one arm's shadowing does not affect the
// arms beside it.
func copySubst(subst map[string]string) map[string]string {
	out := make(map[string]string, len(subst))
	for name, text := range subst {
		out[name] = text
	}
	return out
}

// rewrittenName is a Name whose emission text was replaced by a field read.
type rewrittenName struct {
	checker.ExprInfo
	text string
}

// effBody emits an Effect-typed lambda body and reports whether it wrote a
// block.
// effBody writes an Effect-typed body. checks run before the body is built, so a
// failed demand is raised when the function is called, not when the effect runs.
func (e *emitter) effBody(body checker.Expr, checks []string) bool {
	var stmts []string
	text := e.effWith(body, &stmts)
	stmts = append(checks, stmts...)
	if len(stmts) == 0 {
		e.str(arrowBody(text))
		return false
	}
	e.str("{\n")
	for _, stmt := range stmts {
		e.str(indent(stmt, "  "))
	}
	e.str("  return " + text + ";\n}")
	return true
}

// arrowBody returns expression text that is safe as a concise arrow body. A
// leading brace is a block to JavaScript's arrow parser, so an object literal is
// parenthesised. Inspect the emitted text because a name can emit an object
// literal too.
func arrowBody(text string) string {
	if strings.HasPrefix(strings.TrimSpace(text), "{") {
		return "(" + text + ")"
	}
	return text
}

func indent(text, prefix string) string {
	lines := strings.Split(strings.TrimSuffix(text, "\n"), "\n")
	for i := range lines {
		if lines[i] != "" {
			lines[i] = prefix + lines[i]
		}
	}
	return strings.Join(lines, "\n") + "\n"
}

// --- statement position ----------------------------------------------------

// stmts emits x where JavaScript wants statements. Every path it returns ends
// in a transfer, so a value match becomes a switch and an if or a bool match
// becomes if/else: a match in statement position is never an IIFE.
//
// This one walk both decides and performs the self tail-call rewrite. When loop
// is not nil, a saturated self call in any tail position becomes a parameter
// reassignment and `continue`, and the walk reports that it converted a call.
func (e *emitter) stmts(x checker.Expr, loop *tailContext) ([]string, bool) {
	if loop != nil && loop.mutual != nil {
		if tag, member, args, dictionaries, ok := loop.mutual.memberCall(e, x); ok {
			return e.mutualJump(loop.mutual, tag, member, args, dictionaries), true
		}
	}
	if loop != nil {
		if args, dictionaries, ok := e.tailCall(x, loop.name); ok {
			return append(e.linearTailArgs(args, dictionaries, loop), "continue;"), true
		}
		if loop.output != "" {
			if rest, ok := x.(*checker.Name); ok {
				if offset, found := loop.restOffsets[rest.Text]; found {
					array, item := loop.array(rest.Text), e.temp("item")
					return []string{
						"for (let " + item + " = " + offset.value() + "; " + item + " < " + array + ".length; " + item + "++) " + loop.output + ".push(" + array + "[" + item + "]);",
						"return " + loop.output + ";",
					}, true
				}
			}
			if array, ok := x.(*checker.Array); ok {
				if stmts, converted := e.buildArrayStmts(array, loop); converted {
					return stmts, true
				}
			} else if _, isArray := types.ArrayElement(x.Info().Type); isArray && !containsSelfCall(x, loop.name) {
				value, item := e.jsWith(x, nil), e.temp("item")
				return []string{"for (const " + item + " of " + value + ") " + loop.output + ".push(" + item + ");", "return " + loop.output + ";"}, true
			}
		}
	}
	switch n := x.(type) {
	case *checker.Match:
		if !isEffectType(n.Value.Info().Type) {
			if isIrrefutableMatch(n) {
				return e.irrefutableStmts(n, loop)
			}
			if hasGuardedArm(n.Arms) || hasOrPattern(n.Arms) {
				return e.constructorMatchStmts(n, loop)
			}
			if isBoolMatch(n.Arms) && !hasGuardedArm(n.Arms) {
				return e.branchStmts(e.jsWith(n.Value, nil), boolArmOf(n, "true"), boolArmOf(n, "false"), loop)
			}
			return e.constructorMatchStmts(n, loop)
		}
	case *checker.If:
		return e.branchStmts(e.jsWith(n.Condition, nil), n.Then, n.Else, loop)
	case *checker.Let:
		// Sequential bindings hoist to consts of the enclosing body, exactly as
		// in expression position: each initializer reads the bindings before
		// it under a fresh temp name, so no const reads itself and none share
		// a name. A statement position is a straight-line stretch, so the
		// bindings hoist here rather than staying an IIFE.
		var out []string
		body, names := e.hoistLet(n, &out, e.js)
		var converted bool
		e.withLocals(names, func() {
			var inner []string
			inner, converted = e.stmts(body, loop)
			out = append(out, inner...)
		})
		return out, converted
	}
	// Anything else is one expression: hoist what it needs, then return it.
	var hoisted []string
	text := e.jsWith(x, &hoisted)
	return append(hoisted, "return "+text+";"), false
}

// linearCall rewrites a self call's arguments into the next loop step. A
// consumed array parameter passed a rest keeps its own array and takes that
// rest's offset; any other argument restarts that parameter at offset zero.
// It returns the rewritten arguments and each consumed parameter's next offset.
func (e *emitter) linearCall(args []checker.Expr, loop *tailContext) ([]checker.Expr, map[string]arrayOffset) {
	values := append([]checker.Expr(nil), args...)
	next := make(map[string]arrayOffset, len(loop.paramOffsets))
	for param, current := range loop.paramOffsets {
		arrayIndex := indexOf(loop.params, param)
		if arrayIndex < 0 || arrayIndex >= len(values) {
			continue
		}
		offset := noOffset
		if sameName(values[arrayIndex], param) {
			offset = current
		}
		if rest, ok := values[arrayIndex].(*checker.Name); ok {
			if restOffset, found := loop.restOffsets[rest.Text]; found {
				values[arrayIndex] = &rewrittenName{ExprInfo: *rest.Info(), text: loop.array(rest.Text)}
				offset = restOffset
			}
		}
		next[param] = offset
	}
	return values, next
}

// captureClosureParams binds each parameter a nested closure reads to a
// temporary for one loop iteration, and rewrites the closure's references to
// read the temporary. A self tail call reassigns the parameter slots, so a
// closure reading a slot directly sees a later iteration's value: the closure
// passed onward called itself, and one capturing another parameter answered
// with the final iteration's value. Only references inside a lambda move;
// direct reads keep the slot, so the linear rest machinery still sees the
// parameter it planned for. The mutual driver binds the same way at the top
// of each case (design.md#stack-safe-recursion).
func (e *emitter) captureClosureParams(body checker.Expr, params []string) (checker.Expr, []string) {
	captured := closureReads(body, params)
	if len(captured) == 0 {
		return body, nil
	}
	subst := make(map[string]string, len(captured))
	var declarations []string
	for _, param := range captured {
		temp := e.temp("cap")
		subst[param] = temp
		declarations = append(declarations, "const "+temp+" = "+param+";")
	}
	rewritten := rewriteAt(body, map[string]bool{}, false, func(n *checker.Name, inLambda bool) (string, bool) {
		if !inLambda {
			return "", false
		}
		text, ok := subst[n.Text]
		return text, ok
	})
	return rewritten, declarations
}

// loopStmts runs the tail-call walk over a loop body with closure-read
// parameters captured by value. It returns the statements, the capture
// declarations to write at the top of each iteration, and whether a call
// converted. The uncaptured body is walked first: a body with no converted
// call is not a loop, its parameters are never reassigned, and it emits
// exactly what it emitted before, temporaries included.
func (e *emitter) loopStmts(body checker.Expr, loop *tailContext) ([]string, []string, bool) {
	stmts, converted := e.scratchStmts(body, loop)
	if !converted {
		return stmts, nil, false
	}
	captured, declarations := e.captureClosureParams(body, loop.params)
	if len(declarations) == 0 {
		return stmts, nil, true
	}
	stmts, _ = e.scratchStmts(captured, loop)
	return stmts, declarations, true
}

// linearTailArgs turns a self tail call into the next loop step: the arguments
// are reassigned and each changed offset is assigned, then the caller continues.
func (e *emitter) linearTailArgs(args []checker.Expr, sources []checker.DictionaryArgument, loop *tailContext) []string {
	values, next := e.linearCall(args, loop)
	stmts := make([]string, 0, len(sources)+len(values)*2+len(loop.params))
	dictionaryTemps := make([]string, len(loop.dictionaries))
	for i := range loop.dictionaries {
		source := checker.DictionaryArgument(checker.ParameterDictionary{Index: i})
		if i < len(sources) {
			source = sources[i]
		}
		dictionaryTemps[i] = e.fresh("dictarg")
		stmts = append(stmts, "const "+dictionaryTemps[i]+" = "+e.dictionaryValue(source)+";")
	}
	argumentTemps := make([]string, len(values))
	for i, value := range values {
		var lifted []string
		text := e.jsWith(value, &lifted)
		stmts = append(stmts, lifted...)
		argumentTemps[i] = e.fresh("arg")
		stmts = append(stmts, "const "+argumentTemps[i]+" = "+text+";")
	}
	for i, param := range loop.dictionaries {
		stmts = append(stmts, param+" = "+dictionaryTemps[i]+";")
	}
	for i, param := range loop.params {
		stmts = append(stmts, param+" = "+argumentTemps[i]+";")
	}
	for _, param := range loop.params {
		if offset := next[param]; offset != loop.paramOffsets[param] {
			stmts = append(stmts, loop.paramOffsets[param].value()+" = "+offset.value()+";")
		}
	}
	return stmts
}

// buildArrayStmts pushes each element in source order. It uses a loop for spread
// values, so a large array does not become a large argument list.
func (e *emitter) buildArrayStmts(array *checker.Array, loop *tailContext) ([]string, bool) {
	var out []string
	for i, element := range array.Elements {
		if call, ok := saturatedSelfCall(element.Value, loop.name, len(loop.params)); ok && element.Spread && i == len(array.Elements)-1 {
			callExpr, _ := element.Value.(*checker.Call)
			var dictionaries []checker.DictionaryArgument
			if callExpr != nil {
				dictionaries = callExpr.Function.Info().Dictionaries
			}
			out = append(out, e.linearTailArgs(call, dictionaries, loop)...)
			out = append(out, "continue;")
			return out, true
		}
		value := e.jsWith(element.Value, nil)
		if !element.Spread {
			out = append(out, loop.output+".push("+value+");")
			continue
		}
		item := e.temp("item")
		out = append(out, "for (const "+item+" of "+value+") "+loop.output+".push("+item+");")
	}
	return append(out, "return "+loop.output+";"), true
}

// branchStmts emits a condition and its two results as an if/else. Each result
// is a statement sequence, so a branch that is itself a match nests a switch
// instead of an IIFE.
func (e *emitter) branchStmts(condition string, whenTrue, whenFalse checker.Expr, loop *tailContext) ([]string, bool) {
	yes, convertedYes := e.stmts(whenTrue, loop)
	no, convertedNo := e.stmts(whenFalse, loop)
	out := []string{"if (" + condition + ") {"}
	for _, stmt := range yes {
		out = append(out, "  "+stmt)
	}
	out = append(out, "} else {")
	for _, stmt := range no {
		out = append(out, "  "+stmt)
	}
	out = append(out, "}")
	return out, convertedYes || convertedNo
}

// scratchStmts runs stmts into a throwaway writer and restores what the run
// touched, so a discarded trial leaves the emitter exactly as it was: the
// writer, the temporary counter and the marks go with the discarded text, and
// withLocals has already put back the names the trial bound.
func (e *emitter) scratchStmts(x checker.Expr, loop *tailContext) ([]string, bool) {
	savedWriter, savedTempID := e.w, e.tempID
	e.w = newWriter(nil)
	stmts, converted := e.stmts(x, loop)
	e.w, e.tempID = savedWriter, savedTempID
	return stmts, converted
}

// tailCall matches a saturated self call and returns its arguments.
func (e *emitter) tailCall(x checker.Expr, name string) ([]checker.Expr, []checker.DictionaryArgument, bool) {
	call, ok := x.(*checker.Call)
	if !ok {
		return nil, nil, false
	}
	head, args := call.Function, call.Arguments
	fn, ok := head.(*checker.Name)
	if !ok || fn.Text != name {
		return nil, nil, false
	}
	// A local binding that shadows the name is a different function. Matching on
	// the name alone turned `let f = (x) -> 42 in f(n)` inside f into a jump to f,
	// which dropped the call and looped forever.
	if e.locals[fn.Text] {
		return nil, nil, false
	}
	if len(e.stack) == 0 || len(e.stack[len(e.stack)-1].params) != len(args) {
		return nil, nil, false
	}
	return args, call.Function.Info().Dictionaries, true
}

func sameName(expr checker.Expr, name string) bool {
	switch identifier := expr.(type) {
	case *checker.Name:
		return identifier.Text == name
	case *rewrittenName:
		return identifier.text == name
	default:
		return false
	}
}

// reachesValueMatch reports whether x's spine of matches and branches reaches a
// value match. That is the one expression with no expression form in
// JavaScript, so a body that reaches one has to be a block of statements.
func reachesValueMatch(x checker.Expr) bool {
	switch n := x.(type) {
	case *checker.Match:
		if !isBoolMatch(n.Arms) && !isEffectType(n.Value.Info().Type) {
			return true
		}
		for _, arm := range n.Arms {
			if reachesValueMatch(arm.Body) {
				return true
			}
		}
	case *checker.If:
		return reachesValueMatch(n.Then) || reachesValueMatch(n.Else)
	case *checker.Let:
		return reachesValueMatch(n.Body)
	}
	return false
}

func boolArmOf(n *checker.Match, name string) checker.Expr {
	for _, arm := range n.Arms {
		if arm.Pattern.Name == name {
			return arm.Body
		}
	}
	return &checker.Literal{ExprInfo: checker.ExprInfo{Span: n.Info().Span, Type: types.Unit}}
}

// exprReads reports whether x reads name from its enclosing scope. Shadowing
// follows the one lexical rule in checker.FreeNames: sequential bindings apply
// from the binding after their own initializer on, so a later initializer
// reading an earlier sibling is not a read of the outside.
func exprReads(x checker.Expr, name string) bool {
	return checker.FreeNames(x, nil)[name]
}

// --- pure expressions -------------------------------------------------------

// js emits a non-Effect expression as plain JavaScript (design.md#plain-js-for-pure-code).
func (e *emitter) js(x checker.Expr) string {
	return e.jsWith(x, nil)
}

// jsWith is js with a hoist buffer: a let in expression position lifts its
// bindings to consts of the enclosing body where evaluation order allows (a
// straight-line stretch, never out of a conditional branch).
func (e *emitter) jsWith(x checker.Expr, stmts *[]string) string {
	text, _ := e.jsLowered(x, stmts)
	return text
}

// jsLowered emits x and reports the JavaScript precedence of the text it wrote.
// Every case states the precedence of its own form, so an operand site asks the
// form that was emitted and no other, and a position that does not bind (an
// argument, a branch) ignores it.
func (e *emitter) jsLowered(x checker.Expr, stmts *[]string) (string, int) {
	e.w.at(x.Info().Span)
	// A value position may hold an Effect: a do block or a layer passed as a
	// value is a description, and a description is a value (design.md#plain-js-for-pure-code).
	if isEffectType(x.Info().Type) {
		return e.effLowered(x, nil)
	}
	return e.pureLowered(x, stmts)
}

// pureLowered emits a pure expression. jsLowered sends Effect-typed values to
// effLowered first, which falls back here for the shapes it does not own, so this
// switch sees Effect-typed values only as plain data.
func (e *emitter) pureLowered(x checker.Expr, stmts *[]string) (string, int) {
	if rewritten, ok := x.(*rewrittenName); ok {
		return rewritten.text, precPostfix
	}
	switch n := x.(type) {
	case *checker.Literal:
		return e.literal(n)
	case *checker.Name:
		return e.name(n)
	case *checker.Lambda:
		return e.lambda(n), precConditional
	case *checker.Call:
		return e.call(n, stmts)
	case *checker.Construct:
		return e.construct(n, stmts), precPostfix
	case *checker.Record:
		return e.record(n, stmts), precPostfix
	case *checker.Update:
		return e.update(n, stmts), precPostfix
	case *checker.Select:
		if n.ServiceLabel != "" {
			return e.serviceValue(n)
		}
		if n.Protocol != "" {
			if primitive := primitiveMethodValue(n); primitive != nil {
				return e.lambda(primitive), precConditional
			}
			if len(n.Info().Dictionaries) == 0 {
				refuse("a checked protocol method has no selected dictionary: %s.%s", n.Protocol, n.Field)
			}
			return e.dictionaryValue(n.Info().Dictionaries[0]) + "." + n.Field, precPostfix
		}
		if n.Value == nil {
			refuse("a checked selection has no receiver: %s", n.Field)
		}
		if text, ok := e.kernelValue(n); ok {
			return text, precConditional
		}
		if e.deepFrame && deepNativeHead(n) && checker.Expr(n) != e.callHead {
			refuse("stacksafe: %s is named as a value in a marked function; call it directly, so the call can pass the depth to its callback (design.md#stacksafe-calls)", n.Value.(*checker.Name).Text+"."+n.Field)
		}
		receiver, receiverPrec := e.jsLowered(n.Value, stmts)
		return e.parenthesizeOperand(receiver, receiverPrec, precPostfix, false) + "." + n.Field, precPostfix
	case *checker.Unary:
		if n.Operator == syntax.Not {
			operand, prec := e.jsLowered(n.Operand, stmts)
			return "!" + e.parenthesizeOperand(operand, prec, precUnary, false), precUnary
		}
		operand, operandPrec := e.jsLowered(n.Operand, stmts)
		// Unary minus at int is 0 - a, which is +0 at 0 where -a is -0
		// (design.md#int-division). At float it is the plain operator; any other
		// type calls its Neg dictionary (design.md#operator-protocols).
		if types.Equal(n.Info().Type, types.Int) {
			if literal, isLiteral := n.Operand.(*checker.Literal); isLiteral && strings.Trim(literal.Value, "0") != "" {
				return "(-" + operand + ")", precPostfix // a nonzero numeral cannot make -0
			}
			return "(0 - " + e.parenthesizeOperand(operand, operandPrec, precAdd, true) + ")", precPostfix
		}
		if !types.Equal(n.Info().Type, types.Float) {
			if len(n.Info().Dictionaries) == 0 {
				refuse("a checked Neg operator has no selected dictionary")
			}
			return e.dictionaryValue(n.Info().Dictionaries[0]) + ".neg(" + operand + ")", precPostfix
		}
		// The parentheses are the emitter's own: a prefix minus followed by a minus
		// reads as a decrement.
		return "(-" + e.parenthesizeOperand(operand, operandPrec, precUnary, true) + ")", precPostfix
	case *checker.Binary:
		return e.binary(n, stmts)
	case *checker.Match:
		return e.matchExpr(n, stmts, false)
	case *checker.Let:
		return e.jsLet(n, stmts)
	case *checker.If:
		condition, conditionPrec := e.jsLowered(n.Condition, stmts)
		then := e.jsWith(n.Then, nil)
		otherwise := e.jsWith(n.Else, nil)
		return e.conditional(condition, conditionPrec, then, otherwise)
	case *checker.Array:
		return e.array(n, stmts), precPostfix
	case *checker.Tuple:
		return e.tuple(n, stmts), precPostfix
	case *checker.Do:
		return e.doBlock(n, stmts)
	case *checker.Provide:
		// A provide expression must produce an Effect value.
		panic("emit: impure node in pure position")
	}
	panic(fmt.Sprintf("emit: unhandled expression %T", x))
}

// lambda emits a function value at its definition arity. The arity is the
// count of leading arrows of the type; the body's lambda chain may be shorter
// when the type's arrows hide in a definition (arity is the type's, and the
// body is the lambda chain of the value).
func (e *emitter) lambda(n *checker.Lambda) string {
	return e.lambdaWithPrefix(n, nil)
}

func (e *emitter) lambdaWithPrefix(n *checker.Lambda, prefix []string) string {
	params, body := lambdaChain(n)
	var out string
	allParams := append(append([]string{}, prefix...), params...)
	e.withLocals(allParams, func() {
		saved := e.stack
		e.stack = nil // a nested lambda ends the enclosing tail-call loop
		savedW, savedFrame := e.w, e.deepFrame
		e.w = newWriter(nil)
		e.deepFrame = e.markedScope
		block := e.blockBody(body)
		text := e.w.text.String()
		e.w, e.deepFrame = savedW, savedFrame
		e.stack = saved
		if hasDeepCall(text) {
			out = e.deepLambda(allParams, text, block)
		} else {
			out = "(" + strings.Join(allParams, ", ") + ") => " + text
		}
	})
	return out
}

// isLemmaCall reports whether n calls a lemma: its callee is a name whose declaration the
// checker recorded in Program.Lemmas, the one definition of a lemma (design.md#lemmas). A local
// or parameter has no declaration, and a foreign member or an intrinsic is never recorded.
func (e *emitter) isLemmaCall(n *checker.Call) bool {
	name, ok := n.Function.(*checker.Name)
	return ok && e.lemmas[name.Declaration]
}

// erasedLemmaCall lowers a direct call of a lemma in a default build to the proof value
// (design.md#lemmas item 7). An argument that is not a name or a literal is still evaluated, in
// source order, because it may not return.
func (e *emitter) erasedLemmaCall(args []checker.Expr, stmts *[]string) (string, int) {
	var effects []string
	for _, arg := range args {
		switch arg.(type) {
		case *checker.Name, *checker.Literal:
			continue
		}
		text, _ := e.jsLowered(arg, stmts)
		effects = append(effects, text)
	}
	if len(effects) == 0 {
		return "null", precPostfix
	}
	return "(" + strings.Join(append(effects, "null"), ", ") + ")", precPostfix
}

// call emits a call. Every form it writes is postfix except a partial application
// of a foreign member, which is an arrow (foreignUse reports that).
func (e *emitter) call(n *checker.Call, stmts *[]string) (string, int) {
	head, args := n.Function, n.Arguments
	if !e.checked && e.isLemmaCall(n) {
		return e.erasedLemmaCall(args, stmts)
	}
	if name, ok := head.(*checker.Name); ok {
		if len(e.stack) > 0 {
			loop := &e.stack[len(e.stack)-1]
			if name.Text == loop.name && loop.worker != "" && len(args) == len(loop.params) {
				values, next := e.linearCall(args, loop)
				callArgs := make([]string, 0, len(name.Info().Dictionaries)+len(values)+len(loop.params)+1)
				for _, source := range name.Info().Dictionaries {
					callArgs = append(callArgs, e.dictionaryValue(source))
				}
				callArgs = append(callArgs, e.callArgs(values, stmts)...)
				for _, param := range loop.params {
					if offset, consumed := next[param]; consumed {
						callArgs = append(callArgs, offset.value())
					}
				}
				if loop.output != "" {
					callArgs = append(callArgs, loop.output)
				}
				if e.deepFrame {
					return callOpen + loop.worker + callSep + strings.Join(callArgs, ", ") + callClose, precPostfix
				}
				return loop.worker + "(" + strings.Join(callArgs, ", ") + ")", precPostfix
			}
		}
		if name, isMarked := e.markedCallee(head); isMarked {
			return e.markedCall(name, args, stmts), precPostfix
		}
		if name.Intrinsic != checker.NoIntrinsic {
			if text, ok := e.intrinsicCall(name.Intrinsic, n, args, stmts, n.Info().Type); ok {
				return text, precPostfix
			}
		}
		if binding, isForeign := e.foreignMember(name.Text); isForeign {
			return e.foreignUse(n, binding, args, stmts)
		}
		if text, ok := e.intrinsicCall(name.Intrinsic, n, args, stmts, n.Info().Type); ok {
			return text, precPostfix
		}
		if len(name.Info().Dictionaries) > 0 {
			values := make([]string, 0, len(name.Info().Dictionaries)+len(args))
			for _, source := range name.Info().Dictionaries {
				values = append(values, e.dictionaryValue(source))
			}
			values = append(values, e.callArgs(args, stmts)...)
			if e.deepFrame && e.takesDepth(head) {
				return valueCall(e.referenceName(name), values), precPostfix
			}
			return e.referenceName(name) + "(" + strings.Join(values, ", ") + ")", precPostfix
		}
	}
	if selected, ok := head.(*checker.Select); ok {
		if selected.ServiceLabel != "" {
			return e.serviceCall(selected, args, stmts), precPostfix
		}
		if base, isName := selected.Value.(*checker.Name); isName {
			if text, prec, ok := e.kernelCall(base, selected.Field, args, stmts); ok {
				return text, prec
			}
			if base.Declaration == checker.CoreArrayDeclarationID && selected.Field == "at" && len(args) == 2 {
				receiver, receiverPrec := e.jsLowered(args[0], stmts)
				index := e.jsWith(args[1], stmts)
				return e.parenthesizeOperand(receiver, receiverPrec, precPostfix, false) + "[" + index + "]", precPostfix
			}
			if base.Declaration == checker.CoreRefDeclarationID {
				if text, ok := e.refCall(selected.Field, args, stmts); ok {
					return text, precPostfix
				}
			}
			if base.Declaration == checker.CoreMapDeclarationID {
				if text, ok := e.mapCall(selected.Field, args, stmts); ok {
					return text, precPostfix
				}
			}
			if base.Declaration == checker.CoreSeqDeclarationID {
				if text, ok := e.seqCall(selected.Field, args, stmts); ok {
					return text, precPostfix
				}
			}
		}
	}
	e.callHead = head
	fn, fnPrec := e.jsLowered(head, stmts)
	e.callHead = nil
	fn = e.parenthesizeOperand(fn, fnPrec, precPostfix, false)
	values := make([]string, 0, len(args))
	if selected, ok := head.(*checker.Select); ok && selected.Protocol != "" {
		for _, source := range selected.Info().Dictionaries[1:] {
			values = append(values, e.dictionaryValue(source))
		}
	}
	values = append(values, e.callArgs(args, stmts)...)
	if e.deepFrame {
		if deepNativeHead(head) {
			fn += "D"
		}
		if e.takesDepth(head) {
			return valueCall(fn, values), precPostfix
		}
	}
	return fmt.Sprintf("%s(%s)", fn, strings.Join(values, ", ")), precPostfix
}

// foreignBindingUse emits a function-typed binding whose value is a USE of a
// foreign member: a bare name, or a call the declaration leaves open. The use
// emits its own closure over the arguments it does not supply, so the host call
// happens once where the binding is and not on every application of the result.
//
// stmts is nil on purpose. A hoist buffer would have nowhere to go: this text is
// written straight into the binding's line, where a lifted const would land after
// the line ended. A nil buffer is what jsLet answers to with an IIFE, so a local
// let in an argument becomes a self-contained expression instead of a lost binding.
// TestForeignBindingWithALetInArgumentEmitsAnIIFE runs that shape under node.
func (e *emitter) foreignBindingUse(bind checker.Binding) (string, bool) {
	head, args := bind.Value, []checker.Expr(nil)
	if call, isCall := bind.Value.(*checker.Call); isCall {
		head, args = call.Function, call.Arguments
	}
	name, isName := head.(*checker.Name)
	if !isName || name.Intrinsic != checker.NoIntrinsic {
		return "", false
	}
	member, isForeign := e.foreignMember(name.Text)
	if !isForeign {
		return "", false
	}
	text, _ := e.foreignUse(bind.Value, member, args, nil)
	return text, true
}

func applySingly(values []string) string {
	var b strings.Builder
	for _, value := range values {
		b.WriteString("(")
		b.WriteString(value)
		b.WriteString(")")
	}
	return b.String()
}

func (e *emitter) callArgs(args []checker.Expr, stmts *[]string) []string {
	values := make([]string, len(args))
	for i, arg := range args {
		values[i] = e.jsWith(arg, stmts)
	}
	return values
}

// intrinsicCall emits the calls whose heads name prelude or runtime
// intrinsics: ok and err, the Ref operations, and the Map operations.
// It reports whether the head was one of them.
func (e *emitter) intrinsicCall(intrinsic checker.Intrinsic, call checker.Expr, args []checker.Expr, stmts *[]string, result types.Type) (string, bool) {
	switch intrinsic {
	case checker.OkIntrinsic, checker.ErrIntrinsic:
		if len(args) == 1 {
			values := e.callArgs(args, stmts)
			runtimeName := "Succeed"
			if intrinsic == checker.ErrIntrinsic {
				runtimeName = "Fail"
			}
			return e.marked(e.use(runtimeName), call) + "(" + values[0] + ")", true
		}
	case checker.SyncIntrinsic, checker.TrySyncIntrinsic, checker.PromiseIntrinsic, checker.TryPromiseIntrinsic:
		if len(args) == 1 {
			values := e.callArgs(args, stmts)
			return entryCall(e, intrinsic, call, values[0]), true
		}
	case checker.ExpectIntrinsic:
		// args are the condition and its message (S25). The failure is the
		// ExpectFailed case of the error row, shaped as every tagged error is.
		if len(args) == 2 {
			values := e.callArgs(args, stmts)
			return "(" + values[0] + " ? " + e.marked(e.use("Succeed"), call) + "(null) : " +
				e.marked(e.use("Fail"), call) + "({ _tag: \"ExpectFailed\", message: " + values[1] + " }))", true
		}
	}
	return "", false
}

// entryCall is an entry form applied to its thunk (design.md#effect-members). sync
// and trySync capture a throw and take the answer as it stands; promise and
// tryPromise also wait for the answer. The second argument picks the channel a
// failure lands on: a defect when false, a typed JsError when true.
func entryCall(e *emitter, intrinsic checker.Intrinsic, call checker.Expr, thunk string) string {
	runtimeName, typed := "CaptureSync", false
	switch intrinsic {
	case checker.TrySyncIntrinsic:
		typed = true
	case checker.PromiseIntrinsic:
		runtimeName = "Perform"
	case checker.TryPromiseIntrinsic:
		runtimeName, typed = "Perform", true
	}
	return e.marked(e.use(runtimeName), call) + "(" + thunk + ", " + strconv.FormatBool(typed) + ")"
}

// intExpression is int `/` or `%` as JavaScript computes it: division truncates
// toward zero and the remainder takes the dividend's sign. The added 0 turns a
// negative zero (-1 / 2 truncated, or -2 % 2) into 0, so no int observes a zero's
// sign (design.md#int-division).
func intExpression(op syntax.Kind, a, b string) string {
	if op == syntax.Slash {
		return "(Math.trunc(" + a + " / " + b + ") + 0)"
	}
	return "(" + a + " % " + b + " + 0)"
}

func title(name string) string {
	return strings.ToUpper(name[:1]) + name[1:]
}

// runtimeIntrinsic maps a Ref or Map member to the runtime function that
// implements it at definition arity. Map has no emitter helper: an alias would
// shadow the JavaScript Map the run boundary uses.
func runtimeIntrinsic(namespace, field string) (string, bool) {
	functions := map[string]map[string]string{
		"Ref": {"new": "RefNew", "get": "RefGet", "set": "RefSet", "eq": "RefEq"},
		"Map": {"new": "MapNew", "has": "MapHas", "get": "MapGet", "set": "MapSet", "remove": "MapRemove", "values": "MapValues", "keys": "MapKeys", "entries": "MapEntries"},
	}
	members, known := functions[namespace]
	if !known {
		return "", false
	}
	runtimeFunction, known := members[field]
	return runtimeFunction, known
}

// refCall emits a Ref operation at definition arity. The runtime functions are
// plain, so the result is never lifted: an Effect value is a value, and a do
// step runs whatever value it is given (design.md#plain-js-for-pure-code).
func (e *emitter) seqCall(field string, args []checker.Expr, stmts *[]string) (string, bool) {
	if field != "fold" || len(args) != 3 {
		return "", false
	}
	rang, ok := args[0].(*checker.Range)
	if !ok {
		// A Seq the checker built but not from a closed range: nothing yet makes
		// one, so a call that reaches this point is a checker gap.
		return "", false
	}
	// Seq.fold(lo..hi, init, step) is the one loop over a range. It is a plain
	// JavaScript for-loop over the bounds: the range allocates nothing and the
	// loop's stack use does not grow with its length
	// (design.md#range-folds).
	lo := e.js(rang.Lo)
	hi := e.js(rang.Hi)
	init := e.js(args[1])
	step := e.jsWith(args[2], stmts)
	acc := e.temp("acc")
	i := e.temp("i")
	apply := "(" + step + ")(" + acc + ", " + i + ")"
	if e.deepFrame {
		apply = valueCall("("+step+")", []string{acc, i})
	}
	loop := []string{
		"let " + acc + " = " + init + ";",
		"for (let " + i + " = " + lo + "; " + i + " < " + hi + "; " + i + "++) { " + acc + " = " + apply + "; }",
	}
	if stmts == nil {
		// No hoist buffer: the fold sits where its enclosing form may skip it (a
		// branch, the right side of `and`/`or`), so its loop runs inside the
		// expression, as a let's IIFE does.
		return e.iife(" " + strings.Join(loop, " ") + " return " + acc + "; "), true
	}
	*stmts = append(*stmts, loop...)
	return acc, true
}

func (e *emitter) refCall(field string, args []checker.Expr, stmts *[]string) (string, bool) {
	runtimeFunction, known := runtimeIntrinsic("Ref", field)
	if !known {
		return "", false
	}
	values := e.callArgs(args, stmts)
	return e.use(runtimeFunction) + "(" + strings.Join(values, ", ") + ")", true
}

// mapCall emits a Map operation selected off the Map namespace. Map.new is a
// nullary intrinsic: its unit argument is a source-level call token and is
// erased, matching the golden convention.
func (e *emitter) mapCall(field string, args []checker.Expr, stmts *[]string) (string, bool) {
	runtimeFunction, known := runtimeIntrinsic("Map", field)
	if !known {
		return "", false
	}
	if field == "new" {
		return e.use(runtimeFunction) + "()", true
	}
	values := e.callArgs(args, stmts)
	return e.use(runtimeFunction) + "(" + strings.Join(values, ", ") + ")", true
}

// serviceValue emits a reference to a service method as a value: a function
// that reads the capability and applies the method at its declared arity. The
// method always sits behind the runtime boundary, which expects an Effect
// back, so a plain result is lifted through Succeed.
func (e *emitter) serviceValue(n *checker.Select) (string, int) {
	domains := funcDomains(serviceCallType(n.Info().Type))
	args := make([]string, len(domains))
	for i := range domains {
		args[i] = e.temp("a")
	}
	body := e.serviceBody(n, args)
	e.w.at(n.Info().Span)
	inner := e.use("FlatMap") + "(" + e.use("Service") + "(" + strconv.Quote(e.labelKey(n.ServiceLabel)) + "), ($cap) => " + body + ")"
	if len(args) == 0 {
		return inner, precPostfix
	}
	return "(" + strings.Join(args, ", ") + ") => " + inner, precConditional
}

// serviceResult lifts the value a service member returns into an Effect. A member
// declared to return Effect may answer with a runtime Effect, a Promise or a plain
// value, and the boundary runs, awaits or lifts each; a member declared with a plain
// result is lifted whole. The call's own type cannot say which: the checker folds an
// Effect result into the service read, so the declared member is read back from the
// service surface that the call's requirements carry.
func (e *emitter) serviceResult(label, field string, callType types.Type, result string) string {
	declared, found := serviceMemberType(callType, label, field)
	if found {
		if _, _, _, returnsEffect := types.EffectParts(checker.DeclaredResult(declared)); returnsEffect {
			return e.use("Perform") + "(() => " + result + ", " + strconv.FormatBool(typedChannel(declared)) + ")"
		}
	}
	return e.use("Succeed") + "(" + result + ")"
}

// typedChannel reports whether a host failure in a service member is a typed
// failure or a defect, which design.md#js-error gives to the member's DECLARED error
// row: a host failure is typed when that row holds the JsError case, and a defect
// otherwise. A bare `e` is a defect on purpose: the member promises whatever the
// caller instantiates e to, and dropping a JsError into that choice breaks it.
func typedChannel(declared types.Type) bool {
	_, errorRow, _, isEffect := types.EffectParts(checker.DeclaredResult(declared))
	if !isEffect {
		return false
	}
	return checker.HoldsCase(errorRow, "JsError")
}

// serviceMemberType finds a member's declared type in the requirements of the Effect
// that a service call has. The requirements hold the label's whole surface.
func serviceMemberType(callType types.Type, label, field string) (types.Type, bool) {
	requirements, _, _, isEffect := types.EffectParts(checker.DeclaredResult(callType))
	if !isEffect {
		return nil, false
	}
	requirementsRecord, isRecord := requirements.(types.RecordType)
	if !isRecord {
		return nil, false
	}
	surface, found := rowEntry(requirementsRecord.Row(), label)
	if !found {
		return nil, false
	}
	record, isSurface := surface.(types.RecordType)
	if !isSurface {
		return nil, false
	}
	return rowEntry(record.Row(), field)
}

func rowEntry(row types.Type, label string) (types.Type, bool) {
	for {
		extend, ok := row.(types.RowExtend)
		if !ok {
			return nil, false
		}
		if extend.Label == label {
			return extend.Value(), true
		}
		row = extend.Tail()
	}
}

// serviceCall emits a call whose head is a service method selection.
func (e *emitter) serviceCall(selected *checker.Select, args []checker.Expr, stmts *[]string) string {
	label := selected.ServiceLabel
	values := e.callArgs(args, stmts)
	apply := func(callArgs []string) string {
		result := e.serviceBody(selected, callArgs)
		return e.marked(e.use("FlatMap"), selected) + "(" + e.marked(e.use("Service"), selected) + "(" + strconv.Quote(e.labelKey(label)) + "), ($cap) => " + result + ")"
	}
	return apply(values)
}

func (e *emitter) construct(n *checker.Construct, stmts *[]string) string {
	fields := make([]string, len(n.Fields))
	for i, field := range n.Fields {
		fields[i] = e.recordKey(field.Label) + ": " + e.fieldValue(field.Value, n.Fields, stmts)
	}
	return constructLiteral(n.Constructor, n.Representation, fields)
}

// constructLiteral is a constructor value in the target, given each field as
// `label: value` text in declaration order. A checked build's requires clause
// renders its constructors here too, so a representation is written once.
func constructLiteral(name string, representation types.Representation, fields []string) string {
	if len(fields) == 0 {
		return constructorValue(name, representation)
	}
	if representation == types.PlainObject {
		return "{ " + strings.Join(fields, ", ") + " }"
	}
	return "{ _tag: " + strconv.Quote(name) + ", " + strings.Join(fields, ", ") + " }"
}

// fieldValue emits one field of a record or constructor literal. Source
// evaluation order is the language's, so when any field can perform an effect
// the fields are bound to temporaries in source order and the literal reads
// them in the canonical order. When every field is pure, the values are
// inlined in canonical order, which is what the goldens show.
func (e *emitter) fieldValue(value checker.Expr, fields []checker.RecordField, stmts *[]string) string {
	if !anyFieldEffectful(fields) {
		return e.jsWith(value, stmts)
	}
	if stmts == nil {
		// No hoist target (inside a conditional branch): the value is inlined,
		// which keeps the literal's own order.
		return e.js(value)
	}
	temp := e.temp("field")
	*stmts = append(*stmts, "const "+temp+" = "+e.js(value)+";")
	return temp
}

// anyFieldEffectful reports whether building any field of the literal can
// perform an effect: an Effect-typed field value builds a description, and a
// service or Ref operation performs a host call while the description is built.
func anyFieldEffectful(fields []checker.RecordField) bool {
	for _, field := range fields {
		if isEffectType(field.Value.Info().Type) || containsEffectValue(field.Value) {
			return true
		}
	}
	return false
}

// containsEffectValue reports whether x holds a value whose construction can
// perform an effect.
// containsEffectValue reports whether building x can perform an effect: an
// Effect-typed call builds a description whose host calls run while it is
// built, and a service read looks the capability up.
func containsEffectValue(x checker.Expr) bool {
	found := false
	walk(x, func(node checker.Expr) bool {
		if found {
			return false
		}
		switch n := node.(type) {
		case *checker.Call:
			if isEffectType(n.Info().Type) {
				found = true
				return false
			}
		case *checker.Select:
			if n.ServiceLabel != "" {
				found = true
				return false
			}
		}
		return true
	})
	return found
}

func constructorValue(name string, representation types.Representation) string {
	if representation == types.StringLiteral {
		return strconv.Quote(name)
	}
	if representation == types.PlainObject {
		return "{}"
	}
	return "{ _tag: " + strconv.Quote(name) + " }"
}

func (e *emitter) record(n *checker.Record, stmts *[]string) string {
	labels, _ := recordShape(n.Info().Type)
	fields := make([]string, len(labels))
	for i, label := range labels {
		fields[i] = e.recordKey(label) + ": " + e.fieldValue(recordField(n.Fields, label).Value, n.Fields, stmts)
	}
	inline := "{ " + strings.Join(fields, ", ") + "}"
	return inline
}

func (e *emitter) update(n *checker.Update, stmts *[]string) string {
	labels, open := recordShape(n.Info().Type)
	if open {
		var b strings.Builder
		b.WriteString("{ ...")
		b.WriteString(e.jsWith(n.Base, stmts))
		for _, field := range n.Fields {
			b.WriteString(", " + e.recordKey(field.Label) + ": ")
			b.WriteString(e.jsWith(field.Value, stmts))
		}
		b.WriteString(" }")
		return b.String()
	}
	// An expression base is bound once: to a const of the enclosing body, or of an
	// IIFE of its own where there is no body to bind into (an Effect call's
	// argument, a branch).
	if stmts == nil {
		var local []string
		literal := e.closedUpdate(n, labels, &local)
		if len(local) == 0 {
			return literal
		}
		return e.iife(" " + strings.Join(local, " ") + " return " + literal + "; ")
	}
	return e.closedUpdate(n, labels, stmts)
}

// closedUpdate emits a closed update as an explicit literal over the canonical
// order (design.md#record-update): no property iteration, one fixed shape. An
// expression base is bound once, to a const in stmts.
func (e *emitter) closedUpdate(n *checker.Update, labels []string, stmts *[]string) string {
	base := func() string { return e.jsWith(n.Base, stmts) }
	baseText := ""
	if _, ok := n.Base.(*checker.Name); !ok {
		baseText = e.temp("recordBase")
		*stmts = append(*stmts, "const "+baseText+" = "+base()+";")
		base = func() string { return baseText }
	} else {
		text := base()
		base = func() string { return text }
	}
	var b strings.Builder
	b.WriteString("{ ")
	for i, label := range labels {
		if i > 0 {
			b.WriteString(", ")
		}
		b.WriteString(label + ": ")
		written := false
		for _, field := range n.Fields {
			if field.Label == label {
				b.WriteString(e.jsWith(field.Value, stmts))
				written = true
				break
			}
		}
		if !written {
			b.WriteString(base() + "." + label)
		}
	}
	b.WriteString("}")
	return b.String()
}

// hoistLet appends one const per binding of n to stmts, under a fresh numbered
// temp from e.temp(binding.Name) (`$shared3`). `$` cannot appear in a Quill
// identifier, so a temp never meets a source name and two bindings never share
// one const. The emitted name reaches the body and every later binding through
// the rewriteAt/rewrittenName mechanism, so a reference follows the binding it
// means. emitValue emits one right-hand side (pure for jsLet, Effect-aware for
// effLet).
func (e *emitter) hoistLet(n *checker.Let, stmts *[]string, emitValue func(checker.Expr) string) (checker.Expr, []string) {
	subst := map[string]string{}
	names := make([]string, 0, len(n.Bindings))
	for _, binding := range n.Bindings {
		value := rewriteNames(binding.Value, subst)
		// A nameless binding is a block's pure statement: it runs in its place
		// and binds nothing.
		if binding.Name == "" {
			*stmts = append(*stmts, arrowBody(emitValue(value))+";")
			continue
		}
		// A hoisted binding leaves the let's scope and lands in the enclosing
		// body, so it always takes a fresh numbered name. The source name would
		// collide with an enclosing declaration, and two sibling lets that
		// reuse one name would emit two consts of it into the same buffer.
		emitted := e.temp(binding.Name)
		subst[binding.Name] = emitted
		*stmts = append(*stmts, "const "+emitted+" = "+emitValue(value)+";")
		names = append(names, emitted)
	}
	return rewriteNames(n.Body, subst), names
}

// jsLet emits a let. With a hoist buffer the bindings become consts of the
// enclosing body: in pure code they are referentially transparent, so evaluation
// order is preserved along a straight-line stretch. Every binding lifts under a
// fresh temp name, so it never collides with a declaration already there or with
// a sibling binding. Without a buffer (inside a conditional branch) the bindings
// belong to the branch, so the let stays an IIFE.
func (e *emitter) jsLet(n *checker.Let, stmts *[]string) (string, int) {
	if stmts == nil {
		return e.letIIFE(n, e.js, e.js), precPostfix
	}
	body, names := e.hoistLet(n, stmts, e.js)
	var out string
	var prec int
	e.withLocals(names, func() {
		out, prec = e.jsLowered(body, stmts)
	})
	return out, prec
}

// letIIFE emits a let in expression position, where its bindings cannot become
// consts of the enclosing body: the IIFE is the boundary that keeps a branch
// conditional. Its consts are the IIFE's own, so each keeps its source name and
// is renamed only when it clashes with a visible name, as a block step is
// (withStepLocal). emitValue and emitBody emit the bindings and the body, pure
// for jsLet and Effect-aware for effLet: an Effect binding is a description
// stored, never run where it is bound.
func (e *emitter) letIIFE(n *checker.Let, emitValue, emitBody func(checker.Expr) string) string {
	var b strings.Builder
	b.WriteString(" ")
	var bind func(bindings []checker.LetBinding)
	bind = func(bindings []checker.LetBinding) {
		if len(bindings) == 0 {
			b.WriteString("return " + emitBody(n.Body) + "; ")
			return
		}
		binding := bindings[0]
		value := emitValue(binding.Value)
		// A nameless binding is a block's pure statement: it runs in its place
		// and binds nothing.
		if binding.Name == "" {
			b.WriteString(arrowBody(value) + "; ")
			bind(bindings[1:])
			return
		}
		e.withStepLocal(binding.Name, func(local string) {
			b.WriteString("const " + local + " = " + value + "; ")
			bind(bindings[1:])
		})
	}
	bind(n.Bindings)
	return e.iife(b.String())
}

// matchExpr emits a match in expression position. Bool matches remain ternaries,
// constructor and literal matches use the decision tree, and array or tuple
// matches use the existing IIFE over length tests.
//
// effect says the arms hold Effect values. A missing arm is Succeed(null) rather
// than the null a pure match produces.
func (e *emitter) matchExpr(n *checker.Match, stmts *[]string, effect bool) (string, int) {
	if isIrrefutableMatch(n) {
		body, _ := e.irrefutableStmts(n, nil)
		return e.iife("\n" + strings.Join(body, "\n") + "\n"), precPostfix
	}
	if hasGuardedArm(n.Arms) || hasOrPattern(n.Arms) {
		return e.constructorMatchExpr(n, stmts, effect)
	}
	if isBoolMatch(n.Arms) && !hasGuardedArm(n.Arms) {
		e.refuseUnsupportedMatch(n)
		absent := "null"
		if effect {
			absent = e.use("Succeed") + "(null)"
		}
		condition, conditionPrec := e.jsLowered(n.Value, stmts)
		whenTrue, whenFalse := absent, absent
		for _, arm := range n.Arms {
			text, _ := e.armValue(arm.Body, effect)
			if arm.Pattern.Name == "true" {
				whenTrue = text
			} else {
				whenFalse = text
			}
		}
		return e.conditional(condition, conditionPrec, whenTrue, whenFalse)
	}
	if isUnionMatch(n) || isArrayMatch(n) || isTupleMatch(n) {
		return e.constructorMatchExpr(n, stmts, effect)
	}
	if isLiteralValueMatch(n) {
		return e.constructorMatchExpr(n, stmts, effect)
	}
	if isConstructorValueMatch(n) {
		return e.constructorMatchExpr(n, stmts, effect)
	}
	e.refuseUnsupportedMatch(n)
	panic("emit: a value match the checker accepted reached no lowering")
}

// isArrayMatch reports whether a match dispatches on a length rather than on a
// tag. The scrutinee's type is the answer, so the emitter asks the same question
// the checker asked when it checked the arms.
func isArrayMatch(n *checker.Match) bool {
	_, ok := types.ArrayElement(n.Value.Info().Type)
	return ok
}

// isTupleMatch reports whether a match dispatches on a tuple's elements by
// position. The scrutinee's type is the answer, as isArrayMatch's is; a tuple
// match and an array match share the chain-of-tests emission, differing only in
// that a tuple pattern states no length (design.md#tuples).
func isTupleMatch(n *checker.Match) bool {
	_, ok := types.TupleElements(n.Value.Info().Type)
	return ok
}

// armValue emits an arm body in expression position: through the effect form when
// effect says so, because an Effect value stays a value (design.md#plain-js-for-pure-code).
func (e *emitter) armValue(body checker.Expr, effect bool) (string, int) {
	if effect {
		return e.effLowered(body, nil)
	}
	return e.jsLowered(body, nil)
}

// binary emits an infix operation with the parentheses JS precedence demands
// and no more. Comparisons at int, float and string are the plain JavaScript
// operator; any other Ord use calls the dictionary (design.md#ord).
// Arithmetic at int and float is the plain JavaScript operator; any other type
// calls its dictionary (design.md#operator-protocols). `++` at string is `+`,
// at Array a spread of both sides, and otherwise an Append dictionary call.
// binary emits an operator. Only the plain JavaScript operators (scalar equality,
// ordering on primitives, and arithmetic or string concatenation) produce text
// whose precedence is the operator's own; each other lowering is a call.
func (e *emitter) binary(n *checker.Binary, stmts *[]string) (string, int) {
	left, leftPrec := e.jsLowered(n.Left, stmts)
	rightStmts := stmts
	if n.Operator == syntax.And || n.Operator == syntax.Or {
		rightStmts = nil // the right side runs only where the left lets it
	}
	right, rightPrec := e.jsLowered(n.Right, rightStmts)
	switch n.Operator {
	case syntax.Equal, syntax.NotEqual:
		return e.equality(n.Left.Info().Type, left, leftPrec, right, rightPrec, n.Operator == syntax.NotEqual)
	case syntax.Less, syntax.LessEqual, syntax.Greater, syntax.GreaterEqual:
		if text, ok := e.ordComparison(n, left, right); ok {
			return text, precPostfix
		}
	case syntax.Plus, syntax.Minus, syntax.Star, syntax.Slash, syntax.Percent:
		// The result type does not pick the lowering: an implementation whose
		// result is int still has to be called, or Box{value:7} + 2 evaluates as
		// object + 2 (design.md#operator-protocols). The checker attaches no
		// dictionary only to primitive int/float operands, so an empty list is
		// the plain operator; any selected dictionary must be the primitive one.
		if dictionaryCalled(n) {
			return e.operatorDictionaryCall(n, left, right), precPostfix
		}
	case syntax.Concat:
		if _, isArray := types.ArrayElement(n.Info().Type); isArray {
			return "[..." + left + ", ..." + right + "]", precPostfix
		}
		if !types.Equal(n.Info().Type, types.String) {
			return e.operatorDictionaryCall(n, left, right), precPostfix
		}
	}
	if (n.Operator == syntax.Slash || n.Operator == syntax.Percent) && types.Equal(n.Info().Type, types.Int) {
		return intExpression(n.Operator, e.parenthesizeOperand(left, leftPrec, precMul, false), e.parenthesizeOperand(right, rightPrec, precMul, true)), precPostfix
	}
	op, prec, _ := jsBinaryOperator(n.Operator)
	if e.checkInt && types.Equal(n.Info().Type, types.Int) &&
		(n.Operator == syntax.Plus || n.Operator == syntax.Minus || n.Operator == syntax.Star) {
		e.intChecksUsed = true
		return "$checkInt(" + strconv.Quote(op) + ", " + left + ", " + right + ")", precPostfix
	}
	text := e.parenthesizeOperand(left, leftPrec, prec, false) + " " + op + " " + e.parenthesizeOperand(right, rightPrec, prec, true)
	if n.Operator == syntax.Star && types.Equal(n.Info().Type, types.Int) {
		// 0 * -n is -0 in JavaScript; the added zero makes it +0 (design.md#int-division).
		return "(" + text + " + 0)", precPostfix
	}
	return text, prec
}

// operatorDictionaryCall emits a call to the dictionary of the protocol an
// operator resolved through: Add.add, Sub.sub, Mul.mul, Div.div or Append.append.
func (e *emitter) operatorDictionaryCall(n *checker.Binary, left, right string) string {
	if len(n.Info().Dictionaries) == 0 {
		refuse("a checked %s operator has no selected dictionary", operatorMethod(n.Operator))
	}
	return e.dictionaryValue(n.Info().Dictionaries[0]) + "." + operatorMethod(n.Operator) + "(" + left + ", " + right + ")"
}

// operatorMethod names the protocol method an operator's dictionary exposes.
func operatorMethod(op syntax.Kind) string {
	switch op {
	case syntax.Plus:
		return "add"
	case syntax.Minus:
		return "sub"
	case syntax.Star:
		return "mul"
	case syntax.Slash:
		return "div"
	case syntax.Percent:
		return "rem"
	case syntax.Concat:
		return "append"
	}
	return ""
}

// ordComparison emits a comparison that resolved through Ord. Primitives keep
// the plain operator; every other type calls lt or le, swapping for gt and ge.
func (e *emitter) ordComparison(n *checker.Binary, left, right string) (string, bool) {
	// A selected dictionary is called unless it is the primitive int/float/string
	// Ord, which a direct comparison emits as the plain operator. A refined scalar
	// carries its own Ord dictionary, so the selected dictionary decides before
	// the operand's base does (design.md#ord).
	if len(n.Info().Dictionaries) > 0 {
		if _, ok := primitiveOperatorKey(n.Info().Dictionaries[0]); !ok {
			dict := e.dictionaryValue(n.Info().Dictionaries[0])
			method := "lt"
			first, second := left, right
			switch n.Operator {
			case syntax.LessEqual:
				method = "le"
			case syntax.Greater:
				first, second = right, left
			case syntax.GreaterEqual:
				method = "le"
				first, second = right, left
			}
			return dict + "." + method + "(" + first + ", " + second + ")", true
		}
		return "", false
	}
	// No dictionary selected: fall back to the plain operator for primitives.
	operand := ordOperandBase(n.Left.Info().Type)
	if types.Equal(operand, types.Int) || types.Equal(operand, types.Float) || types.Equal(operand, types.String) {
		return "", false
	}
	// Non-primitive without a dictionary is a checker bug.
	refuse("a checked Ord comparison has no selected dictionary")
	return "", false
}

// ordOperandBase reads through a refinement to the type Ord decided on: a refined
// int or string compares as its base (design.md#refined-types-are-nominal).
func ordOperandBase(t types.Type) types.Type {
	if refinement, ok := t.(types.Slotted); ok {
		return ordOperandBase(refinement.Rest())
	}
	return t
}

// equality picks === for the primitive scalars and DataEqual for the flat
// _tag data (the golden convention). negated is JavaScript's !== or a negated
// DataEqual: the two are not interchangeable, because `!a === b` binds as
// `(!a) === b`.
// equality renders == (or != when negated) over operands of type operand. === compares
// scalars by value; data needs DataEqual, since === compares it by identity.
// equality lowers == and != at one operand type. Scalars use the JavaScript
// operators, so each operand takes the parentheses its precedence needs.
// DataEqual takes its operands as arguments, so it needs none.
func (e *emitter) equality(operand types.Type, leftText string, leftPrec int, rightText string, rightPrec int, negated bool) (string, int) {
	if isScalarType(operand) {
		leftText = e.parenthesizeOperand(leftText, leftPrec, precCompare, false)
		rightText = e.parenthesizeOperand(rightText, rightPrec, precCompare, true)
		if negated {
			return leftText + " !== " + rightText, precCompare
		}
		return leftText + " === " + rightText, precCompare
	}
	call := e.use("DataEqual") + "(" + leftText + ", " + rightText + ")"
	if negated {
		return "!" + call, precUnary
	}
	return call, precPostfix
}

func isScalarType(t types.Type) bool {
	return types.Equal(t, types.Int) || types.Equal(t, types.Float) ||
		types.Equal(t, types.String) || types.Equal(t, types.Bool)
}

// JavaScript precedence levels of emitted text, lowest first. An operand is
// parenthesised when its level is below the level of the position it fills.
const (
	precConditional = iota // a ? b : c, and arrow functions
	precOr                 // ||
	precAnd                // &&
	precCompare            // === !== < <= > >=; Quill does not chain these
	precAdd                // + -
	precMul                // * /
	precUnary              // ! and prefix -, and a negative literal
	precPostfix            // member access, calls, indexing, and atoms
)

// parenthesizeOperand is the one place an operand gets parentheses. text is the
// operand as emitted, with prec the precedence of its outermost operator. The
// operand is wrapped when it binds looser than the position needs. At equal level
// it is wrapped on the right side. On the left it is wrapped only for a
// comparison: JavaScript groups the other left-nested operators as Quill does, and
// a comparison written bare reads as a chain.
func (e *emitter) parenthesizeOperand(text string, prec, enclosingPrec int, rightSide bool) string {
	if prec < enclosingPrec || (prec == enclosingPrec && (rightSide || prec == precCompare)) {
		return "(" + text + ")"
	}
	return text
}

// dictionaryCalled reports whether an arithmetic or ordering operator calls its
// selected dictionary instead of the JavaScript operator. Only the primitive
// dictionary keeps the operator.
func dictionaryCalled(n *checker.Binary) bool {
	if len(n.Info().Dictionaries) == 0 {
		return false
	}
	_, primitive := primitiveOperatorKey(n.Info().Dictionaries[0])
	return !primitive
}

// jsBinaryOperator maps a Quill operator to its JavaScript spelling and the
// precedence level of that spelling.
func jsBinaryOperator(op syntax.Kind) (string, int, bool) {
	switch op {
	case syntax.Star:
		return "*", precMul, true
	case syntax.Slash:
		return "/", precMul, true
	case syntax.Percent:
		return "%", precMul, true
	case syntax.Plus, syntax.Concat:
		return "+", precAdd, true
	case syntax.Minus:
		return "-", precAdd, true
	case syntax.Less:
		return "<", precCompare, true
	case syntax.LessEqual:
		return "<=", precCompare, true
	case syntax.Greater:
		return ">", precCompare, true
	case syntax.GreaterEqual:
		return ">=", precCompare, true
	case syntax.And:
		return "&&", precAnd, true
	case syntax.Or:
		return "||", precOr, true
	}
	return "", 0, false
}

// conditional writes a JavaScript conditional expression. The condition is an
// operand, so a conditional or an arrow function there is parenthesised; a branch
// takes any expression, since JavaScript parses it without parentheses.
func (e *emitter) conditional(condition string, conditionPrec int, then, otherwise string) (string, int) {
	return e.parenthesizeOperand(condition, conditionPrec, precConditional, true) + " ? " + then + " : " + otherwise, precConditional
}

// literal emits a literal. A negative numeral is a prefix minus, so it binds at the
// unary level and an operator that takes an operand of its own parenthesises it.
func (e *emitter) literal(n *checker.Literal) (string, int) {
	t := n.Info().Type
	switch {
	case n.Value == "" && types.Equal(t, types.Unit):
		return "null", precPostfix
	case types.Equal(t, types.String):
		return strconv.Quote(n.Value), precPostfix
	case types.Equal(t, types.Unit), n.Value == "":
		return "null", precPostfix
	case strings.HasPrefix(n.Value, "-"):
		return n.Value, precUnary
	default:
		return n.Value, precPostfix
	}
}

// array emits an array literal as a JavaScript array literal. An element that
// has to hoist a binding of its own is written inline, in source order, which is
// the order the language evaluates it in.
func (e *emitter) array(n *checker.Array, stmts *[]string) string {
	elements := make([]string, len(n.Elements))
	for i, element := range n.Elements {
		elements[i] = e.jsWith(element.Value, stmts)
		if element.Spread {
			elements[i] = "..." + elements[i]
		}
	}
	return "[" + strings.Join(elements, ", ") + "]"
}

// tuple emits a tuple value as a JavaScript array literal, the same shape an
// array takes but with a fixed two or three elements (design.md#tuples). A tuple has
// no spread, so each element is written in position order.
func (e *emitter) tuple(n *checker.Tuple, stmts *[]string) string {
	elements := make([]string, len(n.Elements))
	for i, element := range n.Elements {
		elements[i] = e.jsWith(element, stmts)
	}
	return "[" + strings.Join(elements, ", ") + "]"
}

// name emits a reference. Constructors of all-nullary types are strings; the
// prelude namespaces map to the emitter helpers; the value forms of the Effect
// constructors are plain functions returning runtime nodes.
func (e *emitter) name(n *checker.Name) (string, int) {
	if rewritten, ok := any(n).(*rewrittenName); ok {
		return rewritten.text, precPostfix
	}
	if n.ServiceRead != "" {
		e.w.at(n.Info().Span)
		return e.use("Service") + "(" + strconv.Quote(e.labelKey(n.ServiceRead)) + ")", precPostfix
	}
	switch n.Declaration {
	case checker.PreludeOptionDeclID:
		return e.useEmitter("option", "Option"), precPostfix
	case checker.CoreArrayDeclarationID:
		return e.useEmitter("array", "Array"), precPostfix
	case checker.CoreTrueDeclarationID, checker.CoreFalseDeclarationID:
		return n.Text, precPostfix
	}
	switch n.Intrinsic {
	case checker.OkIntrinsic:
		return "($v) => " + e.use("Succeed") + "($v)", precConditional
	case checker.ErrIntrinsic:
		e.w.at(n.Info().Span)
		return "($v) => " + e.use("Fail") + "($v)", precConditional
	case checker.SyncIntrinsic, checker.TrySyncIntrinsic, checker.PromiseIntrinsic, checker.TryPromiseIntrinsic:
		return "($t) => " + entryCall(e, n.Intrinsic, n, "$t"), precConditional
	}
	if e.locals[n.Text] {
		return e.applyNameDictionaries(e.localName(n.Text), n.Info().Dictionaries, n.Info().Type)
	}
	if n.Representation != types.NotData && !isFunc(n.Info().Type) {
		return constructorValue(n.Text, n.Representation), precPostfix
	}
	if binding, isForeign := e.foreignMember(n.Text); isForeign {
		return e.foreignUse(n, binding, nil, nil)
	}
	if e.stacksafe[n.Text] {
		refuse("stacksafe: marked function %s is used as a value; its plain-arity entry for unmarked callers is not built yet (design.md#stacksafe-exports)", n.Text)
	}
	return e.applyNameDictionaries(e.referenceName(n), n.Info().Dictionaries, n.Info().Type)
}

func (e *emitter) referenceName(n *checker.Name) string {
	if isModuleLayer(n.Declaration) {
		if n.Declaration.Module == e.modulePath {
			return "$layer"
		}
		return e.moduleLayerLocal(n.Declaration.Module)
	}
	if _, imported := e.valueReferences[n.Declaration]; imported {
		e.valueReferences[n.Declaration] = true
	}
	return n.Text
}

func (e *emitter) applyNameDictionaries(name string, sources []checker.DictionaryArgument, typ types.Type) (string, int) {
	if len(sources) == 0 {
		return name, precPostfix
	}
	arguments := make([]string, len(sources))
	for i, source := range sources {
		arguments[i] = e.dictionaryValue(source)
	}
	params := make([]string, arrowArity(typ))
	for i := range params {
		params[i] = e.fresh("arg")
	}
	forwarded := append(arguments, params...)
	return "(" + strings.Join(params, ", ") + ") => " + name + "(" + strings.Join(forwarded, ", ") + ")", precConditional
}

// --- Effect expressions -----------------------------------------------------

// eff emits an Effect-typed expression as a JavaScript expression whose value
// is the Effect description. Pure subexpressions emit as plain JS; sequencing
// uses generator Effects for do blocks.
func (e *emitter) eff(x checker.Expr) string {
	return e.effWith(x, nil)
}

func (e *emitter) effWith(x checker.Expr, stmts *[]string) string {
	text, _ := e.effLowered(x, stmts)
	return text
}

// effLowered emits an Effect-typed expression and reports the precedence of the
// text it wrote. Calls and IIFEs bind tightest; a conditional and an arrow do not.
func (e *emitter) effLowered(x checker.Expr, stmts *[]string) (string, int) {
	e.w.at(x.Info().Span)
	switch n := x.(type) {
	case *checker.Name:
		return e.name(n)
	case *checker.Lambda:
		return e.lambda(n), precConditional
	case *checker.Call:
		return e.effCall(n, stmts)
	case *checker.Select:
		if n.ServiceLabel != "" {
			return e.serviceValue(n)
		}
		receiver, receiverPrec := e.jsLowered(n.Value, stmts)
		return e.parenthesizeOperand(receiver, receiverPrec, precPostfix, false) + "." + n.Field, precPostfix
	case *checker.Match:
		return e.effMatch(n, stmts)
	case *checker.Do:
		return e.doBlock(n, stmts)
	case *checker.Let:
		return e.effLet(n, stmts)
	case *checker.If:
		condition, conditionPrec := e.jsLowered(n.Condition, stmts)
		then := e.effWith(n.Then, nil)
		otherwise := e.effWith(n.Else, nil)
		return e.conditional(condition, conditionPrec, then, otherwise)
	case *checker.Provide:
		return e.provide(n), precPostfix
	default:
		// An Effect-typed value of a pure shape (a constructor literal, a
		// record): plain data, emitted as such.
		return e.pureLowered(x, stmts)
	}
}

// effCall emits a call whose type is Effect. The call itself is plain JS: the
// callee returns the Effect value.
func (e *emitter) effCall(n *checker.Call, stmts *[]string) (string, int) {
	head, args := n.Function, n.Arguments
	if name, ok := head.(*checker.Name); ok {
		if text, ok := e.intrinsicCall(name.Intrinsic, n, args, stmts, n.Info().Type); ok {
			return text, precPostfix
		}
	}
	if selected, ok := head.(*checker.Select); ok && selected.ServiceLabel != "" {
		return e.serviceCall(selected, args, stmts), precPostfix
	}
	// A call to a Quill function whose result type is Effect: plain JS call.
	return e.call(n, stmts)
}

// effLet emits a let whose body is an Effect. A binding hoists to a const of the
// enclosing body exactly as in pure code, Effect-typed values included, because
// an Effect value is a plain value (design.md#plain-js-for-pure-code). Every binding lifts under a temp
// name, as in jsLet.
func (e *emitter) effLet(n *checker.Let, stmts *[]string) (string, int) {
	if stmts == nil {
		return e.letIIFE(n, e.effValue, e.eff), precPostfix
	}
	body, names := e.hoistLet(n, stmts, e.effValue)
	var out string
	var prec int
	e.withLocals(names, func() {
		out, prec = e.effLowered(body, stmts)
	})
	return out, prec
}

// effValue emits a binding's right-hand side, which may itself be an Effect
// value (a description stored, not run).
func (e *emitter) effValue(x checker.Expr) string {
	if isEffectType(x.Info().Type) {
		return e.eff(x)
	}
	return e.js(x)
}

// effMatch emits a match whose type is Effect. An Effect scrutinee is caught
// by tag; a pure scrutinee is a switch or ternary whose arms are Effects.
func (e *emitter) effMatch(n *checker.Match, stmts *[]string) (string, int) {
	if isEffectType(n.Value.Info().Type) {
		return e.effectMatch(n), precPostfix
	}
	return e.matchExpr(n, stmts, true)
}

// isIrrefutableMatch reports a match whose only arm matches every value: a catch-all
// or a binding, with no guard. The checker rejects an arm after an irrefutable one,
// so such a match is that arm.
func isIrrefutableMatch(n *checker.Match) bool {
	if len(n.Arms) != 1 || n.Arms[0].Guard != nil {
		return false
	}
	kind := n.Arms[0].Pattern.Kind
	return kind == syntax.WildcardPattern || kind == syntax.VariablePattern
}

// irrefutableStmts binds the scrutinee once and emits the arm's body in place. A
// binding names the scrutinee; a catch-all binds nothing.
func (e *emitter) irrefutableStmts(n *checker.Match, loop *tailContext) ([]string, bool) {
	arm := n.Arms[0]
	var out []string
	scrutinee := e.jsWith(n.Value, &out)
	target := e.temp("v")
	out = append(out, "const "+target+" = "+scrutinee+";")
	var inner []string
	var converted bool
	e.withPatternLocals(arm.Pattern.BoundNames(), func() {
		if arm.Pattern.Kind == syntax.VariablePattern {
			out = append(out, "const "+arm.Pattern.Binding.Name+" = "+target+";")
		}
		inner, converted = e.stmts(arm.Body, loop)
	})
	return append(out, inner...), converted
}

// effectMatch lowers an Effect match to one handler over the scrutinee. A match
// that ends in a catch-all takes every typed failure, so it is a Catch. Any other
// match is a CatchTag that lists every tag its arms name: the runtime raises any
// other failure again untouched, and the handler's last arm needs no tag test. The
// handler tests the failure's tag against each arm in source order. An arm body
// runs outside the handler, so a failure an arm raises leaves the match instead of
// reaching a sibling arm.
func (e *emitter) effectMatch(n *checker.Match) string {
	scrutinee := e.eff(n.Value)
	var handler strings.Builder
	last := len(n.Arms) - 1
	for i, arm := range n.Arms {
		handler.WriteString(e.effectArm(arm, i == last) + " ")
	}
	if endsWithCatchAll(n.Arms) {
		return e.marked(e.use("Catch"), n) + "(" + scrutinee + ", ($err) => { " + handler.String() + "})"
	}
	var tags []string
	for _, arm := range n.Arms {
		for _, name := range armTags(arm.Pattern) {
			tags = append(tags, strconv.Quote(name))
		}
	}
	return e.marked(e.use("CatchTag"), n) + "(" + scrutinee + ", [" + strings.Join(tags, ", ") + "], ($err) => { " + handler.String() + "})"
}

// armTags names the tags a tag arm or an or-pattern takes, in source order.
func armTags(pattern syntax.Pattern) []string {
	if pattern.Kind == syntax.OrPattern {
		names := make([]string, len(pattern.Alternatives))
		for i, alternative := range pattern.Alternatives {
			names[i] = alternative.Name
		}
		return names
	}
	return []string{pattern.Name}
}

// effectArm writes one arm as a block of the handler. A tag arm and an or-pattern
// test the failure's tag first; a catch-all arm has no test, so it ends the handler.
// The last arm reaches only failures no earlier arm took, and its handler receives
// only tags the match lists, so it needs no test either.
func (e *emitter) effectArm(arm checker.Arm, last bool) string {
	pattern := arm.Pattern
	var test, binds string
	switch pattern.Kind {
	case syntax.ConstructorPattern:
		test = "$err._tag === " + strconv.Quote(pattern.Name)
		binds = patternBindingsOf(arm, "$err")
	case syntax.OrPattern:
		tests := make([]string, len(pattern.Alternatives))
		for i, alternative := range pattern.Alternatives {
			tests[i] = "$err._tag === " + strconv.Quote(alternative.Name)
		}
		test = strings.Join(tests, " || ")
		binds = orPatternBindings(pattern, "$err")
	case syntax.VariablePattern:
		binds = "const " + pattern.Binding.Name + " = $err; "
	}
	var block string
	e.withLocals(pattern.BoundNames(), func() {
		block = "{ " + binds + "return " + e.eff(arm.Body) + "; }"
	})
	if test == "" || last {
		return block
	}
	return "if (" + test + ") " + block
}

// endsWithCatchAll reports whether the last arm takes every failure left. The
// checker rejects an arm after a catch-all, so the last arm is the one to test.
func endsWithCatchAll(arms []checker.Arm) bool {
	if len(arms) == 0 {
		return false
	}
	kind := arms[len(arms)-1].Pattern.Kind
	return kind == syntax.WildcardPattern || kind == syntax.VariablePattern
}

// orPatternBindings binds the names an or-pattern binds. The alternatives bind the
// same names but may read them from differently named fields, so each name reads
// from the alternative that matched. The last alternative needs no test: the arm's
// tag test has already ruled out every other tag.
func orPatternBindings(pattern syntax.Pattern, src string) string {
	var b strings.Builder
	alternatives := pattern.Alternatives
	for _, field := range alternatives[0].Fields {
		name := field.Binding.Name
		readings := make([]string, len(alternatives))
		for i, alternative := range alternatives {
			readings[i] = fieldReading(alternative, name, src)
		}
		value := readings[len(readings)-1]
		if !allEqual(readings) {
			var chain strings.Builder
			for i, alternative := range alternatives[:len(alternatives)-1] {
				chain.WriteString(src + "._tag === " + strconv.Quote(alternative.Name) + " ? " + readings[i] + " : ")
			}
			chain.WriteString(value)
			value = chain.String()
		}
		fmt.Fprintf(&b, "const %s = %s; ", name, value)
	}
	return b.String()
}

// fieldReading reads the field of alternative that binds name.
func fieldReading(alternative syntax.Pattern, name, src string) string {
	for _, field := range alternative.Fields {
		if field.Binding.Name == name {
			return src + "." + field.Name
		}
	}
	refuse("or-pattern alternative %s does not bind %s; the checker should have rejected it", alternative.Name, name)
	return ""
}

func allEqual(values []string) bool {
	for _, value := range values[1:] {
		if value != values[0] {
			return false
		}
	}
	return true
}

func patternBindingsOf(arm checker.Arm, src string) string {
	var b strings.Builder
	for _, f := range arm.Pattern.Fields {
		fmt.Fprintf(&b, "const %s = %s.%s; ", f.Binding.Name, src, f.Name)
	}
	return b.String()
}

func (e *emitter) doBlock(n *checker.Do, stmts *[]string) (string, int) {
	monad := len(n.Info().Predicates) > 0
	effect := !monad && isEffectType(n.Info().Type)
	if lead := leadingLets(n, effect); (monad || effect) && lead > 0 {
		return e.blockLets(n, lead, stmts)
	}
	if monad {
		defer e.plainFrame()()
		return e.monadBlock(n)
	}
	if !effect {
		return e.pureBlock(n.Steps), precPostfix
	}
	defer e.plainFrame()()
	if len(n.Steps) == 0 {
		return e.use("Succeed") + "(null)", precPostfix
	}
	return e.doSteps(n.Steps), precPostfix
}

// blockLets lowers a block whose first lead steps come before its first bind.
// A block means flatMap and of (design.md#monad-blocks), so those steps are lets
// around the rest of the block: they run when the block is evaluated, not at each
// run of the Effect or monadic value it builds. They lower as a let does, and the
// rest of the block, which starts at a bind, lowers as a block.
func (e *emitter) blockLets(n *checker.Do, lead int, stmts *[]string) (string, int) {
	bindings := make([]checker.LetBinding, lead)
	for i, step := range n.Steps[:lead] {
		bindings[i] = checker.LetBinding{Name: step.Name, Value: step.Value}
	}
	let := &checker.Let{
		ExprInfo: checker.ExprInfo{Span: n.Info().Span, Type: n.Info().Type},
		Bindings: bindings,
		Body:     &checker.Do{ExprInfo: n.ExprInfo, Steps: n.Steps[lead:]},
	}
	if isEffectType(n.Info().Type) {
		return e.effLet(let, stmts)
	}
	return e.jsLet(let, stmts)
}

// leadingLets counts a block's steps before its first bind: its lets, and its
// pure statements. A nameless step binds only in an Effect block whose step is
// an Effect; a generic block runs a nameless step as a statement. The last step
// is the block's result, so it is never counted.
func leadingLets(n *checker.Do, effect bool) int {
	for i := 0; i < len(n.Steps)-1; i++ {
		step := n.Steps[i]
		binds := step.Kind == syntax.EffectStep ||
			(step.Kind == syntax.DiscardStep && effect && isEffectType(step.Value.Info().Type))
		if binds {
			return i
		}
	}
	return max(len(n.Steps)-1, 0)
}

// monadBlock lowers a checked generic block through its resolved Monad dictionary.
// Pure steps run inside flatMap callbacks so a deferred monad does not evaluate
// later block work before its earlier action completes.
func (e *emitter) monadBlock(n *checker.Do) (string, int) {
	dictionary := ""
	for index, predicate := range n.Info().Predicates {
		if predicate.Protocol != "Monad" {
			continue
		}
		if index >= len(n.Info().Dictionaries) {
			refuse("a checked Monad block has no resolved dictionary")
		}
		dictionary = e.dictionaryValue(n.Info().Dictionaries[index])
		break
	}
	if dictionary == "" {
		refuse("a checked Monad block has no Monad predicate")
	}
	if len(n.Steps) == 0 {
		return dictionary + ".of(null)", precPostfix
	}

	// Every step but the last is a flatMap call. The last step's text is the
	// block's value, so it keeps its own precedence: an Effect step is written as
	// it is, which may be a conditional.
	var lower func(int) (string, int)
	lower = func(index int) (string, int) {
		step := n.Steps[index]
		if index == len(n.Steps)-1 {
			value, prec := e.jsLowered(step.Value, nil)
			if step.Kind == syntax.EffectStep {
				return value, prec
			}
			return dictionary + ".of(" + value + ")", precPostfix
		}

		ignored := e.fresh("ignored")
		switch step.Kind {
		case syntax.ValueStep:
			value, _ := e.jsLowered(step.Value, nil)
			var local, next string
			e.withStepLocal(step.Name, func(name string) { local = name; next, _ = lower(index + 1) })
			return dictionary + ".flatMap((" + ignored + ") => { const " + local + " = " + value + "; return " + next + "; }, " + dictionary + ".of(null))", precPostfix
		case syntax.EffectStep:
			action, _ := e.jsLowered(step.Value, nil)
			if step.Name == "" {
				next, _ := lower(index + 1)
				return dictionary + ".flatMap((" + ignored + ") => " + next + ", " + action + ")", precPostfix
			}
			value := e.fresh("value")
			var local, next string
			e.withStepLocal(step.Name, func(name string) { local = name; next, _ = lower(index + 1) })
			return dictionary + ".flatMap((" + value + ") => { const " + local + " = " + value + "; return " + next + "; }, " + action + ")", precPostfix
		case syntax.DiscardStep:
			value, _ := e.jsLowered(step.Value, nil)
			next, _ := lower(index + 1)
			return dictionary + ".flatMap((" + ignored + ") => { " + value + "; return " + next + "; }, " + dictionary + ".of(null))", precPostfix
		default:
			refuse("a checked Monad block has unknown step kind %d", step.Kind)
			return "", precPostfix
		}
	}
	return lower(0)
}

func (e *emitter) doSteps(steps []checker.Step) string {
	var b strings.Builder
	b.WriteString(e.useEmitter("gen", "gen") + "(function* () {\n")
	e.writeSteps(&b, steps)
	b.WriteString("})")
	return b.String()
}

// writeSteps writes one statement per step. The last step is returned, not
// yielded: the runtime pops the generator before running it, so a block whose
// last step recurses runs in constant memory. A step's name is a local for the
// steps after it, never for its own value.
func (e *emitter) writeSteps(b *strings.Builder, steps []checker.Step) {
	step := steps[0]
	var body []string
	var value string
	if step.Kind == syntax.ValueStep {
		value = e.jsWith(step.Value, &body)
	} else {
		value = e.stepValueWith(step.Value, &body)
	}
	for _, stmt := range body {
		b.WriteString(indent(stmt, "  "))
	}
	switch {
	case len(steps) == 1:
		b.WriteString(indent("return "+value+";", "  "))
	case step.Name == "" && (step.Kind == syntax.EffectStep || isEffectType(step.Value.Info().Type)):
		b.WriteString(indent("yield* "+value+";", "  "))
		e.writeSteps(b, steps[1:])
	case step.Name == "":
		b.WriteString(indent(value+";", "  "))
		e.writeSteps(b, steps[1:])
	default:
		e.withStepLocal(step.Name, func(local string) {
			if step.Kind == syntax.ValueStep {
				b.WriteString(indent("const "+local+" = "+value+";", "  "))
			} else {
				b.WriteString(indent("const "+local+" = yield* "+value+";", "  "))
			}
			e.writeSteps(b, steps[1:])
		})
	}
}

func (e *emitter) pureBlock(steps []checker.Step) string {
	var b strings.Builder
	b.WriteString("(() => {\n")
	e.writePureSteps(&b, steps)
	b.WriteString("})()")
	return b.String()
}

func (e *emitter) writePureSteps(b *strings.Builder, steps []checker.Step) {
	step := steps[0]
	var body []string
	value := e.jsWith(step.Value, &body)
	for _, stmt := range body {
		b.WriteString(indent(stmt, "  "))
	}
	if len(steps) == 1 {
		b.WriteString(indent("return "+value+";", "  "))
		return
	}
	if step.Kind == syntax.ValueStep && step.Name != "" {
		e.withStepLocal(step.Name, func(local string) {
			b.WriteString(indent("const "+local+" = "+value+";", "  "))
			e.writePureSteps(b, steps[1:])
		})
		return
	}
	b.WriteString(indent(value+";", "  "))
	e.writePureSteps(b, steps[1:])
}

// stepValueWith lifts a pure do step because the runtime expects an Effect.
func (e *emitter) stepValueWith(x checker.Expr, stmts *[]string) string {
	if isEffectType(x.Info().Type) {
		return e.effWith(x, stmts)
	}
	return e.use("Succeed") + "(" + e.jsWith(x, stmts) + ")"
}

func (e *emitter) provide(n *checker.Provide) string {
	defer e.plainFrame()()
	var body string
	body = e.eff(n.Body)
	var wired strings.Builder
	wired.WriteString(e.use("Scoped") + "(")
	wired.WriteString(e.use("FlatMap") + "(")
	// The layers expression is a record of layer values; when it is not itself
	// an Effect (the usual case) it is a value, so the runtime step lifts it.
	if isEffectType(n.LayersExpr.Info().Type) {
		wired.WriteString(e.eff(n.LayersExpr))
	} else {
		wired.WriteString(e.use("Succeed") + "(" + e.js(n.LayersExpr) + ")")
	}
	wired.WriteString(", ($layers) => ")
	// Two keys may give one layer value, which the run builds once through a memo
	// (design.md#provide-a-module). A provide of one layer has nothing to share.
	layer := func(layer checker.Layer, _ int) { e.str("$layers" + e.fieldAccess(layer.Name)) }
	closing := "))"
	if len(n.Layers) > 1 {
		wired.WriteString(e.use("FlatMap") + "(" + e.use("LayerMemo") + "(), ($memo) => ")
		layer = func(layer checker.Layer, _ int) {
			e.str(e.use("Built") + "($memo, $layers" + e.fieldAccess(layer.Name) + ")")
		}
		closing = ")))"
	}
	// Reuse the statement-based wiring through a scratch writer.
	saved := e.w
	e.w = newWriter(nil)
	e.wireLayers(n.Layers, 0, layer, func() { e.str(body) })
	wired.WriteString(e.w.text.String())
	e.w = saved
	wired.WriteString(closing)
	return wired.String()
}

// declaration is the span of the Quill declaration a binding came from. The
// checker keeps none, so the origin supplies it; a binding without one falls
// back to its value's span.
func (e *emitter) declaration(bind checker.Binding) syntax.Span {
	if e.w.origin != nil {
		sourceName := bind.Name
		for source, local := range e.renamedTop {
			if local == bind.Name {
				sourceName = source
				break
			}
		}
		if span, ok := e.w.origin.declarations[sourceName]; ok {
			return span
		}
	}
	if bind.Value != nil {
		return bind.Value.Info().Span
	}
	return syntax.Span{}
}

func isFunc(t types.Type) bool {
	_, ok := t.(types.Func)
	return ok
}

func isEffectType(t types.Type) bool {
	_, _, _, ok := types.EffectParts(t)
	return ok
}

func (e *emitter) refuseUnsupportedMatch(match *checker.Match) {
	var unsupported func(syntax.Pattern, bool) string
	unsupported = func(pattern syntax.Pattern, root bool) string {
		switch pattern.Kind {
		case syntax.LiteralPattern:
			return "literal match patterns"
		case syntax.WildcardPattern:
			if root {
				return "wildcard match patterns"
			}
		case syntax.OrPattern:
			return "or-patterns"
		case syntax.VariablePattern:
			if root {
				return "binding match patterns"
			}
		case syntax.ConstructorPattern:
			for _, field := range pattern.Fields {
				if field.Pattern != nil {
					return "nested constructor field patterns"
				}
			}
		case syntax.ArrayPattern:
			for _, element := range pattern.Elements {
				if element.Kind == syntax.WildcardPattern || element.Kind == syntax.VariablePattern || element.Kind == syntax.RestPattern {
					continue
				}
				if reason := unsupported(element, false); reason != "" {
					return reason
				}
			}
		case syntax.TuplePattern:
			for _, element := range pattern.Elements {
				if reason := unsupported(element, false); reason != "" {
					return reason
				}
			}
		}
		return ""
	}
	for _, arm := range match.Arms {
		if arm.Guard != nil {
			e.refuseMatchAt(arm.Pattern.Span, "guarded match arms")
		}
		if reason := unsupported(arm.Pattern, true); reason != "" {
			e.refuseMatchAt(arm.Pattern.Span, "%s", reason)
		}
	}
}

func (e *emitter) refuseMatchAt(span syntax.Span, format string, args ...any) {
	panic(Unlowerable{Reason: "the JavaScript emitter cannot compile " + fmt.Sprintf(format, args...) + " in this match yet", File: e.moduleName, Span: span})
}

func isBoolMatch(arms []checker.Arm) bool {
	if len(arms) == 0 {
		return false
	}
	for _, arm := range arms {
		if arm.Pattern.Name != "true" && arm.Pattern.Name != "false" {
			return false
		}
	}
	return true
}

func hasGuardedArm(arms []checker.Arm) bool {
	for _, arm := range arms {
		if arm.Guard != nil {
			return true
		}
	}
	return false
}

func recordField(fields []checker.RecordField, label string) checker.RecordField {
	for _, field := range fields {
		if field.Label == label {
			return field
		}
	}
	panic("checked record field missing")
}

func recordShape(t types.Type) ([]string, bool) {
	t = t.(types.RecordType).Row()
	var labels []string
	for {
		row, ok := t.(types.RowExtend)
		if !ok {
			_, open := t.(types.RowVar)
			sort.Strings(labels)
			return labels, open
		}
		labels = append(labels, row.Label)
		t = row.Tail()
	}
}

func serviceCallType(declared types.Type) types.Type {
	if function, ok := declared.(types.Func); ok {
		return types.Function(function.Parameters(), serviceCallType(function.Result()))
	}
	_, _, value, ok := types.EffectParts(declared)
	if !ok {
		return declared
	}
	return value
}

func funcDomains(t types.Type) []types.Type {
	function, ok := t.(types.Func)
	if !ok {
		return nil
	}
	return function.Parameters()
}

func arrowArity(t types.Type) int {
	return len(funcDomains(t))
}

// testEffect writes the Effect of test i. A rejects form has no Value: its effect is
// the verdict the checker decided. Any other test builds its Effect when the runner
// starts it, so a throw from a pure expression becomes a runtime defect instead of
// escaping while Node imports the module.
func (e *emitter) testEffect(i int, test checker.Test) {
	if test.Value == nil {
		e.str(e.verdict(test.Failure))
		return
	}
	e.w.at(test.Value.Info().Span)
	testEffect := "$testEffect" + strconv.Itoa(i)
	e.f("%s(%s(() => %s(", e.use("FlatMap"), e.use("Sync"), e.use("Ok"))
	e.str(e.eff(test.Value))
	e.f(")), (%s) => %s)", testEffect, testEffect)
}

// testText is the Effect of test as text (testEffect).
func (e *emitter) testText(i int, test checker.Test) string {
	saved := e.w
	e.w = newWriter(nil)
	e.testEffect(i, test)
	body := e.w.text.String()
	e.w = saved
	return body
}

// emitBuild writes the module's build as `$build(pick)`: an Effect that runs every
// build step, makes the values that read them, and then gives main (pick 0), the
// module's default layer (pick 1) or an entry the build makes. Each run of it is a
// fresh build in a fresh Scope for main; the layer takes the Scope of its builder, so
// each builder of the module's label, a test among them, builds it once, and a
// release a step registers runs when its builder ends (design.md#build-steps,
// design.md#memoized-defaults).
func (e *emitter) emitBuild(program *checker.Program, built []checker.Binding) {
	if len(e.built) == 0 {
		return
	}
	steps := map[string]bool{}
	for _, step := range program.BuildSteps {
		steps[step.Name] = true
	}
	e.str("\nconst $build = ($pick) => " + e.useEmitter("gen", "gen") + "(function* () {\n")
	picks := []string{}
	for _, bind := range built {
		if bind.Name == "main" {
			e.str(e.bindingText(bind))
			continue
		}
		if !steps[bind.Name] {
			e.str(e.bindingText(bind))
			continue
		}
		var stmts []string
		e.w.at(bind.Value.Info().Span)
		value := e.effWith(bind.Value, &stmts)
		e.writeStatements(stmts)
		e.str("const " + bind.Name + " = yield* " + value + ";\n")
	}
	// A main that supplies its own label reads the members record this build gives as
	// its layer, so the build binds that record once.
	layer := e.layerValue(program)
	mainOwn := program.Main != nil && program.Entries[0].SuppliesOwnLabel
	if mainOwn {
		e.str("const $layerIn = " + layer + ";\n")
		layer = "$layerIn"
	}
	if mainOwn {
		e.str("const $mainOwn = " + e.ownSupplied(layer, "main") + ";\n")
		picks = append(picks, "$mainOwn")
	} else if program.Main != nil {
		picks = append(picks, "main")
	} else {
		picks = append(picks, "null")
	}
	picks = append(picks, layer)
	// A value the build makes is never over the label (composeBuild), so it needs no
	// own label.
	for _, entry := range program.Entries {
		local := entry.Name
		if renamed, ok := e.renamedTop[local]; ok {
			local = renamed
		}
		if local != "main" && e.built[local] {
			e.entryPicks[local] = len(picks)
			picks = append(picks, local)
		}
	}
	e.str("return [" + strings.Join(picks, ", ") + "][$pick];\n});\n")
	if program.Main != nil {
		e.str("export const main = " + e.use("Scoped") + "($build(0));\n")
	}
	if len(program.LayerMembers) > 0 {
		e.str("export const $layer = $build(1);\n")
	}
}
