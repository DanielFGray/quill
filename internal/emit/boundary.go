package emit

import (
	"math"
	"strconv"
	"strings"

	"quill/internal/checker"
	"quill/internal/types"
)

// The boundary walk is the one function that knows how a value of a type crosses between
// Quill and the host (design.md#guarantee condition 1). It reads a declared type and builds a
// JavaScript function that returns its argument after testing every int the host could have
// made, and after wrapping every function value so that the arguments the host passes to it are
// tested when it is called. Each site below uses it with its own direction:
//
//   - a foreign member's result, and a host service's results, arrive from the host;
//   - the function values a Quill call hands to a foreign member leave for the host, so the
//     walk wraps the parameters the host will fill;
//   - an exported function leaves for a JavaScript caller, and its parameters are filled there.
//
// A function value swaps the direction of its parameters, because the party that supplies a
// function receives its arguments from the other side.

// need says what a value of one type needs at the boundary in one direction.
type need int

const (
	// needNone: the value crosses unchanged and the walk emits no guard.
	needNone need = iota
	// needTest: the guard tests the value's ints in place and returns the value itself.
	needTest
	// needRebuild: a function value inside must be wrapped, so the guard returns a new value.
	// The new value is a copy only along the path to that function.
	needRebuild
)

// needMemo holds the classification of each type already visited. A recursive data type
// reaches itself through its fields; active holds the types being classified, and a type met
// again counts as needNone, which is the least fixed point. A result that depended on a type
// still being classified is not remembered, because that type's own answer may be larger.
type needMemo struct {
	known  map[string]need
	active map[string]int
	lowest int
}

// guardSubject says what the walk tests for one binding, member or service method.
type guardSubject struct {
	// name is the binding or member the messages name.
	name string
	// facts tests the pure result facts an `assume` declares (design.md#assume).
	facts bool
	// lemma says the binding is a lemma, whose fact is its claim (design.md#lemmas item 6).
	lemma bool
	// ints tests the int contract of each int the host supplies.
	ints bool
	// incoming says the value being walked came from the host. Only an incoming int is tested:
	// every Quill operation keeps the contract.
	incoming bool
	// here and argument are the phrases a message uses for an int found at this position and
	// for an int found in the parameters of a function value.
	here, argument string
	// lead counts the leading parameters of the outermost function that its type does not
	// list (a constrained function's dictionaries). The wrapper forwards them untouched.
	lead int
}

// parameter is the subject for the parameters of a function value: the other side fills them.
func (who guardSubject) parameter() guardSubject {
	who.incoming, who.facts, who.here, who.lead = !who.incoming, false, who.argument, 0
	return who
}

// boundaryGuard builds the guard for one type: a JavaScript function of one argument that tests
// the value and returns it (needTest) or returns a value with its function values wrapped
// (needRebuild). It reports false when the type needs nothing. names maps the parameter names
// of the enclosing function types to the JavaScript that holds their arguments.
func (e *emitter) boundaryGuard(who guardSubject, t types.Type, names guardScope) (string, bool) {
	if !who.facts && !who.ints {
		return "", false
	}
	if who.lead > 0 {
		if _, isFunction := t.(types.Func); !isFunction {
			return "", false
		}
	}
	n := e.need(who, t)
	if n == needNone {
		e.refuseUntestedFact(who, t)
		return "", false
	}
	value := e.temp("v")
	switch t := t.(type) {
	case types.Primitive:
		return "(" + value + ") => { " + intViolation(who.here, value) + " return " + value + "; }", true
	case types.Slotted:
		if named, refinedBase, ok := types.NamedOuter(t); ok {
			guard, guarded := e.boundaryGuard(who, refinedBase, names)
			test, tested := e.namedViolation(who, named, value)
			if !tested {
				return guard, guarded
			}
			tester := "(" + value + ") => { " + test + " return " + value + "; }"
			if guarded {
				return "(" + value + ") => (" + guard + ")((" + tester + ")(" + value + "))", true
			}
			return tester, true
		}
		inline, inlineBase, _ := types.WhereOuter(t)
		return e.inlineGuard(who, inline, inlineBase, value, names)
	case types.Func:
		return e.functionGuard(who, t, value, names)
	case types.RecordType:
		return e.recordGuard(who, t, n, value, names)
	case types.Apply:
		return e.applicationGuard(who, t, n, value, names)
	}
	return "", false
}

// need classifies a value of type t. It is the one place that lists the shapes the walk
// follows; the guard builder switches on its answer.
func (e *emitter) need(who guardSubject, t types.Type) need {
	key := strings.Join([]string{types.Print(t), strconv.FormatBool(who.incoming), strconv.FormatBool(who.facts), strconv.FormatBool(who.ints)}, "\x00")
	memo := &e.needs
	if memo.known == nil {
		memo.known, memo.active, memo.lowest = map[string]need{}, map[string]int{}, math.MaxInt
	}
	if n, known := memo.known[key]; known {
		return n
	}
	if depth, active := memo.active[key]; active {
		memo.lowest = min(memo.lowest, depth)
		return needNone
	}
	depth := len(memo.active)
	memo.active[key] = depth
	outer := memo.lowest
	memo.lowest = math.MaxInt
	n := e.classify(who, t)
	delete(memo.active, key)
	if memo.lowest >= depth {
		memo.known[key] = n
		memo.lowest = outer
	} else {
		memo.lowest = min(memo.lowest, outer)
	}
	return n
}

func (e *emitter) classify(who guardSubject, t types.Type) need {
	switch t := t.(type) {
	case types.Primitive:
		if who.ints && who.incoming && types.Equal(t, types.Int) {
			return needTest
		}
	case types.Slotted:
		if named, refinedBase, ok := types.NamedOuter(t); ok {
			if _, tested := e.namedViolation(who, named, "v"); tested {
				return max(needTest, e.need(who, refinedBase))
			}
			return e.need(who, refinedBase)
		}
		_, inlineBase, _ := types.WhereOuter(t)
		if who.ints && who.incoming && types.Equal(inlineBase, types.Int) || who.facts && e.hasTestableFact(t) {
			return needTest
		}
	case types.Func:
		for _, parameter := range t.Parameters() {
			if e.need(who.parameter(), parameter) != needNone {
				return needRebuild
			}
		}
		if e.need(who, t.Result()) != needNone {
			return needRebuild
		}
	case types.RecordType:
		return e.joinNeeds(who, recordFieldTypes(t))
	case types.Apply:
		return e.applicationNeed(who, t)
	}
	return needNone
}

func (e *emitter) applicationNeed(who guardSubject, t types.Apply) need {
	if element, isArray := types.ArrayElement(t); isArray {
		return e.componentNeed(who, element)
	}
	if _, _, success, isWork := types.RowParts(t); isWork {
		return e.lifted(e.need(who, success))
	}
	// A shape beyond the array, the Effect and the Layer carries no fact test, so a type
	// that states a fact there stays refused.
	if !who.ints || who.facts && e.hasTestableFact(t) {
		return needNone
	}
	if checker.IsPromise(t) {
		return e.lifted(e.need(who, t.Args[0]))
	}
	if element, isOption := types.OptionElement(t); isOption {
		return e.componentNeed(who, element)
	}
	if elements, isTuple := types.TupleElements(t); isTuple {
		return e.joinNeeds(who, elements)
	}
	derivation, known := e.data(t)
	if !known || derivation.Representation == types.StringLiteral {
		return needNone
	}
	return e.joinNeeds(who, dataFieldTypes(derivation))
}

// lifted is the need of an Effect, a Layer or a Promise whose value has the need n: the guard maps over
// the container, which is a new value whenever the value inside needs anything.
func (e *emitter) lifted(n need) need {
	if n == needNone {
		return needNone
	}
	return needRebuild
}

// componentNeed is the need of a value held inside an array, record, tuple, Option or data value.
// A container the host made is never rebuilt: it may have a brand, prototype getters or methods
// that read their receiver, and a copy or a proxy would lose them. So a component that needs a
// rebuild (a function value to wrap) stays untested there. That is a limit of -check-int.
// A container Quill made is plain data, and a copy of it is safe.
func (e *emitter) componentNeed(who guardSubject, component types.Type) need {
	n := e.need(who, component)
	if who.incoming && n == needRebuild {
		return needNone
	}
	return n
}

// joinNeeds is the greatest need among the components of one value.
func (e *emitter) joinNeeds(who guardSubject, components []types.Type) need {
	joined := needNone
	for _, component := range components {
		joined = max(joined, e.componentNeed(who, component))
	}
	return joined
}

func recordFieldTypes(record types.RecordType) []types.Type {
	var fields []types.Type
	for row := record.Row(); ; {
		member, isMember := row.(types.RowExtend)
		if !isMember {
			return fields
		}
		fields = append(fields, member.Value())
		row = member.Tail()
	}
}

func dataFieldTypes(derivation *checker.Derivation) []types.Type {
	shape := types.Describe(derivation.Shape)
	entries := shape.Fields
	for _, constructor := range shape.Cases {
		entries = append(entries, constructor.Fields...)
	}
	fields := make([]types.Type, len(entries))
	for i, entry := range entries {
		fields[i] = entry.Type
	}
	return fields
}

// componentGuard is boundaryGuard for a value held inside a container, which follows componentNeed.
func (e *emitter) componentGuard(who guardSubject, component types.Type, names guardScope) (string, bool) {
	if e.componentNeed(who, component) == needNone {
		return "", false
	}
	return e.boundaryGuard(who, component, names)
}

// refuseUntestedFact refuses a build whose subject states a result fact inside a shape the
// walk does not follow.
func (e *emitter) refuseUntestedFact(who guardSubject, t types.Type) {
	switch t := t.(type) {
	case types.Primitive, types.Slotted, types.Func, types.RecordType:
		return
	case types.Apply:
		if _, isArray := types.ArrayElement(t); isArray {
			return
		}
		if _, _, _, isWork := types.RowParts(t); isWork {
			return
		}
	}
	if who.facts && e.hasTestableFact(t) {
		refuse("checked build: %s states a result fact inside %s, a shape the guard does not test yet", who.name, types.Print(t))
	}
}

// applicationGuard builds the guard of an array, an Effect, a Layer or a Promise, an Option, a tuple, or a
// declared data type, whose need is n.
func (e *emitter) applicationGuard(who guardSubject, t types.Apply, n need, value string, names guardScope) (string, bool) {
	inner := func(component types.Type) (string, bool) { return e.componentGuard(who, component, names) }
	if element, isArray := types.ArrayElement(t); isArray {
		guard, ok := inner(element)
		if !ok {
			return "", false
		}
		if n == needRebuild {
			return "(" + value + ") => " + value + ".map(" + guard + ")", true
		}
		item := e.temp("i")
		return "(" + value + ") => { for (const " + item + " of " + value + ") (" + guard + ")(" + item + "); return " + value + "; }", true
	}
	if _, _, success, isWork := types.RowParts(t); isWork {
		guard, ok := e.boundaryGuard(who, success, names)
		if !ok {
			return "", false
		}
		// A Layer is mapped by its own strategy, so a fresh or lazy layer stays one
		// (runtime/js/layer.js MapLayer).
		mapper := "Map"
		if _, _, _, isLayer := types.LayerParts(t); isLayer {
			mapper = "MapLayer"
		}
		return "(" + value + ") => " + e.use(mapper) + "(" + value + ", " + guard + ")", true
	}
	if checker.IsPromise(t) {
		guard, ok := e.boundaryGuard(who, t.Args[0], names)
		if !ok {
			return "", false
		}
		return "(" + value + ") => " + value + ".then(" + guard + ")", true
	}
	if element, isOption := types.OptionElement(t); isOption {
		guard, ok := inner(element)
		if !ok {
			return "", false
		}
		if n == needRebuild {
			return "(" + value + ") => " + value + "._tag === \"Some\" ? { _tag: \"Some\", value: (" + guard + ")(" + value + ".value) } : " + value, true
		}
		return "(" + value + ") => { if (" + value + "._tag === \"Some\") (" + guard + ")(" + value + ".value); return " + value + "; }", true
	}
	if elements, isTuple := types.TupleElements(t); isTuple {
		return e.tupleGuard(inner, elements, n, value)
	}
	return e.dataGuard(who, t)
}

// tupleGuard guards the elements of a tuple, which is a JavaScript array.
func (e *emitter) tupleGuard(inner func(types.Type) (string, bool), elements []types.Type, n need, value string) (string, bool) {
	parts := make([]string, len(elements))
	var tests []string
	for i, element := range elements {
		parts[i] = value + "[" + strconv.Itoa(i) + "]"
		if guard, ok := inner(element); ok {
			parts[i] = "(" + guard + ")(" + parts[i] + ")"
			tests = append(tests, parts[i]+";")
		}
	}
	if len(tests) == 0 {
		return "", false
	}
	if n == needRebuild {
		return "(" + value + ") => [" + strings.Join(parts, ", ") + "]", true
	}
	return "(" + value + ") => { " + strings.Join(tests, " ") + " return " + value + "; }", true
}

func (e *emitter) inlineGuard(who guardSubject, inline types.Where, inlineBase types.Type, value string, names guardScope) (string, bool) {
	var checks []string
	if who.ints && who.incoming && types.Equal(inlineBase, types.Int) {
		checks = append(checks, intViolation(who.here, value))
	}
	if who.facts {
		if check, ok := e.factViolation(who, inline, inlineBase, value, names); ok {
			checks = append(checks, check)
		}
	}
	if len(checks) == 0 {
		return "", false
	}
	return "(" + value + ") => { " + strings.Join(checks, " ") + " return " + value + "; }", true
}

// intViolation is the statement that throws when value, an int the host supplied, is not a safe
// integer or is -0. where names the position, such as "result of f". The error has the shape
// $checkInt throws.
func intViolation(where, value string) string {
	return "if (!Number.isSafeInteger(" + value + ") || Object.is(" + value + ", -0)) throw new Error(" +
		strconv.Quote("int "+where+" out of range: ") + " + (Object.is(" + value + ", -0) ? \"-0\" : String(" + value + ")));"
}

// functionGuard wraps a function value. The result passes through the walk in the direction of
// the function, and each parameter in the opposite one. The same function value that crosses in
// the same direction gets the same wrapper, so a host that matches callbacks by identity
// (on(f) then off(f)) still finds its match.
func (e *emitter) functionGuard(who guardSubject, function types.Func, value string, names guardScope) (string, bool) {
	scope := make(guardScope, len(names))
	for name, entry := range names {
		scope[name] = entry
	}
	lead := make([]string, who.lead)
	for i := range lead {
		lead[i] = e.temp("d")
	}
	parameters := make([]string, len(function.Parameters()))
	for i := range parameters {
		parameters[i] = e.temp("a")
	}
	for i, name := range function.ParameterNames() {
		if name != "" && i < len(parameters) {
			scope[name] = guardName{js: parameters[i], kind: function.Parameters()[i]}
		}
	}
	result := who
	result.lead = 0
	arguments := make([]string, len(parameters))
	for i, declared := range function.Parameters() {
		arguments[i] = parameters[i]
		if guard, ok := e.boundaryGuard(who.parameter(), declared, nil); ok {
			arguments[i] = "(" + guard + ")(" + parameters[i] + ")"
		}
	}
	call := value + "(" + strings.Join(append(append([]string(nil), lead...), arguments...), ", ") + ")"
	if guard, ok := e.boundaryGuard(result, function.Result(), scope); ok {
		call = "(" + guard + ")(" + call + ")"
	}
	cache := e.wrapperCache(who, function)
	wrapper := e.temp("w")
	return "(" + value + ") => { let " + wrapper + " = " + cache + ".get(" + value + "); if (" + wrapper + " === undefined) { " +
		wrapper + " = (" + strings.Join(append(lead, parameters...), ", ") + ") => " + call + "; " +
		cache + ".set(" + value + ", " + wrapper + "); } return " + wrapper + "; }", true
}

// wrapperCache names the WeakMap from a function value to its wrapper, one per function type and
// direction in the module. A wrapper's messages name the site that first wrapped the function.
func (e *emitter) wrapperCache(who guardSubject, function types.Func) string {
	parts := []string{types.Print(function), strconv.FormatBool(who.incoming), strconv.FormatBool(who.ints), strconv.Itoa(who.lead)}
	if who.facts {
		// A fact is tested against the member it was assumed for.
		parts = append(parts, who.name)
	}
	key := strings.Join(parts, "\x00")
	if name, defined := e.wrappers[key]; defined {
		return name
	}
	name := e.fresh("wrappers")
	e.wrappers[key] = name
	e.guardDefs = append(e.guardDefs, "const "+name+" = new WeakMap();\n")
	return name
}

func (e *emitter) recordGuard(who guardSubject, record types.RecordType, n need, value string, names guardScope) (string, bool) {
	var fields []fieldGuard
	for row := record.Row(); ; {
		member, isMember := row.(types.RowExtend)
		if !isMember {
			break
		}
		if guard, ok := e.componentGuard(who, member.Value(), names); ok {
			fields = append(fields, fieldGuard{label: member.Label, guard: guard})
		}
		row = member.Tail()
	}
	if len(fields) == 0 {
		return "", false
	}
	return "(" + value + ") => { " + e.fieldsBody(value, fields, n == needRebuild) + " }", true
}

// fieldGuard is the guard of one field of an object.
type fieldGuard struct{ label, guard string }

// fieldsBody is the statements that guard the fields of value and return it. They test each
// field in place and return value itself, which is the only form for a value the host made.
// When a field holds a function value to wrap (rebuild), the value is one Quill made, and the
// statements return a copy whose guarded fields answer the guarded values.
func (e *emitter) fieldsBody(value string, fields []fieldGuard, rebuild bool) string {
	var statements, copies []string
	for _, field := range fields {
		read := "(" + field.guard + ")(" + value + "[" + strconv.Quote(field.label) + "])"
		statements = append(statements, read+";")
		copies = append(copies, strconv.Quote(field.label)+": "+read)
	}
	if rebuild {
		return "return { ..." + value + ", " + strings.Join(copies, ", ") + " };"
	}
	return strings.Join(statements, " ") + " return " + value + ";"
}

// dataGuard guards a declared data type. Its guard is a named function the module defines once,
// because a recursive type names itself in a field. The declaration is read as the checker
// holds it, at the type's arguments, so a generic type tests its instance.
func (e *emitter) dataGuard(who guardSubject, t types.Apply) (string, bool) {
	derivation, known := e.data(t)
	if !known {
		return "", false
	}
	// The name is in the key because it is in the messages, and the position is in it because
	// the walk reads a value that arrived and one that leaves differently.
	key := strings.Join([]string{who.name, who.here, who.argument, strconv.FormatBool(who.incoming), types.Print(t)}, "\x00")
	if name, defined := e.dataGuards[key]; defined {
		return name, true
	}
	name := e.fresh("guard")
	e.dataGuards[key] = name
	fields := types.Describe(derivation.Shape)
	child := who
	child.facts = false
	value := e.temp("v")
	// constructorBody guards the fields of one constructor, and is empty when none needs a guard.
	constructorBody := func(entries []types.Entry) string {
		var guarded []fieldGuard
		rebuild := false
		for _, entry := range entries {
			if guard, ok := e.componentGuard(child, entry.Type, nil); ok {
				guarded = append(guarded, fieldGuard{label: entry.Label, guard: guard})
				rebuild = rebuild || e.need(child, entry.Type) == needRebuild
			}
		}
		if len(guarded) == 0 {
			return ""
		}
		return e.fieldsBody(value, guarded, rebuild)
	}
	var body string
	switch fields.Shape {
	case types.ShapeRecord:
		body = constructorBody(fields.Fields)
	case types.ShapeUnion:
		var cases []string
		for _, constructor := range fields.Cases {
			if guarded := constructorBody(constructor.Fields); guarded != "" {
				cases = append(cases, "case "+strconv.Quote(constructor.Label)+": "+guarded)
			}
		}
		if len(cases) > 0 {
			body = "switch (" + value + "._tag) { " + strings.Join(cases, " ") + " default: return " + value + "; }"
		}
	}
	if body == "" {
		delete(e.dataGuards, key)
		return "", false
	}
	e.guardDefs = append(e.guardDefs, "function "+name+"("+value+") { "+body+" }\n")
	return name, true
}

// hostSubject is the subject for a value the host supplies as the result of a member.
func (e *emitter) hostSubject(name string, facts bool) guardSubject {
	return guardSubject{
		name: name, facts: facts, ints: e.checkInt, incoming: true,
		here: "result of " + name, argument: "argument of a callback given to " + name,
	}
}

// callbackGuard is the guard for a value Quill passes to a foreign member as an argument of
// declared type t. Only a function value changes: the host fills its parameters.
func (e *emitter) callbackGuard(member string, t types.Type) (guard string, guarded bool) {
	e.attempt(func() {
		guard, guarded = e.boundaryGuard(guardSubject{name: member, ints: e.checkInt, argument: "argument of a callback given to " + member}, t, nil)
	})
	return guard, guarded
}

// exportGuardOf is the guard for a top-level binding, which the module exports and a JavaScript caller can call or read:
// the parameters of its functions are filled there. It is empty in a default build.
func (e *emitter) exportGuardOf(bind checker.Binding) (guard string, guarded bool) {
	if bind.Imported {
		return "", false
	}
	name := bind.Name
	for source, local := range e.renamedTop {
		if local == name {
			name = source
		}
	}
	e.attempt(func() {
		guard, guarded = e.boundaryGuard(guardSubject{name: name, ints: e.checkInt, argument: "argument of " + name, lead: len(bind.Dictionaries)}, bind.Type, nil)
	})
	return guard, guarded
}

// exportGuard is the guard of one public binding and the constant that holds the guarded value.
// The binding itself stays a local, so calls inside the module run unwrapped; the module
// exports the constant under the binding's name. The wrapper keeps the binding's arity
// (design.md#js-callers-get-plain-functions).
type exportGuard struct {
	guard, local string
}

// planExportGuards decides, before the module's body is written, which public bindings the
// boundary tests.
func (e *emitter) planExportGuards(program *checker.Program) {
	for _, bind := range program.Bindings {
		if guard, ok := e.exportGuardOf(bind); ok {
			e.exportGuards[bind.Name] = exportGuard{guard: guard, local: e.fresh("export")}
		}
	}
}

// emitExportGuard writes the guarded constant of a binding right after the binding, when it has one.
func (e *emitter) emitExportGuard(name string) {
	if guard, guarded := e.exportGuards[name]; guarded {
		e.f("const %s = (%s)(%s);\n", guard.local, guard.guard, name)
	}
}

// exportedLocals maps the source name of each binding the module exports under another local
// name to that local: a binding renamed because JavaScript reserves its name, and a binding
// that a guarded constant stands for.
func (e *emitter) exportedLocals() map[string]string {
	locals := map[string]string{}
	for source, local := range e.renamedTop {
		locals[source] = local
	}
	for name := range e.exportGuards {
		renamed := false
		for _, local := range e.renamedTop {
			renamed = renamed || local == name
		}
		if !renamed {
			locals[name] = name
		}
	}
	return locals
}

// callbackArguments wraps each argument that Quill passes to a foreign member and whose
// declared type holds a function the host will call. The runtime's own members are the
// language's, so their callbacks cross no boundary.
func (e *emitter) callbackArguments(binding checker.ForeignBinding, arguments []string, declared []types.Type) []string {
	if binding.Runtime {
		return arguments
	}
	wrapped := append([]string(nil), arguments...)
	for i, parameter := range declared {
		if guard, ok := e.callbackGuard(binding.Name, parameter); ok {
			wrapped[i] = "(" + guard + ")(" + wrapped[i] + ")"
		}
	}
	return wrapped
}

// serviceBoundary applies the walk to one read of a service member. The host (or a layer that
// wraps host code) supplies the member, so the value its call answers is tested, and a function
// value passed to it is wrapped. It returns the call's arguments and the guard of the value the
// call answers, which is empty when nothing needs testing. A service read in any module crosses
// here, whether or not the module has a main.
func (e *emitter) serviceBoundary(read *checker.Select, arguments []string) ([]string, string) {
	declared, found := serviceMemberType(read.Info().Type, read.ServiceLabel, read.Field)
	if !found || !e.checkInt {
		return arguments, ""
	}
	member := "service " + read.ServiceLabel + "." + read.Field
	wrapped := append([]string(nil), arguments...)
	for i, parameter := range checker.DeclaredParams(declared) {
		if guard, ok := e.callbackGuard(member, parameter); ok && i < len(wrapped) {
			wrapped[i] = "(" + guard + ")(" + wrapped[i] + ")"
		}
	}
	result := checker.DeclaredResult(declared)
	if _, _, success, isEffect := types.EffectParts(result); isEffect {
		result = success
	}
	var guard string
	var guarded bool
	e.attempt(func() { guard, guarded = e.boundaryGuard(e.hostSubject(member, false), result, nil) })
	if !guarded {
		return wrapped, ""
	}
	return wrapped, guard
}

// serviceBody is the Effect a service member's call yields, inside the read of the capability
// `$cap`: the host's answer lifted into an Effect, then tested by the boundary walk.
func (e *emitter) serviceBody(read *checker.Select, arguments []string) string {
	arguments, guard := e.serviceBoundary(read, arguments)
	body := e.serviceResult(read.ServiceLabel, read.Field, read.Info().Type, "$cap."+read.Field+"("+strings.Join(arguments, ", ")+")")
	if guard == "" {
		return body
	}
	return e.use("Map") + "(" + body + ", " + guard + ")"
}

// instanceResult is the result type of a foreign member at one use. A member that declares a
// type variable in its result (Array<a>) answers at the type the use gives that variable, and
// the walk must see that type to find the ints. Any other member keeps its declared result.
func (e *emitter) instanceResult(mark checker.Expr, binding checker.ForeignBinding, supplied int) types.Type {
	declared := checker.DeclaredResult(binding.Type)
	if !types.HasFreeVariable(declared) {
		return declared
	}
	switch mark := mark.(type) {
	case *checker.Call:
		if supplied == len(checker.DeclaredParams(binding.Type)) {
			return mark.Info().Type
		}
	case *checker.Name:
		if supplied == 0 {
			return checker.DeclaredResult(mark.Info().Type)
		}
	}
	return declared
}
