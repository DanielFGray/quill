package checker

import (
	"quill/internal/syntax"
	"quill/internal/types"
)

// Lexical scope for resolving references to group members.
//
// The bounded audit, the emitter's planner, the driver's jumps and the
// recursion inventory must answer one question the same way: does this
// occurrence of a name mean the group member, or a local that shadows it?
// These are that answer for checked trees. Own parameters, lambda parameters
// and match bindings shadow; sequential let and do bindings shadow from the
// binding after their own initializer on. A let or do binding whose value is a
// bare reference to a member is a transparent alias for it, so a call through
// the alias is the same direct call.
//
// The syntax tree's audit mirrors these rules in bounded.go. The two trees
// differ, so the rules are written twice; what keeps them one rule is that
// both resolve the same way, and a test runs the same programs through both.
type Scope struct {
	parent *Scope
	shadow map[string]bool
	alias  map[string]string
}

// NewScope opens a scope with bound already shadowing.
func NewScope(bound map[string]bool) *Scope {
	shadow := make(map[string]bool, len(bound))
	for name := range bound {
		shadow[name] = true
	}
	return &Scope{shadow: shadow}
}

// Extend opens a scope where names shadow everything outside it.
func (s *Scope) Extend(names []string) *Scope {
	if len(names) == 0 {
		return s
	}
	shadow := make(map[string]bool, len(names))
	for _, name := range names {
		shadow[name] = true
	}
	return &Scope{parent: s, shadow: shadow}
}

// Alias opens a scope where name is a transparent alias for target, a group
// member. Later references to name resolve to the member.
func (s *Scope) Alias(name, target string) *Scope {
	return &Scope{parent: s, alias: map[string]string{name: target}}
}

// Resolve reports the group member an occurrence of name means. A transparent
// alias resolves to its member; a shadowed name resolves to nothing, because
// it is a different binding.
func (s *Scope) Resolve(name string, members map[string]bool) (string, bool) {
	for scope := s; scope != nil; scope = scope.parent {
		if target, ok := scope.alias[name]; ok {
			return target, true
		}
		if scope.shadow[name] {
			return "", false
		}
	}
	if members[name] {
		return name, true
	}
	return "", false
}

// Shadowed reports whether name is bound by a local, alias or not.
func (s *Scope) Shadowed(name string) bool {
	for scope := s; scope != nil; scope = scope.parent {
		if _, ok := scope.alias[name]; ok {
			return true
		}
		if scope.shadow[name] {
			return true
		}
	}
	return false
}

// snapshot flattens every shadowing name into one set, for analyses that take
// a set rather than a scope.
func (s *Scope) snapshot() map[string]bool {
	out := map[string]bool{}
	for scope := s; scope != nil; scope = scope.parent {
		for name := range scope.shadow {
			out[name] = true
		}
		for name := range scope.alias {
			out[name] = true
		}
	}
	return out
}

// scopeWalk visits every node of x with the scope bound around it. Returning
// false prunes the node's children. members is nil for questions that only
// need shadowing; with members set, a let or do binding whose value is a bare
// reference to a member aliases that name from the next binding on.
func scopeWalk(x Expr, scope *Scope, members map[string]bool, visit func(Expr, *Scope) bool) {
	if x == nil || !visit(x, scope) {
		return
	}
	switch n := x.(type) {
	case *Lambda:
		scopeWalk(n.Body, scope.Extend(n.Parameters), members, visit)
	case *Call:
		scopeWalk(n.Function, scope, members, visit)
		for _, arg := range n.Arguments {
			scopeWalk(arg, scope, members, visit)
		}
	case *Construct:
		for _, f := range n.Fields {
			scopeWalk(f.Value, scope, members, visit)
		}
	case *Record:
		for _, f := range n.Fields {
			scopeWalk(f.Value, scope, members, visit)
		}
	case *Update:
		scopeWalk(n.Base, scope, members, visit)
		for _, f := range n.Fields {
			scopeWalk(f.Value, scope, members, visit)
		}
	case *Select:
		scopeWalk(n.Value, scope, members, visit)
	case *Unary:
		scopeWalk(n.Operand, scope, members, visit)
	case *Binary:
		scopeWalk(n.Left, scope, members, visit)
		scopeWalk(n.Right, scope, members, visit)
	case *Range:
		scopeWalk(n.Lo, scope, members, visit)
		scopeWalk(n.Hi, scope, members, visit)
	case *If:
		scopeWalk(n.Condition, scope, members, visit)
		scopeWalk(n.Then, scope, members, visit)
		scopeWalk(n.Else, scope, members, visit)
	case *Match:
		scopeWalk(n.Value, scope, members, visit)
		for _, arm := range n.Arms {
			scopeWalk(arm.Body, scope.Extend(arm.Pattern.BoundNames()), members, visit)
		}
	case *Do:
		inner := scope
		for _, step := range n.Steps {
			scopeWalk(step.Value, inner, members, visit)
			if step.Name != "" {
				inner = extendCheckedAlias(inner, step.Name, step.Value, members)
			}
		}
	case *Let:
		inner := scope
		for _, b := range n.Bindings {
			scopeWalk(b.Value, inner, members, visit)
			inner = extendCheckedAlias(inner, b.Name, b.Value, members)
		}
		scopeWalk(n.Body, inner, members, visit)
	case *Provide:
		scopeWalk(n.LayersExpr, scope, members, visit)
		scopeWalk(n.Body, scope, members, visit)
	case *Array:
		for _, e := range n.Elements {
			scopeWalk(e.Value, scope, members, visit)
		}
	case *Tuple:
		for _, e := range n.Elements {
			scopeWalk(e, scope, members, visit)
		}
	}
}

// extendCheckedAlias records a transparent alias, or shadows anything else.
// A binding whose value is a bare reference resolving to a member is the same
// function under another name; every other binding introduces a new one.
func extendCheckedAlias(scope *Scope, name string, value Expr, members map[string]bool) *Scope {
	if members != nil {
		if ref, ok := value.(*Name); ok {
			if target, isMember := scope.Resolve(ref.Text, members); isMember {
				return scope.Alias(name, target)
			}
		}
	}
	return scope.Extend([]string{name})
}

// FreeNames names the identifiers x reads from outside its own scope. A scope
// that rebinds a name shadows it, so the name is free only where no binder
// between the use and the outside claims it. Sequential let and do bindings
// apply from the binding after their own initializer on, and each match arm
// binds only its own body.
func FreeNames(x Expr, bound map[string]bool) map[string]bool {
	free := map[string]bool{}
	scopeWalk(x, NewScope(bound), nil, func(node Expr, scope *Scope) bool {
		if name, ok := node.(*Name); ok && !scope.Shadowed(name.Text) {
			free[name.Text] = true
		}
		return true
	})
	return free
}

// WalkEager walks x with scope tracking for let/match/do, but skipping lambda
// bodies entirely (they are deferred). The visitor receives each non-lambda
// node and the scope at that point. Returning false prunes the node's children.
func WalkEager(x Expr, visit func(Expr, *Scope) bool) {
	scopeWalk(x, NewScope(nil), nil, func(node Expr, scope *Scope) bool {
		if _, ok := node.(*Lambda); ok {
			return false
		}
		return visit(node, scope)
	})
}

// ForEachLambdaFree calls visit for every lambda in body with the names its
// body reads from outside it: its own parameters and every enclosing binder
// are excluded, so what remains is what the closure carries.
func ForEachLambdaFree(body Expr, bound map[string]bool, visit func(*Lambda, map[string]bool)) {
	scopeWalk(body, NewScope(bound), nil, func(node Expr, scope *Scope) bool {
		if lambda, ok := node.(*Lambda); ok {
			visit(lambda, FreeNames(lambda.Body, scope.Extend(lambda.Parameters).snapshot()))
		}
		return true
	})
}

// CallsMember reports whether body holds a call whose callee resolves to a
// member of the group: a direct call, or one through a transparent local
// alias. A call to a local that shadows a member is a different function, and
// a member stored as a value is not a call.
func CallsMember(body Expr, members map[string]bool, ownParams []string) bool {
	found := false
	bound := make(map[string]bool, len(ownParams))
	for _, param := range ownParams {
		bound[param] = true
	}
	scopeWalk(body, NewScope(bound), members, func(node Expr, scope *Scope) bool {
		if found {
			return false
		}
		if call, ok := node.(*Call); ok {
			if fn, ok := call.Function.(*Name); ok {
				if _, isMember := scope.Resolve(fn.Text, members); isMember {
					found = true
					return false
				}
			}
		}
		return true
	})
	return found
}

// UniquifyLocals returns a copy of body in which every local binding of a
// protected name is renamed to a name fresh supplies, with all references the
// binding claims renamed identically. After this, a free reference to a
// protected name always means the outside binding — never a local that would
// capture it. The input tree is not modified.
//
// This is what preserves binding identity through alias substitution: a later
// `let count = ...` keeps its own references under its new name, so a member
// reference the substitution writes cannot land in its scope. Own parameters,
// lambda parameters, match bindings and sequential let and do bindings all
// participate, with the same sequential rule as scopeWalk: an initializer sees
// the bindings before it, never its own.
func UniquifyLocals(body Expr, protected map[string]bool, fresh func(string) string) Expr {
	return uniquify(body, nil, protected, fresh)
}

// renamer maps a bound source name to the emitted name its references take.
type renamer struct {
	parent *renamer
	names  map[string]string
}

func (r *renamer) lookup(name string) (string, bool) {
	for env := r; env != nil; env = env.parent {
		if text, ok := env.names[name]; ok {
			return text, true
		}
	}
	return "", false
}

func (r *renamer) extend(bindings map[string]string) *renamer {
	if len(bindings) == 0 {
		return r
	}
	return &renamer{parent: r, names: bindings}
}

// renameBinding claims one binding name: a protected name takes a fresh name,
// anything else keeps its own. Either way the mapping is recorded, so a
// reference resolves to the nearest binding above it.
func renameBinding(env *renamer, name string, protected map[string]bool, fresh func(string) string) (*renamer, string) {
	emitted := name
	if protected[name] {
		emitted = fresh("loc")
	}
	return env.extend(map[string]string{name: emitted}), emitted
}

func renameBindings(env *renamer, names []string, protected map[string]bool, fresh func(string) string) (*renamer, []string) {
	emitted := make([]string, len(names))
	for i, name := range names {
		var out string
		env, out = renameBinding(env, name, protected, fresh)
		emitted[i] = out
	}
	return env, emitted
}

func uniquify(x Expr, env *renamer, protected map[string]bool, fresh func(string) string) Expr {
	if x == nil {
		return nil
	}
	switch n := x.(type) {
	case *Name:
		if text, ok := env.lookup(n.Text); ok && text != n.Text {
			out := *n
			out.Text = text
			return &out
		}
		return n
	case *Lambda:
		inner, params := renameBindings(env, n.Parameters, protected, fresh)
		return &Lambda{ExprInfo: n.ExprInfo, Parameters: params, Body: uniquify(n.Body, inner, protected, fresh)}
	case *Call:
		args := make([]Expr, len(n.Arguments))
		for i, arg := range n.Arguments {
			args[i] = uniquify(arg, env, protected, fresh)
		}
		return &Call{ExprInfo: n.ExprInfo, Function: uniquify(n.Function, env, protected, fresh), Arguments: args}
	case *Construct:
		fields := make([]RecordField, len(n.Fields))
		for i, f := range n.Fields {
			fields[i] = RecordField{Label: f.Label, Value: uniquify(f.Value, env, protected, fresh)}
		}
		return &Construct{ExprInfo: n.ExprInfo, Constructor: n.Constructor, Representation: n.Representation, Fields: fields}
	case *Record:
		fields := make([]RecordField, len(n.Fields))
		for i, f := range n.Fields {
			fields[i] = RecordField{Label: f.Label, Value: uniquify(f.Value, env, protected, fresh)}
		}
		return &Record{ExprInfo: n.ExprInfo, Fields: fields}
	case *Update:
		fields := make([]RecordField, len(n.Fields))
		for i, f := range n.Fields {
			fields[i] = RecordField{Label: f.Label, Value: uniquify(f.Value, env, protected, fresh)}
		}
		return &Update{ExprInfo: n.ExprInfo, Base: uniquify(n.Base, env, protected, fresh), Fields: fields}
	case *Select:
		return &Select{ExprInfo: n.ExprInfo, Value: uniquify(n.Value, env, protected, fresh),
			Field: n.Field, Protocol: n.Protocol, ServiceLabel: n.ServiceLabel}
	case *Unary:
		return &Unary{ExprInfo: n.ExprInfo, Operator: n.Operator, Operand: uniquify(n.Operand, env, protected, fresh)}
	case *Binary:
		return &Binary{ExprInfo: n.ExprInfo, Operator: n.Operator,
			Left: uniquify(n.Left, env, protected, fresh), Right: uniquify(n.Right, env, protected, fresh)}
	case *Range:
		return &Range{ExprInfo: n.ExprInfo, Lo: uniquify(n.Lo, env, protected, fresh), Hi: uniquify(n.Hi, env, protected, fresh)}
	case *If:
		return &If{ExprInfo: n.ExprInfo, Condition: uniquify(n.Condition, env, protected, fresh),
			Then: uniquify(n.Then, env, protected, fresh), Else: uniquify(n.Else, env, protected, fresh)}
	case *Match:
		value := uniquify(n.Value, env, protected, fresh)
		arms := make([]Arm, len(n.Arms))
		for i := range n.Arms {
			arm := &n.Arms[i]
			inner, pattern := renamePattern(env, arm.Pattern, protected, fresh)
			arms[i] = Arm{Pattern: pattern,
				Guard: uniquify(arm.Guard, inner, protected, fresh),
				Body:  uniquify(arm.Body, inner, protected, fresh)}
			arms[i].ElementRepresentation = RemapRepresentations(&arm.Pattern, &arms[i].Pattern, arm.ElementRepresentation)
		}
		return &Match{ExprInfo: n.ExprInfo, Value: value, Arms: arms}
	case *Do:
		steps := make([]Step, len(n.Steps))
		inner := env
		for i, step := range n.Steps {
			steps[i] = Step{Name: step.Name, Value: uniquify(step.Value, inner, protected, fresh), Kind: step.Kind}
			if step.Name != "" {
				var emitted string
				inner, emitted = renameBinding(inner, step.Name, protected, fresh)
				steps[i].Name = emitted
			}
		}
		return &Do{ExprInfo: n.ExprInfo, Steps: steps}
	case *Let:
		bindings := make([]LetBinding, len(n.Bindings))
		inner := env
		for i, b := range n.Bindings {
			value := uniquify(b.Value, inner, protected, fresh)
			var emitted string
			inner, emitted = renameBinding(inner, b.Name, protected, fresh)
			bindings[i] = LetBinding{Name: emitted, Value: value}
		}
		return &Let{ExprInfo: n.ExprInfo, Bindings: bindings, Body: uniquify(n.Body, inner, protected, fresh)}
	case *Provide:
		return &Provide{ExprInfo: n.ExprInfo, LayersExpr: uniquify(n.LayersExpr, env, protected, fresh),
			Layers: n.Layers, Body: uniquify(n.Body, env, protected, fresh)}
	case *Array:
		elements := make([]ArrayElement, len(n.Elements))
		for i, element := range n.Elements {
			elements[i] = ArrayElement{Value: uniquify(element.Value, env, protected, fresh), Spread: element.Spread}
		}
		return &Array{ExprInfo: n.ExprInfo, Elements: elements}
	case *Tuple:
		elements := make([]Expr, len(n.Elements))
		for i, element := range n.Elements {
			elements[i] = uniquify(element, env, protected, fresh)
		}
		return &Tuple{ExprInfo: n.ExprInfo, Elements: elements}
	}
	return x
}

// RemapRepresentations rekeys a per-pattern representation map from an arm's
// pattern to its copy in a rebuilt arm. The map is keyed by pattern address, and
// an Arm holds its pattern by value, so every rebuild of an arm moves the root
// pattern: old and new must point at the patterns in their arms, not at
// copies. A rebuild changes binding names, never shape, so the two trees walk in
// lockstep.
func RemapRepresentations(old, new *syntax.Pattern, repr map[*syntax.Pattern]types.Representation) map[*syntax.Pattern]types.Representation {
	if len(repr) == 0 {
		return repr
	}
	out := make(map[*syntax.Pattern]types.Representation, len(repr))
	var walk func(old, new *syntax.Pattern)
	walk = func(old, new *syntax.Pattern) {
		if r, ok := repr[old]; ok {
			out[new] = r
		}
		for i := range old.Fields {
			if old.Fields[i].Pattern != nil && new.Fields[i].Pattern != nil {
				walk(old.Fields[i].Pattern, new.Fields[i].Pattern)
			}
		}
		for i := range old.Elements {
			walk(&old.Elements[i], &new.Elements[i])
		}
		for i := range old.Alternatives {
			walk(&old.Alternatives[i], &new.Alternatives[i])
		}
	}
	walk(old, new)
	return out
}

// renamePattern returns the arm's scope extended with the pattern's bindings
// alongside a copy of the pattern carrying the emitted names.
func renamePattern(env *renamer, pattern syntax.Pattern, protected map[string]bool, fresh func(string) string) (*renamer, syntax.Pattern) {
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
		if protected[emitted] {
			emitted = fresh("loc")
		}
		out.Fields[i] = syntax.PatternField{Span: field.Span, Name: field.Name, Binding: syntax.Binding{Span: field.Binding.Span, Name: emitted}}
		bindings[field.Binding.Name] = emitted
	}
	out.Elements = make([]syntax.Pattern, len(pattern.Elements))
	for i, element := range pattern.Elements {
		var renamed syntax.Pattern
		env, renamed = renameElementPattern(env, element, protected, fresh, bindings)
		out.Elements[i] = renamed
	}
	if pattern.Binding != nil {
		emitted := pattern.Binding.Name
		if protected[emitted] {
			emitted = fresh("loc")
		}
		out.Binding = &syntax.Binding{Span: pattern.Binding.Span, Name: emitted}
		bindings[pattern.Binding.Name] = emitted
	}
	return env.extend(bindings), out
}

// renameElementPattern renames one nested array element pattern, accumulating
// its bindings so later siblings resolve past earlier ones.
func renameElementPattern(env *renamer, pattern syntax.Pattern, protected map[string]bool, fresh func(string) string, bindings map[string]string) (*renamer, syntax.Pattern) {
	out := pattern
	out.Fields = make([]syntax.PatternField, len(pattern.Fields))
	for i, field := range pattern.Fields {
		if field.Pattern != nil {
			nested := *field.Pattern
			out.Fields[i] = syntax.PatternField{Span: field.Span, Name: field.Name, Pattern: &nested}
			continue
		}
		emitted := field.Binding.Name
		if protected[emitted] {
			emitted = fresh("loc")
		}
		out.Fields[i] = syntax.PatternField{Span: field.Span, Name: field.Name, Binding: syntax.Binding{Span: field.Binding.Span, Name: emitted}}
		bindings[field.Binding.Name] = emitted
	}
	out.Elements = make([]syntax.Pattern, len(pattern.Elements))
	inner := env
	for i, element := range pattern.Elements {
		var renamed syntax.Pattern
		inner, renamed = renameElementPattern(inner, element, protected, fresh, bindings)
		out.Elements[i] = renamed
	}
	if pattern.Binding != nil {
		emitted := pattern.Binding.Name
		if protected[emitted] {
			emitted = fresh("loc")
		}
		out.Binding = &syntax.Binding{Span: pattern.Binding.Span, Name: emitted}
		bindings[pattern.Binding.Name] = emitted
	}
	return inner.extend(bindings), out
}

// ResolveMemberAliases returns a copy of body in which references to
// transparent local aliases of group members are replaced by the member they
// denote. The result is the resolved-call representation the planner and the
// driver share: after this, a member call is a direct call by name, and the
// emitter's scope decides only shadowing. The input tree is not modified.
//
// Resolve aliases only after UniquifyLocals has renamed every local that
// reuses a member's name. Text substitution alone cannot keep the promise
// where a later local hides the member: replacing the alias with the member's
// name would point the call at the local instead.
func ResolveMemberAliases(body Expr, members map[string]bool, ownParams []string) Expr {
	bound := make(map[string]bool, len(ownParams))
	for _, param := range ownParams {
		bound[param] = true
	}
	return resolveAliases(body, NewScope(bound), members)
}

func resolveAliases(x Expr, scope *Scope, members map[string]bool) Expr {
	if x == nil {
		return nil
	}
	switch n := x.(type) {
	case *Name:
		if target, ok := scope.Resolve(n.Text, members); ok && target != n.Text {
			out := *n
			out.Text = target
			return &out
		}
		return n
	case *Lambda:
		return &Lambda{ExprInfo: n.ExprInfo, Parameters: n.Parameters,
			Body: resolveAliases(n.Body, scope.Extend(n.Parameters), members)}
	case *Call:
		args := make([]Expr, len(n.Arguments))
		for i, arg := range n.Arguments {
			args[i] = resolveAliases(arg, scope, members)
		}
		return &Call{ExprInfo: n.ExprInfo, Function: resolveAliases(n.Function, scope, members), Arguments: args}
	case *Construct:
		fields := make([]RecordField, len(n.Fields))
		for i, f := range n.Fields {
			fields[i] = RecordField{Label: f.Label, Value: resolveAliases(f.Value, scope, members)}
		}
		return &Construct{ExprInfo: n.ExprInfo, Constructor: n.Constructor, Representation: n.Representation, Fields: fields}
	case *Record:
		fields := make([]RecordField, len(n.Fields))
		for i, f := range n.Fields {
			fields[i] = RecordField{Label: f.Label, Value: resolveAliases(f.Value, scope, members)}
		}
		return &Record{ExprInfo: n.ExprInfo, Fields: fields}
	case *Update:
		fields := make([]RecordField, len(n.Fields))
		for i, f := range n.Fields {
			fields[i] = RecordField{Label: f.Label, Value: resolveAliases(f.Value, scope, members)}
		}
		return &Update{ExprInfo: n.ExprInfo, Base: resolveAliases(n.Base, scope, members), Fields: fields}
	case *Select:
		return &Select{ExprInfo: n.ExprInfo, Value: resolveAliases(n.Value, scope, members),
			Field: n.Field, Protocol: n.Protocol, ServiceLabel: n.ServiceLabel}
	case *Unary:
		return &Unary{ExprInfo: n.ExprInfo, Operator: n.Operator, Operand: resolveAliases(n.Operand, scope, members)}
	case *Binary:
		return &Binary{ExprInfo: n.ExprInfo, Operator: n.Operator,
			Left: resolveAliases(n.Left, scope, members), Right: resolveAliases(n.Right, scope, members)}
	case *Range:
		return &Range{ExprInfo: n.ExprInfo, Lo: resolveAliases(n.Lo, scope, members), Hi: resolveAliases(n.Hi, scope, members)}
	case *If:
		return &If{ExprInfo: n.ExprInfo, Condition: resolveAliases(n.Condition, scope, members),
			Then: resolveAliases(n.Then, scope, members), Else: resolveAliases(n.Else, scope, members)}
	case *Match:
		arms := make([]Arm, len(n.Arms))
		for i := range n.Arms {
			arm := &n.Arms[i]
			arms[i] = Arm{Pattern: arm.Pattern, Guard: resolveAliases(arm.Guard, scope.Extend(arm.Pattern.BoundNames()), members),
				Body: resolveAliases(arm.Body, scope.Extend(arm.Pattern.BoundNames()), members)}
			arms[i].ElementRepresentation = RemapRepresentations(&arm.Pattern, &arms[i].Pattern, arm.ElementRepresentation)
		}
		return &Match{ExprInfo: n.ExprInfo, Value: resolveAliases(n.Value, scope, members), Arms: arms}
	case *Do:
		steps := make([]Step, len(n.Steps))
		inner := scope
		for i, step := range n.Steps {
			steps[i] = Step{Name: step.Name, Value: resolveAliases(step.Value, inner, members), Kind: step.Kind}
			if step.Name != "" {
				inner = extendCheckedAlias(inner, step.Name, steps[i].Value, members)
			}
		}
		return &Do{ExprInfo: n.ExprInfo, Steps: steps}
	case *Let:
		bindings := make([]LetBinding, len(n.Bindings))
		inner := scope
		for i, b := range n.Bindings {
			value := resolveAliases(b.Value, inner, members)
			bindings[i] = LetBinding{Name: b.Name, Value: value}
			inner = extendCheckedAlias(inner, b.Name, value, members)
		}
		return &Let{ExprInfo: n.ExprInfo, Bindings: bindings, Body: resolveAliases(n.Body, inner, members)}
	case *Provide:
		return &Provide{ExprInfo: n.ExprInfo, LayersExpr: resolveAliases(n.LayersExpr, scope, members),
			Layers: n.Layers, Body: resolveAliases(n.Body, scope, members)}
	case *Array:
		elements := make([]ArrayElement, len(n.Elements))
		for i, element := range n.Elements {
			elements[i] = ArrayElement{Value: resolveAliases(element.Value, scope, members), Spread: element.Spread}
		}
		return &Array{ExprInfo: n.ExprInfo, Elements: elements}
	case *Tuple:
		elements := make([]Expr, len(n.Elements))
		for i, element := range n.Elements {
			elements[i] = resolveAliases(element, scope, members)
		}
		return &Tuple{ExprInfo: n.ExprInfo, Elements: elements}
	}
	return x
}
