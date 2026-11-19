package emit

import (
	"fmt"
	"strings"

	"quill/internal/checker"
	"quill/internal/syntax"
)

// A Quill binding name that is a JavaScript reserved word reaches the emitted
// module as an identifier and is rejected by a strict-mode (ES module) loader.
// Quill's grammar reserves only its own keywords, so `public`, `static`, `yield`
// and the rest are valid Quill binding names but invalid JavaScript ones. The
// same allocation also covers names of JavaScript globals the emitter writes
// bare (Map, Error, Number, …): a Quill binding of that spelling would shadow
// the global the generated entry and helpers need (design.md#emitted-compiler-names).
// The emitter renames every such binding once, here, before emission, so the many
// places that write a name verbatim write a valid one.
//
// renameReserved returns a copy of program in which every value binding whose
// name needs a local rename - a top-level binding, a lambda parameter, a let or
// do binding, or a pattern variable - is renamed to a fresh `$`-prefixed name, at
// its definition and every use. Source export names stay; an exported binding
// becomes `export { $local as Source }`. The `$` prefix cannot occur in a Quill
// name, so a fresh name cannot collide with a source name, and the emitter's own
// temp names never use a reserved word as their base, so a fresh name cannot
// collide with one of those either. Property names (record fields), constructor
// names and export names are left as the author wrote them. A name a namespace
// import binds is renamed too, to its qualifiedLocal, because its dot cannot be in
// a JavaScript name.
//
// The map it also returns gives the new name of each renamed top-level binding,
// keyed by its source name.
func renameReserved(program *checker.Program) (*checker.Program, map[string]string) {
	reserved := namesNeedingLocalRename()
	counter := 0
	fresh := func(base string) string {
		counter++
		return fmt.Sprintf("$%s%d", base, counter)
	}

	out := *program
	out.Bindings = make([]checker.Binding, len(program.Bindings))
	out.Foreign = append([]checker.ForeignBinding(nil), program.Foreign...)
	top := qualifiedLocals(program.Imports)
	for i, bind := range program.Bindings {
		out.Bindings[i] = bind
		if local, qualified := top[bind.Name]; qualified {
			out.Bindings[i].Name = local
			continue
		}
		if !reserved[bind.Name] {
			continue
		}
		top[bind.Name] = fresh(bind.Name)
		out.Bindings[i].Name = top[bind.Name]
	}
	// Public foreign value exports are top-level bindings for emission: a reserved
	// Quill name must use the same local/alias path as any other export
	// (design.md#foreign-export), so export const public is never written.
	for i, binding := range out.Foreign {
		if !binding.Public || binding.Kind == syntax.ForeignType || !reserved[binding.Name] {
			continue
		}
		source := binding.Name
		if binding.JSName == "" {
			out.Foreign[i].JSName = source
		}
		top[source] = fresh(source)
		out.Foreign[i].Name = top[source]
	}
	if program.Main != nil {
		main := *program.Main
		out.Main = &main
	}
	out.Order = renameGroups(program.Order, top)
	out.BoundedGroups = renameKeys(program.BoundedGroups, top)

	env := &renameEnv{names: top}
	for i := range out.Bindings {
		out.Bindings[i].Value = renameExpr(out.Bindings[i].Value, env, reserved, fresh)
		out.Bindings[i].Clause = renameClause(out.Bindings[i].Clause, env, reserved, fresh)
	}
	if out.Main != nil {
		out.Main.Value = renameExpr(out.Main.Value, env, reserved, fresh)
	}
	out.Tests = make([]checker.Test, len(program.Tests))
	for i, test := range program.Tests {
		out.Tests[i] = test
		out.Tests[i].Value = renameExpr(test.Value, env, reserved, fresh)
	}
	out.Implementations = make([]checker.CheckedImplementation, len(program.Implementations))
	for i, implementation := range program.Implementations {
		out.Implementations[i] = implementation
		methods := make([]checker.CheckedMethod, len(implementation.Methods))
		for j, method := range implementation.Methods {
			methods[j] = method
			methods[j].Value = renameExpr(method.Value, env, reserved, fresh)
		}
		out.Implementations[i].Methods = methods
	}
	out.DefaultLayers = make([]checker.Layer, len(program.DefaultLayers))
	for i, layer := range program.DefaultLayers {
		out.DefaultLayers[i] = layer
		out.DefaultLayers[i].Value = renameExpr(layer.Value, env, reserved, fresh)
	}
	out.RefinedTypes = make([]checker.RefinedType, len(program.RefinedTypes))
	for i, refined := range program.RefinedTypes {
		out.RefinedTypes[i] = refined
		inner := env
		if reserved[refined.Binder] {
			inner = &renameEnv{parent: env, names: map[string]string{refined.Binder: fresh(refined.Binder)}}
			out.RefinedTypes[i].Binder = inner.names[refined.Binder]
		}
		out.RefinedTypes[i].Predicate = renameExpr(refined.Predicate, inner, reserved, fresh)
	}
	return &out, top
}

// qualifiedLocals maps each name a namespace import binds to its qualifiedLocal.
func qualifiedLocals(imports []checker.ImportRef) map[string]string {
	locals := map[string]string{}
	for _, imported := range imports {
		for _, name := range imported.Names {
			if syntax.DeclaredName(name) != name {
				locals[name] = qualifiedLocal(name)
			}
		}
	}
	return locals
}

// qualifiedLocal is the JavaScript local of a name a namespace import binds:
// `Time.inZone` is `Time$inZone`, imported as `inZone as Time$inZone`. A Quill
// name holds no `$`, and every other name the emitter makes with a `$` starts
// with one or with a lower-case binding name, so none can equal it
// (design.md#namespace-imports).
func qualifiedLocal(name string) string {
	return strings.Replace(name, ".", "$", 1)
}

// renameGroups renames the binding names in the hazard order, which names the
// same top-level bindings renameReserved renames in Bindings.
func renameGroups(groups [][]string, top map[string]string) [][]string {
	if len(top) == 0 {
		return groups
	}
	out := make([][]string, len(groups))
	for i, group := range groups {
		out[i] = renameGroupSet(group, top)
	}
	return out
}

// renameGroupSet renames the binding names in a slice of names.
func renameGroupSet(names []string, top map[string]string) []string {
	if len(top) == 0 {
		return names
	}
	out := make([]string, len(names))
	for i, name := range names {
		if renamed, ok := top[name]; ok {
			out[i] = renamed
		} else {
			out[i] = name
		}
	}
	return out
}

// renameKeys renames the keys of a name set.
func renameKeys(set map[string]bool, top map[string]string) map[string]bool {
	if len(top) == 0 {
		return set
	}
	out := make(map[string]bool, len(set))
	for name, value := range set {
		if renamed, ok := top[name]; ok {
			out[renamed] = value
		} else {
			out[name] = value
		}
	}
	return out
}

// renameEnv maps a bound source name to the emitted name its references take,
// one frame per scope, so a reference resolves to the nearest binder above it.
type renameEnv struct {
	parent  *renameEnv
	names   map[string]string
	rewrite func(checker.Expr, *renameEnv) checker.Expr
}

func (r *renameEnv) lookup(name string) (string, bool) {
	for env := r; env != nil; env = env.parent {
		if text, ok := env.names[name]; ok {
			return text, true
		}
	}
	return "", false
}

func (r *renameEnv) extend(bindings map[string]string) *renameEnv {
	if len(bindings) == 0 {
		return r
	}
	return &renameEnv{parent: r, names: bindings, rewrite: r.rewrite}
}

// renameBinding claims one binding name: a reserved name takes a fresh name,
// anything else keeps its own, and either way the mapping is recorded.
func renameBinding(env *renameEnv, name string, reserved map[string]bool, fresh func(string) string) (*renameEnv, string) {
	emitted := name
	if reserved[name] {
		emitted = fresh(name)
	}
	return env.extend(map[string]string{name: emitted}), emitted
}

// renameExpr returns a copy of x with every reserved-word binding renamed and
// every reference to a renamed binding following it. The input is not modified.
// The walk mirrors checker.UniquifyLocals, which is the checker-package form of
// the same job for member names; this one is the reserved-word form and also
// renames free references to the top-level bindings renameReserved renumbered,
// through the env it is seeded with.
func renameExpr(x checker.Expr, env *renameEnv, reserved map[string]bool, fresh func(string) string) checker.Expr {
	out := renameExprChildren(x, env, reserved, fresh)
	if out == nil {
		return nil
	}
	if env.rewrite != nil {
		return env.rewrite(out, env)
	}
	return out
}

func renameExprChildren(x checker.Expr, env *renameEnv, reserved map[string]bool, fresh func(string) string) checker.Expr {

	if x == nil {
		return nil
	}
	switch n := x.(type) {
	case *checker.Name:
		if text, ok := env.lookup(n.Text); ok && text != n.Text {
			out := *n
			out.Text = text
			return &out
		}
		out := *n
		return &out
	case *checker.Literal:
		out := *n
		return &out
	case *checker.Lambda:
		inner, params := renameBindings(env, n.Parameters, reserved, fresh)
		return &checker.Lambda{ExprInfo: n.ExprInfo, Parameters: params, Body: renameExpr(n.Body, inner, reserved, fresh), Requires: n.Requires}
	case *checker.Call:
		args := make([]checker.Expr, len(n.Arguments))
		for i, arg := range n.Arguments {
			args[i] = renameExpr(arg, env, reserved, fresh)
		}
		return &checker.Call{ExprInfo: n.ExprInfo, Function: renameExpr(n.Function, env, reserved, fresh), Arguments: args}
	case *checker.Construct:
		fields := make([]checker.RecordField, len(n.Fields))
		for i, f := range n.Fields {
			fields[i] = checker.RecordField{Label: f.Label, Value: renameExpr(f.Value, env, reserved, fresh)}
		}
		return &checker.Construct{ExprInfo: n.ExprInfo, Constructor: n.Constructor, Representation: n.Representation, Fields: fields}
	case *checker.Record:
		fields := make([]checker.RecordField, len(n.Fields))
		for i, f := range n.Fields {
			fields[i] = checker.RecordField{Label: f.Label, Value: renameExpr(f.Value, env, reserved, fresh)}
		}
		return &checker.Record{ExprInfo: n.ExprInfo, Fields: fields}
	case *checker.Update:
		fields := make([]checker.RecordField, len(n.Fields))
		for i, f := range n.Fields {
			fields[i] = checker.RecordField{Label: f.Label, Value: renameExpr(f.Value, env, reserved, fresh)}
		}
		return &checker.Update{ExprInfo: n.ExprInfo, Base: renameExpr(n.Base, env, reserved, fresh), Fields: fields}
	case *checker.Select:
		return &checker.Select{ExprInfo: n.ExprInfo, Value: renameExpr(n.Value, env, reserved, fresh),
			Field: n.Field, Protocol: n.Protocol, ServiceLabel: n.ServiceLabel}
	case *checker.Unary:
		return &checker.Unary{ExprInfo: n.ExprInfo, Operator: n.Operator, Operand: renameExpr(n.Operand, env, reserved, fresh)}
	case *checker.Binary:
		return &checker.Binary{ExprInfo: n.ExprInfo, Operator: n.Operator,
			Left: renameExpr(n.Left, env, reserved, fresh), Right: renameExpr(n.Right, env, reserved, fresh)}
	case *checker.Range:
		return &checker.Range{ExprInfo: n.ExprInfo, Lo: renameExpr(n.Lo, env, reserved, fresh), Hi: renameExpr(n.Hi, env, reserved, fresh)}
	case *checker.If:
		return &checker.If{ExprInfo: n.ExprInfo, Condition: renameExpr(n.Condition, env, reserved, fresh),
			Then: renameExpr(n.Then, env, reserved, fresh), Else: renameExpr(n.Else, env, reserved, fresh)}
	case *checker.Match:
		value := renameExpr(n.Value, env, reserved, fresh)
		arms := make([]checker.Arm, len(n.Arms))
		for i := range n.Arms {
			arm := &n.Arms[i]
			inner, pattern := renamePattern(env, arm.Pattern, reserved, fresh)
			arms[i] = checker.Arm{Pattern: pattern, Guard: renameExpr(arm.Guard, inner, reserved, fresh),
				Body: renameExpr(arm.Body, inner, reserved, fresh)}
			arms[i].ElementRepresentation = checker.RemapRepresentations(&arm.Pattern, &arms[i].Pattern, arm.ElementRepresentation)
		}
		return &checker.Match{ExprInfo: n.ExprInfo, Value: value, Arms: arms}
	case *checker.Do:
		steps := make([]checker.Step, len(n.Steps))
		inner := env
		for i, step := range n.Steps {
			steps[i] = checker.Step{Name: step.Name, Value: renameExpr(step.Value, inner, reserved, fresh), Kind: step.Kind}
			if step.Name != "" {
				var emitted string
				inner, emitted = renameBinding(inner, step.Name, reserved, fresh)
				steps[i].Name = emitted
			}
		}
		return &checker.Do{ExprInfo: n.ExprInfo, Steps: steps}
	case *checker.Let:
		bindings := make([]checker.LetBinding, len(n.Bindings))
		inner := env
		for i, b := range n.Bindings {
			value := renameExpr(b.Value, inner, reserved, fresh)
			var emitted string
			inner, emitted = renameBinding(inner, b.Name, reserved, fresh)
			bindings[i] = checker.LetBinding{Name: emitted, Value: value}
		}
		return &checker.Let{ExprInfo: n.ExprInfo, Bindings: bindings, Body: renameExpr(n.Body, inner, reserved, fresh)}
	case *checker.Provide:
		return &checker.Provide{ExprInfo: n.ExprInfo, LayersExpr: renameExpr(n.LayersExpr, env, reserved, fresh),
			Layers: n.Layers, Body: renameExpr(n.Body, env, reserved, fresh)}
	case *checker.Array:
		elements := make([]checker.ArrayElement, len(n.Elements))
		for i, element := range n.Elements {
			elements[i] = checker.ArrayElement{Value: renameExpr(element.Value, env, reserved, fresh), Spread: element.Spread}
		}
		return &checker.Array{ExprInfo: n.ExprInfo, Elements: elements}
	case *checker.Tuple:
		elements := make([]checker.Expr, len(n.Elements))
		for i, element := range n.Elements {
			elements[i] = renameExpr(element, env, reserved, fresh)
		}
		return &checker.Tuple{ExprInfo: n.ExprInfo, Elements: elements}
	}
	return x
}

func renameBindings(env *renameEnv, names []string, reserved map[string]bool, fresh func(string) string) (*renameEnv, []string) {
	emitted := make([]string, len(names))
	for i, name := range names {
		var out string
		env, out = renameBinding(env, name, reserved, fresh)
		emitted[i] = out
	}
	return env, emitted
}

// renamePattern returns the arm's scope extended with the pattern's bindings,
// alongside a copy of the pattern carrying the emitted names.
func renamePattern(env *renameEnv, pattern syntax.Pattern, reserved map[string]bool, fresh func(string) string) (*renameEnv, syntax.Pattern) {
	out := pattern
	out.Fields = make([]syntax.PatternField, len(pattern.Fields))
	bindings := make(map[string]string, len(pattern.Fields))
	for i, field := range pattern.Fields {
		if field.Pattern != nil {
			nested := *field.Pattern
			out.Fields[i] = syntax.PatternField{Span: field.Span, Name: field.Name, Pattern: &nested}
			continue
		}
		emitted := field.Binding.Name
		if reserved[emitted] {
			emitted = fresh(emitted)
		}
		out.Fields[i] = syntax.PatternField{Span: field.Span, Name: field.Name, Binding: syntax.Binding{Span: field.Binding.Span, Name: emitted}}
		bindings[field.Binding.Name] = emitted
	}
	out.Elements = make([]syntax.Pattern, len(pattern.Elements))
	for i, element := range pattern.Elements {
		var renamed syntax.Pattern
		env, renamed = renameElementPattern(env, element, reserved, fresh, bindings)
		out.Elements[i] = renamed
	}
	if pattern.Binding != nil {
		emitted := pattern.Binding.Name
		if reserved[emitted] {
			emitted = fresh(emitted)
		}
		out.Binding = &syntax.Binding{Span: pattern.Binding.Span, Name: emitted}
		bindings[pattern.Binding.Name] = emitted
	}
	return env.extend(bindings), out
}

// renameElementPattern renames one nested array element pattern, accumulating
// its bindings so later siblings resolve past earlier ones.
func renameElementPattern(env *renameEnv, pattern syntax.Pattern, reserved map[string]bool, fresh func(string) string, bindings map[string]string) (*renameEnv, syntax.Pattern) {
	out := pattern
	out.Fields = make([]syntax.PatternField, len(pattern.Fields))
	for i, field := range pattern.Fields {
		if field.Pattern != nil {
			nested := *field.Pattern
			out.Fields[i] = syntax.PatternField{Span: field.Span, Name: field.Name, Pattern: &nested}
			continue
		}
		emitted := field.Binding.Name
		if reserved[emitted] {
			emitted = fresh(emitted)
		}
		out.Fields[i] = syntax.PatternField{Span: field.Span, Name: field.Name, Binding: syntax.Binding{Span: field.Binding.Span, Name: emitted}}
		bindings[field.Binding.Name] = emitted
	}
	out.Elements = make([]syntax.Pattern, len(pattern.Elements))
	inner := env
	for i, element := range pattern.Elements {
		var renamed syntax.Pattern
		inner, renamed = renameElementPattern(inner, element, reserved, fresh, bindings)
		out.Elements[i] = renamed
	}
	if pattern.Binding != nil {
		emitted := pattern.Binding.Name
		if reserved[emitted] {
			emitted = fresh(emitted)
		}
		out.Binding = &syntax.Binding{Span: pattern.Binding.Span, Name: emitted}
		bindings[pattern.Binding.Name] = emitted
	}
	return inner.extend(bindings), out
}

// namesNeedingLocalRename is every Quill binding spelling that must not appear
// as a JavaScript local in an emitted module: reserved words the loader rejects,
// and globals the emitter writes bare. Source names stay legal; only the local
// is renamed (design.md#emitted-compiler-names).
func namesNeedingLocalRename() map[string]bool {
	set := jsReservedWords()
	for _, name := range emitterNeededGlobals() {
		set[name] = true
	}
	return set
}

// emitterNeededGlobals are JavaScript globals emitted code writes by spelling.
// A Quill binding of the same name would shadow them in the module scope.
func emitterNeededGlobals() []string {
	return []string{
		"Array", "Error", "JSON", "Map", "Math", "Number", "Object", "Promise", "Reflect", "String", "globalThis",
	}
}

// jsReservedWords is every word JavaScript refuses as a binding identifier in an
// ES module, which is always strict: the keywords, the strict-mode and module
// future-reserved words, and eval/arguments. Quill reserves only its own
// keywords, so any of these can be a Quill binding name.
func jsReservedWords() map[string]bool {
	words := [...]string{
		// keywords
		"await", "break", "case", "catch", "class", "const", "continue",
		"debugger", "default", "delete", "do", "else", "enum", "export",
		"extends", "false", "finally", "for", "function", "if", "import",
		"in", "instanceof", "new", "null", "return", "super", "switch",
		"this", "throw", "true", "try", "typeof", "var", "void", "while",
		"with", "yield",
		// strict-mode future reserved words
		"implements", "interface", "let", "package", "private", "protected",
		"public", "static",
		// restricted in strict mode
		"eval", "arguments",
	}
	set := make(map[string]bool, len(words))
	for _, word := range words {
		set[word] = true
	}
	return set
}

// renameClause is clause with its parameters and references renamed as a lambda body's
// are. The clause names the signature's parameters, which the lambda's own names may
// differ from, so it claims its own binders; clause.Params gives the emitted names.
func renameClause(clause *checker.CheckedClause, env *renameEnv, reserved map[string]bool, fresh func(string) string) *checker.CheckedClause {
	if clause == nil || clause.Test == nil {
		return clause
	}
	inner, params := renameBindings(env, clause.Params, reserved, fresh)
	renamed := *clause
	renamed.Params = params
	renamed.Test = renameExpr(clause.Test, inner, reserved, fresh)
	return &renamed
}
