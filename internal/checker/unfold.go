package checker

import (
	"fmt"
	"strconv"
	"strings"

	"quill/internal/decider"
	"quill/internal/syntax"
	"quill/internal/types"
)

const (
	maxUnfoldRounds = 4
	maxUnfoldSteps  = 64
)

type unfoldFunction struct {
	id           DeclarationID
	name         string
	module       string
	body         syntax.Expr
	typ          types.Type
	bindings     decider.Bindings
	identities   map[string]DeclarationID
	constructors map[string]constructor
}

// unfoldEntailment adds equations for certified calls before the decider runs.
// It uses the same facts and no case split: an unknown branch adds no equation.
func (c *Checker) unfoldEntailment(demand syntax.Expr, facts []syntax.Expr) bool {
	if !c.unfoldingEnabled || c.checkingTermination {
		return decider.Entails(demand, facts, c.bindings, c.pureCall)
	}
	freshIDs := map[int]int{}
	demand = c.canonicalizeUnfoldNames(demand, c.identities, freshIDs)
	canonicalFacts := make([]syntax.Expr, len(facts))
	for i, fact := range facts {
		canonicalFacts[i] = c.canonicalizeUnfoldNames(fact, c.identities, freshIDs)
	}
	facts = canonicalFacts
	known := append([]syntax.Expr(nil), facts...)
	var exposed []syntax.Expr
	unfolded := map[string]struct{}{}
	work := &unfoldBudget{remaining: maxUnfoldSteps}
	for round := 0; round < maxUnfoldRounds; round++ {
		roots := append([]syntax.Expr{demand}, known...)
		roots = append(roots, exposed...)
		exposed = nil
		added := false
		seenThisRound := map[string]struct{}{}
		for _, root := range roots {
			walkSyntaxUntil(root, func(node syntax.Expr) bool {
				call, ok := node.(*syntax.Call)
				if !ok {
					return false
				}
				key := structuralExprKey(call, c.bindings)
				if _, done := unfolded[key]; done {
					return false
				}
				if _, seen := seenThisRound[key]; seen {
					return false
				}
				seenThisRound[key] = struct{}{}
				if !work.spend() {
					return true
				}
				definition, found := c.unfoldDefinition(call)
				if !found {
					c.reportUnfoldFailure(call)
					return false
				}
				right, expanded, discovered := c.unfoldCall(definition, call, known, work)
				exposed = append(exposed, discovered...)
				if work.exhausted {
					return true
				}
				if !expanded {
					return false
				}
				right = c.constructorTerms(right)
				unfolded[key] = struct{}{}
				known = append(known, &syntax.Binary{Operator: syntax.Equal, Left: call, Right: right})
				added = true
				return false
			})
			if work.exhausted {
				break
			}
		}
		if work.exhausted || (round == maxUnfoldRounds-1 && c.hasPendingUnfold(demand, known, exposed, unfolded, seenThisRound)) {
			work.capped = true
			break
		}
		if !added {
			if len(exposed) > 0 && round < maxUnfoldRounds-1 {
				continue
			}
			break
		}
	}
	if work.capped {
		c.unfoldCapHits++
	}
	return decider.Entails(demand, known, c.bindings, c.pureCall)
}

type unfoldBudget struct {
	remaining int
	exhausted bool
	capped    bool
}

func (b *unfoldBudget) spend() bool {
	if b.remaining == 0 {
		b.exhausted = true
		b.capped = true
		return false
	}
	b.remaining--
	return true
}

func (c *Checker) hasPendingUnfold(demand syntax.Expr, facts, exposed []syntax.Expr, unfolded, seen map[string]struct{}) bool {
	roots := append([]syntax.Expr{demand}, facts...)
	roots = append(roots, exposed...)
	for _, root := range roots {
		if walkSyntaxUntil(root, func(node syntax.Expr) bool {
			call, ok := node.(*syntax.Call)
			if !ok {
				return false
			}
			key := structuralExprKey(call, c.bindings)
			if _, done := unfolded[key]; done {
				return false
			}
			if _, tried := seen[key]; tried {
				return false
			}
			_, found := c.unfoldDefinition(call)
			return found
		}) {
			return true
		}
	}
	return false
}

func (c *Checker) unfoldDefinition(call *syntax.Call) (unfoldFunction, bool) {
	name, ok := call.Function.(*syntax.Name)
	if !ok || c.bindings[name] != 0 {
		return unfoldFunction{}, false
	}
	id, found := c.unfoldNameIDs[name.Text]
	if !found {
		id = c.identities[name.Text]
	}
	if id == (DeclarationID{}) {
		return unfoldFunction{}, false
	}
	definition, found := c.unfoldDefinitions[id]
	return definition, found
}

func (c *Checker) canonicalUnfoldName(id DeclarationID) string {
	// Source-module identity keeps an imported body's helper distinct from a
	// same-spelled declaration in the caller.
	name := "\x00unfold:" + id.Module + "\x00" + id.Name
	c.unfoldNameIDs[name] = id
	return name
}

func (c *Checker) canonicalizeUnfoldNames(expression syntax.Expr, identities map[string]DeclarationID, freshIDs map[int]int) syntax.Expr {
	definition := unfoldFunction{bindings: c.bindings, identities: identities, constructors: c.constructors}
	return c.cloneForUnfold(definition, expression, nil, freshIDs)
}

func (c *Checker) reportUnfoldFailure(call *syntax.Call) {
	if !isProofResult(c.env[c.currentBindingName]) || c.checkingTermination {
		return
	}
	name, direct := call.Function.(*syntax.Name)
	if !direct {
		return
	}
	callee := syntaxExprName(call.Function)
	if id, found := c.unfoldNameIDs[name.Text]; found {
		callee = id.Name
	}
	why := "no total definition is available"
	if c.foreignMembers[name.Text].Name != "" || c.foreignMembers[callee].Name != "" {
		why = "the call crosses a foreign boundary"
	} else if function, defined := c.localFunctionFor(name.Text); defined {
		if effect := c.effectInSourceBody(function.body); effect != "" {
			why = "its body calls " + effect + " and is not pure"
		} else if !c.pureCall(call) {
			why = "the function is effectful"
		} else {
			why = "the termination check did not accept the function"
		}
	} else if c.isCurrentParameter(name.Text) {
		why = "the callee is a local value"
	} else {
		return
	}
	span := call.Info().Span
	if span.Start.Line == 0 {
		for _, declaration := range c.currentDeclarations {
			switch d := declaration.(type) {
			case *syntax.ValueDecl:
				if d.Name == c.currentBindingName {
					span = d.Span
				}
			case *syntax.RecDecl:
				if d.Name == c.currentBindingName {
					span = d.Span
				}
			}
		}
	}
	key := fmt.Sprintf("%s:%d:%d:%s", c.file, span.Start.Offset, span.End.Offset, callee)
	if c.unfoldIssues[key] {
		return
	}
	c.unfoldIssues[key] = true
	c.report(span, callee, "cannot unfold "+callee+": "+why, nil, nil)
}

func (c *Checker) localFunctionFor(name string) (unfoldFunction, bool) {
	if function, found := c.localFunctions[name]; found {
		return function, true
	}
	if id, found := c.unfoldNameIDs[name]; found {
		for _, function := range c.localFunctions {
			if function.id == id {
				return function, true
			}
		}
	}
	return unfoldFunction{}, false
}

func (c *Checker) isCurrentParameter(name string) bool {
	for _, declaration := range c.currentDeclarations {
		var declName string
		var body syntax.Expr
		switch d := declaration.(type) {
		case *syntax.ValueDecl:
			declName, body = d.Name, d.Body
		case *syntax.RecDecl:
			declName, body = d.Name, d.Body
		}
		if declName != c.currentBindingName {
			continue
		}
		parameters, _ := functionBody(body)
		for _, parameter := range parameters {
			if parameter.Name == name {
				return true
			}
		}
	}
	return false
}

func (c *Checker) unfoldCall(definition unfoldFunction, call *syntax.Call, facts []syntax.Expr, work *unfoldBudget) (syntax.Expr, bool, []syntax.Expr) {
	parameters, body := functionBody(definition.body)
	if len(parameters) != len(call.Arguments) {
		return nil, false, nil
	}
	substitutions := map[int]syntax.Expr{}
	for i, parameter := range parameters {
		id, found := bindingInBody(definition.bindings, body, parameter.Name)
		if !found {
			continue
		}
		substitutions[id] = call.Arguments[i]
	}
	ids := map[int]int{}
	var discovered []syntax.Expr
	right, ok := c.unfoldBody(definition, body, substitutions, ids, facts, &discovered, work)
	return right, ok, discovered
}

func (c *Checker) unfoldBody(definition unfoldFunction, expression syntax.Expr, substitutions map[int]syntax.Expr, freshIDs map[int]int, facts []syntax.Expr, discovered *[]syntax.Expr, work *unfoldBudget) (syntax.Expr, bool) {
	switch n := expression.(type) {
	case *syntax.IfExpr:
		if !work.spend() {
			return nil, false
		}
		condition := c.cloneForUnfold(definition, n.Condition, substitutions, freshIDs)
		known := c.entailsWithoutUnfolding(condition, facts)
		if known {
			return c.unfoldBody(definition, n.Then, substitutions, freshIDs, facts, discovered, work)
		}
		negated := &syntax.Unary{ExprInfo: n.ExprInfo, Operator: syntax.Not, Operand: condition}
		if c.entailsWithoutUnfolding(negated, facts) {
			return c.unfoldBody(definition, n.Else, substitutions, freshIDs, facts, discovered, work)
		}
		*discovered = append(*discovered, condition)
		return nil, false
	case *syntax.MatchExpr:
		if !work.spend() {
			return nil, false
		}
		scrutinee := c.cloneForUnfold(definition, n.Value, substitutions, freshIDs)
		constructor, found := c.knownConstructor(scrutinee, facts, work)
		if work.exhausted {
			return nil, false
		}
		if !found {
			*discovered = append(*discovered, scrutinee)
			return nil, false
		}
		for _, arm := range n.Arms {
			patternName := arm.Pattern.Name
			if id := definition.identities[patternName]; id != (DeclarationID{}) {
				patternName = c.canonicalUnfoldName(id)
			}
			if arm.Pattern.Kind != syntax.ConstructorPattern || patternName != constructorName(constructor) {
				continue
			}
			branch := cloneSubstitutions(substitutions)
			for _, field := range arm.Pattern.Fields {
				value, present := constructorField(constructor, field.Name)
				if !present {
					continue
				}
				if id, ok := bindingInBody(definition.bindings, arm.Body, field.Binding.Name); ok {
					branch[id] = value
				}
			}
			return c.unfoldBody(definition, arm.Body, branch, freshIDs, facts, discovered, work)
		}
		return nil, false
	case *syntax.LetExpr:
		branch := cloneSubstitutions(substitutions)
		for _, binding := range n.Bindings {
			value, ok := c.unfoldBody(definition, binding.Value, branch, freshIDs, facts, discovered, work)
			if !ok {
				value = c.cloneForUnfold(definition, binding.Value, branch, freshIDs)
			}
			if id, found := bindingInBody(definition.bindings, n.Body, binding.Name); found {
				branch[id] = value
			}
		}
		return c.unfoldBody(definition, n.Body, branch, freshIDs, facts, discovered, work)
	case *syntax.Lambda:
		return c.cloneForUnfold(definition, expression, substitutions, freshIDs), true
	default:
		return c.cloneForUnfold(definition, expression, substitutions, freshIDs), true
	}
}

func (c *Checker) entailsWithoutUnfolding(demand syntax.Expr, facts []syntax.Expr) bool {
	demand = c.constructorTerms(demand)
	converted := make([]syntax.Expr, len(facts))
	for i, fact := range facts {
		converted[i] = c.constructorTerms(fact)
	}
	if decider.Entails(demand, converted, c.bindings, c.pureCall) {
		return true
	}
	return decider.Entails(c.expandPredicateAlias(demand), expandFacts(c, converted), c.bindings, c.pureCall)
}

func (c *Checker) knownConstructor(scrutinee syntax.Expr, facts []syntax.Expr, work *unfoldBudget) (*syntax.Construct, bool) {
	converted := make([]syntax.Expr, len(facts))
	for i, fact := range facts {
		converted[i] = c.constructorTerms(fact)
	}
	var matched *syntax.Construct
	for _, fact := range converted {
		if walkSyntaxUntil(fact, func(node syntax.Expr) bool {
			candidate, ok := node.(*syntax.Construct)
			if !ok {
				return false
			}
			if !work.spend() {
				return true
			}
			if c.entailsWithoutUnfolding(&syntax.Binary{Operator: syntax.Equal, Left: scrutinee, Right: candidate}, converted) {
				matched = candidate
				return true
			}
			return false
		}) {
			return matched, matched != nil
		}
	}
	return nil, false
}

func expandFacts(c *Checker, facts []syntax.Expr) []syntax.Expr {
	result := make([]syntax.Expr, len(facts))
	for i, fact := range facts {
		result[i] = c.expandPredicateAlias(fact)
	}
	return result
}

func functionBody(expression syntax.Expr) ([]syntax.Binding, syntax.Expr) {
	var parameters []syntax.Binding
	for {
		lambda, ok := expression.(*syntax.Lambda)
		if !ok {
			return parameters, expression
		}
		parameters = append(parameters, lambda.Parameters...)
		expression = lambda.Body
	}
}

func bindingInBody(bindings decider.Bindings, body syntax.Expr, name string) (int, bool) {
	span := body.Info().Span
	var id int
	found := false
	for occurrence, binding := range bindings {
		at := occurrence.Info().Span
		if occurrence.Text != name || at.Start.Offset < span.Start.Offset || at.End.Offset > span.End.Offset {
			continue
		}
		if !found || binding < id {
			id, found = binding, true
		}
	}
	return id, found
}

func (c *Checker) cloneForUnfold(definition unfoldFunction, expression syntax.Expr, substitutions map[int]syntax.Expr, freshIDs map[int]int) syntax.Expr {
	if expression == nil {
		return nil
	}
	switch n := expression.(type) {
	case *syntax.Name:
		if id := definition.bindings[n]; id != 0 {
			if replacement, ok := substitutions[id]; ok {
				return cloneCallerExpr(replacement, c.bindings)
			}
			if freshIDs[id] == 0 {
				c.bindingSeq++
				freshIDs[id] = c.bindingSeq
			}
			out := &syntax.Name{ExprInfo: n.ExprInfo, Text: n.Text, Kind: n.Kind}
			c.bindings[out] = freshIDs[id]
			return out
		}
		if declaration := definition.identities[n.Text]; declaration != (DeclarationID{}) {
			return &syntax.Name{ExprInfo: n.ExprInfo, Text: c.canonicalUnfoldName(declaration), Kind: n.Kind}
		}
		out := &syntax.Name{ExprInfo: n.ExprInfo, Text: n.Text, Kind: n.Kind}
		if id := definition.bindings[n]; id != 0 {
			c.bindings[out] = id
		}
		return out
	case *syntax.Literal:
		return &syntax.Literal{ExprInfo: n.ExprInfo, Kind: n.Kind, Value: n.Value}
	case *syntax.Call:
		if name, ok := n.Function.(*syntax.Name); ok {
			if con, found := definition.constructors[name.Text]; found && len(n.Arguments) == len(con.order) {
				fields := make([]syntax.PayloadField, len(n.Arguments))
				for i, argument := range n.Arguments {
					fields[i] = syntax.PayloadField{Name: con.order[i], Value: c.cloneForUnfold(definition, argument, substitutions, freshIDs)}
				}
				return &syntax.Construct{ExprInfo: n.ExprInfo, Constructor: c.cloneForUnfold(definition, name, substitutions, freshIDs), Fields: fields}
			}
		}
		arguments := make([]syntax.Expr, len(n.Arguments))
		for i, argument := range n.Arguments {
			arguments[i] = c.cloneForUnfold(definition, argument, substitutions, freshIDs)
		}
		return &syntax.Call{ExprInfo: n.ExprInfo, Function: c.cloneForUnfold(definition, n.Function, substitutions, freshIDs), Arguments: arguments}
	case *syntax.Construct:
		fields := make([]syntax.PayloadField, len(n.Fields))
		for i, field := range n.Fields {
			fields[i] = syntax.PayloadField{Span: field.Span, Name: field.Name, Value: c.cloneForUnfold(definition, field.Value, substitutions, freshIDs)}
		}
		return &syntax.Construct{ExprInfo: n.ExprInfo, Constructor: c.cloneForUnfold(definition, n.Constructor, substitutions, freshIDs), Fields: fields}
	case *syntax.RecordExpr:
		fields := make([]syntax.PayloadField, len(n.Fields))
		for i, field := range n.Fields {
			fields[i] = syntax.PayloadField{Span: field.Span, Name: field.Name, Value: c.cloneForUnfold(definition, field.Value, substitutions, freshIDs)}
		}
		return &syntax.RecordExpr{ExprInfo: n.ExprInfo, Base: c.cloneForUnfold(definition, n.Base, substitutions, freshIDs), Fields: fields}
	case *syntax.Select:
		return &syntax.Select{ExprInfo: n.ExprInfo, Value: c.cloneForUnfold(definition, n.Value, substitutions, freshIDs), Field: n.Field}
	case *syntax.Unary:
		return &syntax.Unary{ExprInfo: n.ExprInfo, Operator: n.Operator, Operand: c.cloneForUnfold(definition, n.Operand, substitutions, freshIDs)}
	case *syntax.Binary:
		return &syntax.Binary{ExprInfo: n.ExprInfo, Operator: n.Operator, Left: c.cloneForUnfold(definition, n.Left, substitutions, freshIDs), Right: c.cloneForUnfold(definition, n.Right, substitutions, freshIDs)}
	case *syntax.RangeExpr:
		return &syntax.RangeExpr{ExprInfo: n.ExprInfo, Lo: c.cloneForUnfold(definition, n.Lo, substitutions, freshIDs), Hi: c.cloneForUnfold(definition, n.Hi, substitutions, freshIDs)}
	case *syntax.Array:
		elements := make([]syntax.ArrayElement, len(n.Elements))
		for i, element := range n.Elements {
			elements[i] = syntax.ArrayElement{Value: c.cloneForUnfold(definition, element.Value, substitutions, freshIDs), Spread: element.Spread}
		}
		return &syntax.Array{ExprInfo: n.ExprInfo, Elements: elements}
	case *syntax.IfExpr:
		return &syntax.IfExpr{ExprInfo: n.ExprInfo, Condition: c.cloneForUnfold(definition, n.Condition, substitutions, freshIDs), Then: c.cloneForUnfold(definition, n.Then, substitutions, freshIDs), Else: c.cloneForUnfold(definition, n.Else, substitutions, freshIDs)}
	case *syntax.MatchExpr:
		arms := make([]syntax.Arm, len(n.Arms))
		copy(arms, n.Arms)
		for i := range arms {
			arms[i].Body = c.cloneForUnfold(definition, n.Arms[i].Body, substitutions, freshIDs)
		}
		return &syntax.MatchExpr{ExprInfo: n.ExprInfo, Value: c.cloneForUnfold(definition, n.Value, substitutions, freshIDs), Arms: arms}
	case *syntax.LetExpr:
		bindings := make([]syntax.LetBinding, len(n.Bindings))
		copy(bindings, n.Bindings)
		for i := range bindings {
			bindings[i].Value = c.cloneForUnfold(definition, n.Bindings[i].Value, substitutions, freshIDs)
		}
		return &syntax.LetExpr{ExprInfo: n.ExprInfo, Bindings: bindings, Body: c.cloneForUnfold(definition, n.Body, substitutions, freshIDs)}
	case *syntax.DoExpr:
		steps := make([]syntax.Step, len(n.Steps))
		copy(steps, n.Steps)
		for i := range steps {
			steps[i].Value = c.cloneForUnfold(definition, n.Steps[i].Value, substitutions, freshIDs)
		}
		return &syntax.DoExpr{ExprInfo: n.ExprInfo, Steps: steps}
	case *syntax.ProvideExpr:
		return &syntax.ProvideExpr{ExprInfo: n.ExprInfo, Layers: c.cloneForUnfold(definition, n.Layers, substitutions, freshIDs), Body: c.cloneForUnfold(definition, n.Body, substitutions, freshIDs)}
	default:
		return expression
	}
}

func cloneCallerExpr(expression syntax.Expr, bindings decider.Bindings) syntax.Expr {
	if name, ok := expression.(*syntax.Name); ok {
		copy := &syntax.Name{ExprInfo: name.ExprInfo, Text: name.Text, Kind: name.Kind}
		if id := bindings[name]; id != 0 {
			bindings[copy] = id
		}
		return copy
	}
	return expression
}

func cloneSubstitutions(source map[int]syntax.Expr) map[int]syntax.Expr {
	clone := make(map[int]syntax.Expr, len(source)+1)
	for id, expression := range source {
		clone[id] = expression
	}
	return clone
}

func walkSyntaxUntil(expression syntax.Expr, visit func(syntax.Expr) bool) bool {
	stack := []syntax.Expr{expression}
	for len(stack) > 0 {
		last := len(stack) - 1
		node := stack[last]
		stack = stack[:last]
		if node == nil {
			continue
		}
		if visit(node) {
			return true
		}
		children := syntaxChildren(node)
		for i := len(children) - 1; i >= 0; i-- {
			stack = append(stack, children[i])
		}
	}
	return false
}

func syntaxChildren(expression syntax.Expr) []syntax.Expr {
	var children []syntax.Expr
	add := func(child syntax.Expr) {
		if child != nil {
			children = append(children, child)
		}
	}
	switch n := expression.(type) {
	case *syntax.Lambda:
		add(n.Body)
	case *syntax.Call:
		add(n.Function)
		children = append(children, n.Arguments...)
	case *syntax.Construct:
		add(n.Constructor)
		for _, field := range n.Fields {
			add(field.Value)
		}
	case *syntax.RecordExpr:
		add(n.Base)
		for _, field := range n.Fields {
			add(field.Value)
		}
	case *syntax.Select:
		add(n.Value)
	case *syntax.Unary:
		add(n.Operand)
	case *syntax.Binary:
		add(n.Left)
		add(n.Right)
	case *syntax.RangeExpr:
		add(n.Lo)
		add(n.Hi)
	case *syntax.Array:
		for _, element := range n.Elements {
			add(element.Value)
		}
	case *syntax.IfExpr:
		add(n.Condition)
		add(n.Then)
		add(n.Else)
	case *syntax.MatchExpr:
		add(n.Value)
		for _, arm := range n.Arms {
			add(arm.Body)
		}
	case *syntax.LetExpr:
		for _, binding := range n.Bindings {
			add(binding.Value)
		}
		add(n.Body)
	case *syntax.DoExpr:
		for _, step := range n.Steps {
			add(step.Value)
		}
	case *syntax.ProvideExpr:
		add(n.Layers)
		add(n.Body)
	}
	return children
}

func structuralExprKey(expression syntax.Expr, bindings decider.Bindings) string {
	var key strings.Builder
	writeExprKey(&key, expression, bindings)
	return key.String()
}

func writeExprKey(key *strings.Builder, expression syntax.Expr, bindings decider.Bindings) {
	writeText := func(value string) {
		key.WriteString(strconv.Itoa(len(value)))
		key.WriteByte(':')
		key.WriteString(value)
	}
	switch n := expression.(type) {
	case *syntax.Name:
		key.WriteByte('n')
		key.WriteString(strconv.Itoa(bindings[n]))
		key.WriteByte(':')
		writeText(n.Text)
	case *syntax.Literal:
		key.WriteByte('l')
		key.WriteString(strconv.Itoa(int(n.Kind)))
		key.WriteByte(':')
		writeText(n.Value)
	case *syntax.Call:
		key.WriteByte('c')
		writeExprKey(key, n.Function, bindings)
		for _, argument := range n.Arguments {
			writeExprKey(key, argument, bindings)
		}
		key.WriteByte(';')
	case *syntax.Construct:
		key.WriteByte('C')
		writeExprKey(key, n.Constructor, bindings)
		writeFieldsKey(key, n.Fields, bindings)
	case *syntax.RecordExpr:
		key.WriteByte('r')
		writeExprKey(key, n.Base, bindings)
		writeFieldsKey(key, n.Fields, bindings)
	case *syntax.Select:
		key.WriteByte('s')
		writeText(n.Field)
		writeExprKey(key, n.Value, bindings)
	case *syntax.Unary:
		key.WriteByte('u')
		key.WriteString(strconv.Itoa(int(n.Operator)))
		key.WriteByte(':')
		writeExprKey(key, n.Operand, bindings)
	case *syntax.Binary:
		key.WriteByte('b')
		key.WriteString(strconv.Itoa(int(n.Operator)))
		key.WriteByte(':')
		writeExprKey(key, n.Left, bindings)
		writeExprKey(key, n.Right, bindings)
	case *syntax.RangeExpr:
		key.WriteByte('g')
		writeExprKey(key, n.Lo, bindings)
		writeExprKey(key, n.Hi, bindings)
	case *syntax.Array:
		key.WriteByte('a')
		for _, element := range n.Elements {
			key.WriteString(strconv.FormatBool(element.Spread))
			writeExprKey(key, element.Value, bindings)
		}
		key.WriteByte(';')
	case *syntax.IfExpr:
		key.WriteByte('i')
		writeExprKey(key, n.Condition, bindings)
		writeExprKey(key, n.Then, bindings)
		writeExprKey(key, n.Else, bindings)
	case *syntax.MatchExpr:
		key.WriteByte('m')
		writeExprKey(key, n.Value, bindings)
		for _, arm := range n.Arms {
			writePatternKey(key, arm.Pattern)
			writeExprKey(key, arm.Body, bindings)
		}
		key.WriteByte(';')
	case *syntax.LetExpr:
		key.WriteByte('t')
		for _, binding := range n.Bindings {
			writeText(binding.Name)
			writeExprKey(key, binding.Value, bindings)
		}
		writeExprKey(key, n.Body, bindings)
	case *syntax.DoExpr:
		key.WriteByte('d')
		for _, step := range n.Steps {
			if step.Binding != nil {
				writeText(step.Binding.Name)
			}
			writeExprKey(key, step.Value, bindings)
		}
		key.WriteByte(';')
	case *syntax.ProvideExpr:
		key.WriteByte('p')
		writeExprKey(key, n.Layers, bindings)
		writeExprKey(key, n.Body, bindings)
	default:
		key.WriteByte('?')
		key.WriteString(fmt.Sprintf("%T", expression))
	}
}

func writeFieldsKey(key *strings.Builder, fields []syntax.PayloadField, bindings decider.Bindings) {
	for _, field := range fields {
		key.WriteString(strconv.Itoa(len(field.Name)))
		key.WriteByte(':')
		key.WriteString(field.Name)
		writeExprKey(key, field.Value, bindings)
	}
	key.WriteByte(';')
}

func writePatternKey(key *strings.Builder, pattern syntax.Pattern) {
	key.WriteString(strconv.Itoa(int(pattern.Kind)))
	key.WriteByte(':')
	key.WriteString(pattern.Name)
	key.WriteByte(':')
	if pattern.Binding != nil {
		key.WriteString(pattern.Binding.Name)
	}
	for _, field := range pattern.Fields {
		key.WriteString(field.Name)
		key.WriteByte('=')
		key.WriteString(field.Binding.Name)
	}
	for _, element := range pattern.Elements {
		writePatternKey(key, element)
	}
	key.WriteByte(';')
}

func constructorName(construct *syntax.Construct) string {
	name, _ := construct.Constructor.(*syntax.Name)
	if name == nil {
		return ""
	}
	return name.Text
}

func constructorField(construct *syntax.Construct, name string) (syntax.Expr, bool) {
	for _, field := range construct.Fields {
		if field.Name == name {
			return field.Value, true
		}
	}
	return nil, false
}

func (c *Checker) unfoldableType(t types.Type) bool {
	if !c.pureType(t) || isProofResult(t) {
		return false
	}
	return true
}

func (c *Checker) pureType(t types.Type) bool {
	for {
		function, ok := c.u.Resolve(t).(types.Func)
		if !ok {
			break
		}
		t = function.Result()
	}
	_, _, _, effectful := types.EffectParts(c.u.Resolve(t))
	return !effectful
}
