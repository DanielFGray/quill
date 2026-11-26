package checker

import (
	"fmt"
	"slices"
	"sort"
	"strings"

	"quill/internal/syntax"
	"quill/internal/types"
)

func (c *Checker) check(file *syntax.File) (*Program, []Diagnostic) {
	// Core declarations precede user declarations. Core names are reserved except
	// for the core values that support local shadowing. The prelude is not merged:
	// a file that imports it binds its names through the import.
	withCore := *file
	withCore.Declarations = append(slices.Clone(c.core), file.Declarations...)
	withCore.Unions = append(slices.Clone(c.coreUnions), file.Unions...)
	file = &withCore
	c.source = file.Source
	c.currentDeclarations = file.Declarations
	c.collectDeclarations(file.Declarations[len(c.core):])
	c.declareBodilessMembers(file.Declarations[len(c.core):])
	// An alias makes its parameters rigid inside the value unions it writes, so the
	// unions are known before aliases are collected and bound after.
	c.state.pendingUnions = map[string]syntax.Union{}
	c.state.unionHoles = map[string]bool{}
	c.scope.moduleNames[c.file] = syntax.SelfName
	for _, u := range file.Unions {
		if name, ok := variableOf(u.Result); ok {
			c.state.unionHoles[name] = true
		}
		if v, value := u.Result.(types.Var); value {
			c.state.pendingUnions[v.Name] = u
		}
	}
	for _, declaration := range file.Declarations {
		if alias, ok := declaration.(*syntax.AliasDecl); ok {
			c.collectAlias(alias)
		}
		if predicate, ok := declaration.(*syntax.PredicateAliasDecl); ok {
			c.collectPredicateAlias(predicate)
			c.validateIntPredicate(predicate.Body, predicate.Span)
		}
		if fact, ok := declaration.(*syntax.FactDecl); ok {
			c.collectFact(fact)
		}
	}
	c.qualifyFactBodies()
	for _, declaration := range file.Declarations {
		if d, ok := declaration.(*syntax.RefinedDecl); ok {
			c.registerRefinement(d.Name, refinementInfo{base: d.Base, binder: d.Binder, predicate: d.Predicate, span: d.Span})
		}
	}
	// Elaborate written types after all declaration identities are in scope.
	for _, d := range file.Declarations {
		origin := c.declarationOrigin(d)
		switch d := d.(type) {
		case *syntax.TypeDecl:
			seenParams := map[string]bool{}
			for _, p := range d.Params {
				if seenParams[p.Name] {
					c.report(d.Span, p.Name, "S12: duplicate type parameter", nil, nil)
				}
				seenParams[p.Name] = true
			}
			for _, ctor := range d.Constructors {
				seenFields := map[string]bool{}
				for _, field := range ctor.Fields {
					if seenFields[field.Name] {
						c.report(field.Span, field.Name, "S12: duplicate label", nil, nil)
					}
					seenFields[field.Name] = true
				}
			}
		case *syntax.ErrorDecl:
			seenFields := map[string]bool{}
			for _, field := range d.Fields {
				if seenFields[field.Name] {
					c.report(field.Span, field.Name, "S12: duplicate label", nil, nil)
				}
				seenFields[field.Name] = true
			}
		case *syntax.AliasDecl:
			seenParams := map[string]bool{}
			for _, p := range d.Params {
				if seenParams[p.Name] {
					c.report(d.Span, p.Name, "S12: duplicate type parameter", nil, nil)
				}
				seenParams[p.Name] = true
			}
		case *syntax.PredicateAliasDecl:
			seenParams := map[string]bool{}
			for _, name := range d.Params {
				if seenParams[name] {
					c.report(d.Span, name, "S12: duplicate predicate parameter", nil, nil)
				}
				seenParams[name] = true
			}
		case *syntax.FactDecl:
			seenParams := map[string]bool{}
			for _, name := range d.Params {
				if seenParams[name] {
					c.report(d.Span, name, "S12: duplicate predicate parameter", nil, nil)
				}
				seenParams[name] = true
			}
		case *syntax.RefinedDecl:
			seenParams := map[string]bool{}
			for _, p := range d.Params {
				if seenParams[p.Name] {
					c.report(d.Span, p.Name, "S12: duplicate type parameter", nil, nil)
				}
				seenParams[p.Name] = true
			}
			base := c.expandAliases(d.Base)
			c.registerRefinement(d.Name, refinementInfo{base: base, binder: d.Binder, predicate: d.Predicate, span: d.Span})
			c.define(d.Name).typ = refinedNamespace(c.file, d.Name, base)
		case *syntax.ValueDecl:
			if d.Type != nil {
				c.rememberWrittenAliases(d.Name, d.Type)
			}
			c.ownFor(d.Name).unfold = &unfoldDeclaration{body: d.Body, constrained: len(d.Constraints) > 0}
		case *syntax.RecDecl:
			if d.Type != nil {
				c.rememberWrittenAliases(d.Name, d.Type)
			}
			c.ownFor(d.Name).unfold = &unfoldDeclaration{body: d.Body, constrained: len(d.Constraints) > 0}
		case *syntax.MainDecl:
			c.rememberWrittenAliases("main", d.Type)
		case *syntax.ServiceDecl:
			serviceType := c.expandAliases(d.Type)
			_, valid := serviceSurface(serviceType)
			if !valid {
				c.report(d.Span, d.Name, "S9: service surface must be a record of function methods", nil, nil)
				continue
			}
			c.services[d.Name] = serviceInfo{defaultLayer: d.Default, typ: serviceType, span: d.Span}
		case *syntax.TypeSig:
			own := c.ownFor(d.Name)
			own.signature = d.Type
			own.assumed = own.assumed || d.Assume
			c.rememberWrittenAliases(d.Name, d.Type)
			own.predicates = c.elaboratePredicates(syntaxPredicates(d.Constraints))
			own.public = own.public || d.Public
		case *syntax.ImportDecl:
			// CheckAll resolves imports before checking declarations.
		case *syntax.ForeignDecl:
			// Type members only: value signatures expand after inferParamKinds so
			// inferred row parameter kinds govern Instantiation (design.md#protocols).
			if !c.isCoreDecl(d) {
				c.foreign = append(c.foreign, c.collectForeignTypes(d, origin)...)
			}
		case *syntax.ProtocolDecl:
			c.protocols[c.scope.id(d.Name)] = c.prepareProtocol(d)
		case *syntax.ImplementDecl:
			// Implementations do not introduce value names. Their semantic
			// validation runs after protocol and type declarations are collected.
		}
	}
	c.inferParamKinds(file.Declarations)
	for _, d := range file.Declarations {
		fd, ok := d.(*syntax.ForeignDecl)
		if !ok || c.isCoreDecl(fd) {
			continue
		}
		c.foreign = append(c.foreign, c.bindForeignValues(fd, c.declarationOrigin(fd))...)
	}
	c.checkAliasCycles()
	for _, name := range signedNames(file.Declarations) {
		own := c.own(name)
		own.signature = c.valueSlotRows(c.expandAliases(own.signature))
		// Every signature the file keeps has a declaration of the file: a value, or a
		// pub member with no body. A private signature with no value was refused, and
		// its scheme goes nowhere, so it never retypes an imported or core name.
		if c.scope.id(name).Module == c.file {
			c.define(name).scheme = &types.Qualified{Type: own.signature, Predicates: own.predicates}
		}
	}
	for _, signature := range bodilessSignatures(file.Declarations[len(c.core):]) {
		if signature.Public {
			c.define(signature.Name).typ = c.own(signature.Name).signature
		}
	}
	c.validateProtocols(file.Declarations)
	for _, d := range file.Declarations {
		switch d := d.(type) {
		case *syntax.TypeDecl:
			// The inferred params, not the parser's, state the kind of each
			// parameter: a row parameter is rigid as a RowVar so its kind and
			// lacks-set survive quantification (design.md#protocols).
			owner := c.scope.id(d.Name)
			params := c.typeParams[owner]
			con := c.namedConstructor(d.Name)
			app := types.Apply{Con: con}
			if len(params) > 0 {
				app.Args = make([]types.Type, len(params))
				for i, p := range params {
					if p.Row {
						app.Args[i] = c.u.Skolem(rigidParamName(owner, p.Name), true, nil)
						continue
					}
					app.Args[i] = c.u.Skolem(rigidParamName(owner, p.Name), false, nil)
				}
			}
			members := make([]string, 0, len(d.Constructors))
			for ordinal, ctor := range d.Constructors {
				fields := map[string]types.Type{}
				for _, f := range ctor.Fields {
					fields[f.Name] = c.rigid(c.expandAliases(f.Type), owner, params)
				}
				ct := types.Type(app)
				if len(ctor.Fields) > 0 {
					entries := make([]types.Entry, 0, len(ctor.Fields))
					for _, f := range ctor.Fields {
						entries = append(entries, types.Entry{Label: f.Name, Type: fields[f.Name]})
					}
					ct = types.Function([]types.Type{types.Record(types.Row(entries...))}, ct)
				}
				c.setConstructor(c.scope.id(ctor.Name), constructor{typ: ct, fields: fields, order: fieldOrder(ctor.Fields), parent: c.scope.id(d.Name), ordinal: ordinal, opaque: d.Opaque, repr: typeRepresentation(d)})
				c.define(ctor.Name).typ = ct
				members = append(members, ctor.Name)
			}
			c.declareCases(constructorID(app.Con), members)
		case *syntax.ErrorDecl:
			fields := map[string]types.Type{}
			for _, f := range d.Fields {
				fields[f.Name] = c.expandAliases(f.Type)
			}
			errType := types.Type(types.Apply{Con: c.namedConstructor(d.Name)})
			if len(d.Fields) > 0 {
				entries := []types.Entry{}
				for _, f := range d.Fields {
					entries = append(entries, types.Entry{Label: f.Name, Type: fields[f.Name]})
				}
				errType = types.Function([]types.Type{types.Record(types.Row(entries...))}, errType)
			}
			c.setConstructor(c.scope.id(d.Name), constructor{typ: errType, fields: fields, order: fieldOrder(d.Fields), parent: c.scope.id(d.Name), repr: types.TaggedObject})
			c.define(d.Name).typ = errType
			c.declareCases(c.scope.id(d.Name), []string{d.Name})
		}
	}
	// S11 and the row portion of S12 are checked while their source declaration
	// still identifies the scope in which type parameters are bound.
	for _, d := range file.Declarations {
		switch d := d.(type) {
		case *syntax.TypeDecl:
			for _, ctor := range d.Constructors {
				for _, f := range ctor.Fields {
					c.validateType(f.Type, d.Span)
				}
			}
		case *syntax.ErrorDecl:
			for _, f := range d.Fields {
				c.validateType(f.Type, d.Span)
			}
		case *syntax.ValueDecl:
			if d.Type != nil {
				c.validateType(d.Type, d.Span)
			}
		case *syntax.RecDecl:
			if d.Type != nil {
				c.validateType(d.Type, d.Span)
			}
		case *syntax.MainDecl:
			c.validateType(d.Type, d.Span)
		case *syntax.TypeSig:
			c.validateType(d.Type, d.Span)
		case *syntax.AliasDecl:
			c.validateTypeIn(d.Target, d.Span, aliasValueScope(d.Params))
		case *syntax.RefinedDecl:
			c.validateType(d.Base, d.Span)
		case *syntax.ServiceDecl:
			c.validateType(d.Type, d.Span)
			if methods, ok := serviceSurface(c.expandAliases(d.Type)); ok {
				for _, method := range methods {
					c.checkResultFacts(d.Span, d.Name+"."+method.Label, method.Type)
				}
			}
		case *syntax.ForeignDecl:
			for _, member := range d.Members {
				c.checkForeignMember(d, member)
			}
		}
	}
	c.validateProtocolConstraintKinds(file.Declarations)
	for _, u := range file.Unions {
		seen := map[string]bool{}
		for _, member := range u.Members {
			if app, ok := member.(types.Apply); ok {
				c.validateType(app, u.Span)
				label := c.declaredName(app.Con.Name)
				if seen[label] {
					c.report(u.Span, app.Con.Name, "S12: duplicate union label", nil, nil)
				}
				seen[label] = true
			}
		}
	}
	// Mark mutable-producing bindings before inference so forward references share
	// the eventual binding's type variables too.
	c.markMutableCandidates(file)
	// Bind every value before inference so declarations can refer forward.
	declarationSpans := map[string]syntax.Span{}
	for _, d := range file.Declarations {
		switch d := d.(type) {
		case *syntax.ValueDecl:
			declarationSpans[d.Name] = d.Span
			t := d.Type
			if t == nil {
				t = c.freshType()
			}
			if sig := c.signatureOf(d.Name); sig != nil {
				t = sig
			}
			c.define(d.Name).typ = c.expandAliases(t)
		case *syntax.RecDecl:
			declarationSpans[d.Name] = d.Span
			t := d.Type
			if t == nil {
				t = c.freshType()
			}
			if sig := c.signatureOf(d.Name); sig != nil {
				t = sig
			}
			c.define(d.Name).typ = c.expandAliases(t)
		case *syntax.MainDecl:
			declarationSpans["main"] = d.Span
			c.define("main").typ = c.expandAliases(d.Type)
		}
	}
	// Every value is bound, so a predicate may call any of them. A signature's
	// precondition is typed once here, before any caller is checked.
	for _, d := range file.Declarations {
		if sig, ok := d.(*syntax.TypeSig); ok {
			own := c.own(sig.Name)
			predicates := own.predicates
			typed := c.typeSignaturePredicate(types.Qualified{Type: own.signature, Predicates: predicates}, sig.Span)
			own.signature = typed
			if signed := c.objectOf(sig.Name); signed != nil && c.scope.id(sig.Name).Module == c.file {
				signed.scheme = &types.Qualified{Type: typed, Predicates: predicates}
				if signed.typ != nil {
					signed.typ = c.expandAliases(typed)
				}
			}
		}
	}
	// Deferred union syntax is checked before declarations consume its type variables.
	for _, u := range file.Unions {
		if v, value := u.Result.(types.Var); value {
			c.bindValueUnion(v.Name)
			continue
		}
		var names []string
		var cases []types.Type
		var tail types.Type = types.RowEmpty{}
		rowVars := 0
		valid := true
		for _, m := range u.Members {
			switch x := m.(type) {
			case types.Apply:
				names = append(names, x.Con.Name)
			case types.Var:
				// In a row slot, a bare variable is a case when its other uses make it
				// a plain type, and a row tail when they make it a row
				// (design.md#one-row-variable-per-union). valueUnion reads a * slot.
				// An unconstrained variable (no other use) defaults to the tail.
				switch c.u.KindOfVariable(x) {
				case "*":
					cases = append(cases, x)
				default:
					rowVars++
					if rowVars > 1 {
						valid = false
					}
					tail = types.RowVar{Name: x.Name, Level: x.Level}
				}
			case types.RowVar:
				rowVars++
				if rowVars > 1 {
					valid = false
				}
				tail = x
			default:
				valid = false
			}
		}
		for i, name := range names {
			if _, ok := c.constructorNamed(name); !ok {
				valid = false
			}
			for _, prior := range names[:i] {
				if c.declaredName(prior) == c.declaredName(name) {
					valid = false
				}
			}
		}
		if !valid {
			c.report(u.Span, "S13", "union members must be named cases or one row variable", nil, nil)
		}
		c.unify(u.Span, "S13", u.Result, c.makeUnion(names, cases, tail))
	}
	// A service surface is read by other modules, so it carries its bound unions.
	for label, service := range c.services {
		service.typ = c.u.Resolve(service.typ)
		c.services[label] = service
	}
	program := &Program{ModulePath: c.file, Modules: c.scope.moduleNames, Foreign: c.resolvedForeign(), foreignTrusted: c.foreignTrusted, Refinements: map[string]Refinement{}, BodilessFacts: map[FactKey]bool{}, dataShape: c.dataShape}
	for key, fact := range c.allFacts {
		if fact.body == nil {
			program.BodilessFacts[key] = true
		}
	}
	// Values are inferred in dependency order, then listed in source order.
	checked := map[int]Binding{}
	typingOrder, hazardOrder, hazardCycles := c.valueOrders(file.Declarations)
	typingOrder, selfAt, late := c.selfOrder(file.Declarations, typingOrder)
	program.Order = hazardOrder
	c.totality.recordGroups(hazardOrder)
	for _, cycle := range hazardCycles {
		c.report(declarationSpans[cycle[0]], cycle[0], "S17: eager value cycle: "+strings.Join(cycle, " -> "), nil, nil)
	}
	for g, group := range typingOrder {
		if g == selfAt {
			c.resolveSelf(file, checked, late)
		}
		// Inside a group a member without a signature is still being inferred, so a
		// use must share its type rather than instantiate a copy of a free variable.
		for _, i := range group {
			if name, _, _ := valueDeclName(file.Declarations[i]); c.signatureOf(name) == nil {
				c.state.open[name] = true
			}
		}
		for _, i := range group {
			name, _, _ := valueDeclName(file.Declarations[i])
			c.state.typingOverLabel = c.state.overLabel[name]
			checked[i] = c.checkValue(file.Declarations[i])
			c.state.typingOverLabel = false
		}
		c.finishRecursiveConstraints(group, file.Declarations, checked)
		clear(c.state.open)
	}
	// A predicate reads the module's values, so it is typed once every value has its type.
	for _, d := range file.Declarations {
		refined, ok := d.(*syntax.RefinedDecl)
		if !ok {
			continue
		}
		c.checkRefinedDecl(refined)
		info, _ := c.refinementNamed(refined.Name)
		if info.checked != nil {
			c.resolveTypes(info.checked, c.u.Resolver())
		}
		program.RefinedTypes = append(program.RefinedTypes, RefinedType{Name: refined.Name, Base: info.base, Binder: info.binder, Predicate: info.checked})
		program.Refinements[refined.Name] = Refinement{Module: c.file, Text: info.text}
	}
	c.checkPredicateCycles(file.Declarations)
	program.Bindings = nil
	for i, d := range file.Declarations {
		switch d.(type) {
		case *syntax.ServiceDecl:
		case *syntax.ValueDecl, *syntax.RecDecl:
			program.Bindings = append(program.Bindings, checked[i])
		case *syntax.MainDecl:
			b := checked[i]
			program.Main = &b
		case *syntax.BuildStepDecl:
			program.BuildSteps = append(program.BuildSteps, checked[i])
		}
	}
	for i := range program.Bindings {
		b := &program.Bindings[i]
		b.Dictionaries = normalizePredicates(c.u, b.Dictionaries)
		c.resolveTypes(b.Value, c.u.Resolver())
		c.elaborateDictionaries(b.Value, b.Dictionaries)
	}
	for i := range program.BuildSteps {
		c.resolveTypes(program.BuildSteps[i].Value, c.u.Resolver())
		c.elaborateDictionaries(program.BuildSteps[i].Value, nil)
	}
	c.state.members = c.inferMembers(file.Declarations[len(c.core):])
	// Implementation methods use the same finalized top-level schemes as other
	// bodies. Checking them before values are inferred leaves constrained aliases
	// without their predicates in scope.
	program.Implementations = c.checkImplementationMethods(file.Declarations)
	// The implementations' fact bodies are typed by now, so a fact an implementation
	// expands carries the operand types the emitter needs.
	for i := range program.Bindings {
		program.Bindings[i].Requires = c.checkedRequires(program.Bindings[i])
		program.Bindings[i].Clause = c.checkedClause(program.Bindings[i], program.BodilessFacts)
		_, program.Bindings[i].Lemma = c.lemmaPredicate(program.Bindings[i])
	}
	program.PrimitiveFacts = c.primitiveFacts()
	program.InlineTests = c.checkedInlineTests(program)
	c.auditResidualTypes(file, program)
	c.auditBounded(file, program)
	c.auditStacksafe(file, program)
	c.auditHostFields(program)
	c.auditTotality(program)
	c.composeBuild(program, file)
	// A test reads its own module as an importer does, so the module's label and
	// default layer are known before any test is typed (design.md#test-is-an-effect).
	program.label = c.labelOfModule(file, program)
	c.importOwnLabel(program.label)
	// Tests come after the production audits, so a test body cannot be the use
	// that decides a production type the audit should have reported.
	for _, d := range file.Declarations {
		if test, ok := d.(*syntax.TestDecl); ok {
			program.Tests = append(program.Tests, c.checkTest(test))
		}
	}
	c.refuseUnreadKeys(program)
	c.settleRuns(program)
	c.rangePositions(program)
	for i := range program.Implementations {
		for j := range program.Implementations[i].Methods {
			method := &program.Implementations[i].Methods[j]
			c.resolveTypes(method.Value, c.u.Resolver())
			method.Type = c.u.Resolve(method.Type)
			for k, predicate := range method.Dictionaries {
				method.Dictionaries[k] = resolvePredicate(c.u.Resolve, predicate)
			}
			c.elaborateDictionaries(method.Value, method.Dictionaries)
		}
	}
	// The instance rule reads the dictionaries these bodies hold, so it follows their elaboration.
	c.auditStacksafeInstances(program)
	for i := range program.Tests {
		if program.Tests[i].Value == nil {
			continue
		}
		c.resolveTypes(program.Tests[i].Value, c.u.Resolver())
		c.elaborateDictionaries(program.Tests[i].Value, nil)
	}
	c.auditLemmaReferences(program)
	c.refuseNonEffectMembers(file)
	c.refuseSelfWithoutMembers(file, late)
	c.refuseLayerExport(file)
	c.refuseCallsWithoutDefault(file.Declarations[len(c.core):])
	c.refuseBuildOverLabel(file.Declarations[len(c.core):])
	defaultSpecs, defaultFor := c.serviceLayerSpecs(program.Bindings)
	mainRequirements := []string{}
	mainSpan := syntax.Span{}
	if program.Main != nil {
		c.resolveTypes(program.Main.Value, c.u.Resolver())
		c.elaborateDictionaries(program.Main.Value, nil)
		mainSpan = program.Main.Value.Info().Span
		if requirements, _, _, ok := types.EffectParts(c.u.Resolve(program.Main.Type)); ok {
			entries, _, _ := c.recordShape(mainSpan, "main services", requirements)
			for _, entry := range entries {
				mainRequirements = append(mainRequirements, entry.Label)
			}
		}
	}
	program.DefaultLayers = c.checkDefaultLayers(defaultSpecs, defaultFor, mainSpan)
	c.refuseHostDefaultsInTests(program)
	if program.Main != nil {
		if _, errRow, _, ok := types.EffectParts(c.u.Resolve(program.Main.Type)); ok && !types.Equal(c.u.Resolve(errRow), types.RowEmpty{}) {
			c.report(mainSpan, "main", "S4: main leaves a typed error unhandled: "+c.print(c.u.Resolve(errRow)), c.u.Resolve(errRow), types.RowEmpty{})
		}
		if errors := c.defaultBuildErrors(mainSpan, mainRequirements, program.DefaultLayers); !types.Equal(errors, types.RowEmpty{}) {
			c.report(mainSpan, "main", "S4: main builds a default that can fail with "+c.print(errors)+"; provide the module inside a match that handles the error (design.md#build-failure)", errors, types.RowEmpty{})
		}
	}
	program.HostServices = c.hostContract(mainRequirements, defaultFor, program.DefaultLayers, mainSpan)
	c.solveQualifiers()
	// Every body is inferred and every type is solved, so a call's purity is final.
	c.dischargeDemands()
	c.settlePreconditions()
	if len(c.demands) != 0 {
		panic("checker: a requires demand was queued after the module's demands were discharged")
	}
	program.Obligations = sortedObligations(c.obligations)
	return program, c.diagnostics
}

// checkTest infers one test body against Effect<R, E, unit> (S24). The test builds the
// defaults its R holds, so R stays open here, and refuseHostDefaultsInTests reads it
// once every default is known. A test reads its own module as an importer does: a
// call of a pub member reads the module's label, as in a value over the label, so
// the module's default is one more default the test builds or a provide supplies
// (design.md#test-is-an-effect).
func (c *Checker) checkTest(d *syntax.TestDecl) Test {
	c.state.activePredicates = nil
	t := types.EffectOf(types.Record(c.freshRow()), c.freshRow(), types.Unit)
	c.state.currentBindingName = d.Name
	c.state.typingTest, c.state.typingOverLabel = true, true
	e := c.infer(d.Body, nil, t)
	c.state.typingTest, c.state.typingOverLabel = false, false
	c.state.currentBindingName = ""
	c.flow(d.Span, d.Name, t, e.Info().Type, d.Body)
	c.defaultFieldConstraints()
	c.closeEffects(d.Span, d.Name, t)
	c.solveQualifiers()
	if unresolved := c.resolvePredicates(c.state.activePredicates, d.Span); len(unresolved) > 0 {
		c.report(d.Span, d.Name, "protocol: test has unresolved constraint "+c.constraintDisplay(unresolved[0]), nil, nil)
	}
	return Test{Name: d.Name, Span: d.Span, Type: c.u.Resolve(t), Value: e}
}

// hostContract is what main still needs after every provide around it and
// every declaration default: the labels the embedding program must pass when it
// runs main (design.md#host-contract). main builds each default it reaches at the run root, so the
// needs of a default main reaches are in the contract too, and the walk follows
// them to the label that supplies each one.
func (c *Checker) hostContract(mainRequirements []string, defaultFor map[string]string, layers []Layer, mainSpan syntax.Span) []HostService {
	defaultNeeds := map[string][]LayerService{}
	for _, layer := range layers {
		for _, provided := range layer.Provides {
			defaultNeeds[provided.Label] = layer.Needs
		}
	}
	contract := []HostService{}
	seen := map[string]bool{}
	pending := append([]string(nil), mainRequirements...)
	for len(pending) > 0 {
		label := pending[0]
		pending = pending[1:]
		if seen[label] {
			continue
		}
		seen[label] = true
		if _, defaulted := defaultFor[label]; defaulted {
			pending = append(pending, labelsOf(defaultNeeds[label])...)
			continue
		}
		service, declared := c.services[label]
		if !declared {
			// Nothing supplies this label and no declaration gives it a surface, so
			// the host cannot pass one either.
			c.report(mainSpan, label, "S18: undeclared service "+label+" at main", nil, nil)
			continue
		}
		if methods, valid := serviceSurface(service.typ); valid {
			contract = append(contract, HostService{Label: label, Methods: methods})
		}
	}
	sort.Slice(contract, func(i, j int) bool { return contract[i].Label < contract[j].Label })
	return contract
}

func labelsOf(services []LayerService) []string {
	labels := make([]string, len(services))
	for i, service := range services {
		labels[i] = service.Label
	}
	return labels
}

// checkValue infers one value, let rec or main declaration against its
// signature when it has one.
func (c *Checker) checkValue(decl syntax.Decl) Binding {
	c.state.activePredicates = nil
	if step, ok := decl.(*syntax.BuildStepDecl); ok {
		return c.checkBuildStep(step)
	}
	if m, ok := decl.(*syntax.MainDecl); ok {
		mainObject := c.define("main")
		mainObject.typ = c.expandAliases(m.Type)
		c.state.currentBindingName = "main"
		e := c.infer(m.Body, nil, mainObject.typ)
		c.state.currentBindingName = ""
		if !c.flow(m.Span, "main", mainObject.typ, e.Info().Type, m.Body) {
			c.retainWrittenAliases("main")
		}
		c.defaultFieldConstraints()
		c.closeEffects(m.Span, "main", mainObject.typ)
		c.solveQualifiers()
		t := c.u.Resolve(mainObject.typ)
		if unresolved := c.resolvePredicates(c.state.activePredicates, m.Span); len(unresolved) > 0 {
			c.report(m.Span, "main", "protocol: main has unresolved constraint "+c.constraintDisplay(unresolved[0]), nil, nil)
		}
		if _, _, _, ok := types.EffectParts(t); !ok {
			c.report(m.Span, "main", "S4: main must have an Effect type", t, nil)
		}
		return Binding{Name: "main", Type: t, Value: e}
	}
	var (
		span   syntax.Span
		name   string
		public bool
		t      types.Type
		body   syntax.Expr
	)
	switch d := decl.(type) {
	case *syntax.ValueDecl:
		span, name, public, t, body = d.Span, d.Name, d.Public, d.Type, d.Body
	case *syntax.RecDecl:
		span, name, public, t, body = d.Span, d.Name, d.Public, d.Type, d.Body
	}
	if t == nil {
		t, _ = c.valueType(name)
	}
	// Every value of the file has its own declaration, which holds at least its body.
	own := c.own(name)
	if own.signature != nil {
		t = own.signature
	}
	// Declared types name refinements through their constructors; expand them
	// here so inference meets Refined, not the unexpanded application.
	t = c.expandAliases(t)
	var e Expr
	check := func() {
		c.state.currentBindingName = name
		e = c.infer(body, nil, t)
		c.state.currentBindingName = ""
		// A mismatch against the binding's annotation marks the value, not the
		// whole declaration, and names the binding the way a call names its argument.
		bodySpan := body.Info().Span
		diagnosticStart := len(c.diagnostics)
		if !c.flow(bodySpan, name, t, e.Info().Type, body) {
			expr := c.sourceSlice(bodySpan)
			if expr == "" {
				expr = "this value"
			}
			sentence := fmt.Sprintf("%s is declared %s, but %s has type %s", name,
				c.u.PrintDeclared(t), expr, c.u.PrintDeclared(e.Info().Type))
			c.rewriteMismatch(diagnosticStart, bodySpan, sentence)
			if label := c.writtenServiceSurface(t); label != "" && diagnosticStart < len(c.diagnostics) && strings.Contains(c.diagnostics[diagnosticStart].Message, "stands for any type") {
				c.diagnostics[diagnosticStart].Message += "\nwrite { " + label + " } for the declared surface of the service " + label + ": a surface written out in a signature cannot name the type variables of its members"
			}
			c.retainWrittenAliases(name)
		}
		c.defaultFieldConstraints()
	}
	declared := own.predicates
	if len(declared) == 0 {
		switch declaration := decl.(type) {
		case *syntax.ValueDecl:
			declared = syntaxPredicates(declaration.Constraints)
		case *syntax.RecDecl:
			declared = syntaxPredicates(declaration.Constraints)
		}
	}
	declared = c.elaboratePredicates(declared)
	c.checkFactSelection(span, name, t, declared)
	hasSignature := own.signature != nil || len(declared) > 0 || hasExplicitBindingType(decl)
	var resolved []types.Predicate
	solve := func() {
		// The solve runs inside the assumption, so a demand it decides may take a declared
		// refinement as stated (holds).
		c.checkAssumed(name, span, body, t, func() { check(); c.solveQualifiers() })
		declared = c.resolvePredicates(declared, span)
		if hasSignature {
			// A declared constraint fixes the output of the same operator at the same
			// operands, so a use inside the body, such as the inner `+` of
			// `(n + m) % m`, takes its output from it.
			c.improvePredicates(slices.Concat(declared, c.state.activePredicates), span)
		}
		resolved = c.resolvePredicates(c.state.activePredicates, span)
		if hasSignature {
			for _, predicate := range resolved {
				if !c.predicateEntailed(declared, predicate) {
					c.report(span, name, c.constraintDiagnostic("missing constraint", predicate), nil, nil)
				}
			}
		}
	}
	// Only a written type holds variables the caller chooses; an unwritten one is
	// a placeholder that inference fills. The written variables stay rigid until
	// the constraints are solved, because solving a constraint can bind a type
	// variable as surely as the body can.
	if hasSignature {
		c.u.Rigidly(types.Qualified{Type: t, Predicates: declared}, solve)
	} else {
		if _, isFunction := body.(*syntax.Lambda); isFunction {
			c.state.recursiveDemand = &types.Precondition{}
		}
		solve()
	}
	c.simplifyEffects(span, name, t, append(slices.Clip(declared), resolved...))
	t = c.u.Resolve(t)
	if !hasSignature {
		t = c.inferPrecondition(name, body, t, resolved)
	}
	constraints := resolved
	if hasSignature {
		for _, predicate := range declared {
			if c.predicateHasAmbiguousVariable(predicate, t, declared) {
				c.report(span, name, c.constraintDiagnostic("ambiguous constraint", predicate), nil, nil)
			}
		}
		constraints = declared
	} else if len(resolved) > 0 {
		if _, function := body.(*syntax.Lambda); !function {
			c.report(span, name, "protocol: value binding has unresolved constraint "+c.constraintDisplay(resolved[0])+"; add a signature or parameter", nil, nil)
		}
		for _, predicate := range resolved {
			if c.predicateHasAmbiguousVariable(predicate, t, resolved) {
				c.report(span, name, c.constraintDiagnostic("ambiguous constraint", predicate), nil, nil)
			}
		}
	}
	// A written type cannot say Host, so a body that returns a Host value would drop the
	// mark at the annotation (design.md#foreign-host-type).
	if body := c.u.Resolve(e.Info().Type); types.ContainsHost(body) {
		t = types.CarryHost(t, body)
	}
	c.define(name).typ = t
	c.define(name).monomorphic = containsMutableType(t)
	c.define(name).scheme = &types.Qualified{Type: t, Predicates: append(slices.Clip(constraints), c.distinctPredicates(t)...)}
	return Binding{Name: name, Type: t, Value: e, Public: public || own.public, Dictionaries: constraints, Requires: c.expandedRequires(t, e)}
}

// expandedRequires is the `requires` predicate of a function type with its
// predicate aliases expanded, or nil for a type with no demand.
// expandedRequires is the binding's requires clause after alias expansion. A
// lambda body checked against the signature supplies the clause the checker
// inferred, whose comparisons carry their operand types; any other body keeps the
// parsed clause, whose comparisons carry none.
func (c *Checker) expandedRequires(t types.Type, e Expr) types.PredicateExpr {
	function, ok := c.u.Head(t).(types.Func)
	if !ok || function.Precondition() == nil {
		return nil
	}
	if lambda, isLambda := e.(*Lambda); isLambda && lambda.Requires != nil {
		return lambda.Requires
	}
	return c.expandPredicateAliasExpr(function.Precondition().Predicate)
}

// signedNames lists each name a signature among the declarations names, once, in
// the order of its first signature.
func signedNames(declarations []syntax.Decl) []string {
	var names []string
	seen := map[string]bool{}
	for _, declaration := range declarations {
		if signature, ok := declaration.(*syntax.TypeSig); ok && !seen[signature.Name] {
			seen[signature.Name] = true
			names = append(names, signature.Name)
		}
	}
	return names
}

func hasExplicitBindingType(declaration syntax.Decl) bool {
	switch declaration := declaration.(type) {
	case *syntax.ValueDecl:
		return declaration.Type != nil
	case *syntax.RecDecl:
		return declaration.Type != nil
	default:
		return false
	}
}

// auditResidualTypes flags a value-restricted binding whose type still holds a
// free variable at the end of checking. Value restriction forbids generalizing
// a type that contains Ref or Map, so such a variable must be pinned by an
// annotation or by a use; one that survives is a type the author left
// undetermined (design.md#no-silent-casts keeps the rule one rule: every slice
// widens accepted programs, never the other way). A pure binding is
// generalizable and needs no annotation.
func (c *Checker) auditResidualTypes(file *syntax.File, program *Program) {
	spans := make(map[string]syntax.Span, len(file.Declarations))
	for _, decl := range file.Declarations {
		switch d := decl.(type) {
		case *syntax.ValueDecl:
			spans[d.Name] = d.Span
		case *syntax.RecDecl:
			spans[d.Name] = d.Span
		}
	}
	for _, binding := range program.Bindings {
		if !c.isMonomorphic(binding.Name) {
			continue
		}
		if types.HasFreeVariable(c.u.Resolve(binding.Type)) {
			c.report(spans[binding.Name], binding.Name,
				"the type of "+binding.Name+" is not fully determined; annotate it ("+c.printHoles(c.u.Resolve(binding.Type))+")",
				binding.Type, nil)
		}
	}
}

// resolveTypes replaces every node's type with its final form. Inference leaves
// a node holding the variable that was current when it was visited, so a later
// consumer reading Info().Type would otherwise see an unresolved variable. One
// resolve serves the whole pass: no binding changes during it, so a type node
// that many expressions share is resolved once.
func (c *Checker) resolveTypes(x Expr, resolve func(types.Type) types.Type) {
	switch n := x.(type) {
	case nil:
		return
	case *Range:
		c.resolveTypes(n.Lo, resolve)
		c.resolveTypes(n.Hi, resolve)
	case *Lambda:
		c.resolveTypes(n.Body, resolve)
	case *Call:
		c.resolveTypes(n.Function, resolve)
		for _, a := range n.Arguments {
			c.resolveTypes(a, resolve)
		}
	case *Construct:
		for _, f := range n.Fields {
			c.resolveTypes(f.Value, resolve)
		}
	case *Record:
		for _, f := range n.Fields {
			c.resolveTypes(f.Value, resolve)
		}
	case *Update:
		c.resolveTypes(n.Base, resolve)
		for _, f := range n.Fields {
			c.resolveTypes(f.Value, resolve)
		}
	case *Select:
		c.resolveTypes(n.Value, resolve)
	case *Unary:
		c.resolveTypes(n.Operand, resolve)
	case *Binary:
		c.resolveTypes(n.Left, resolve)
		c.resolveTypes(n.Right, resolve)
	case *Let:
		for _, binding := range n.Bindings {
			c.resolveTypes(binding.Value, resolve)
		}
		c.resolveTypes(n.Body, resolve)
	case *If:
		c.resolveTypes(n.Condition, resolve)
		c.resolveTypes(n.Then, resolve)
		c.resolveTypes(n.Else, resolve)
	case *Array:
		for _, element := range n.Elements {
			c.resolveTypes(element.Value, resolve)
		}
	case *Tuple:
		for _, element := range n.Elements {
			c.resolveTypes(element, resolve)
		}
	case *Match:
		c.resolveTypes(n.Value, resolve)
		for _, arm := range n.Arms {
			c.resolveTypes(arm.Body, resolve)
		}
	case *Do:
		for _, s := range n.Steps {
			c.resolveTypes(s.Value, resolve)
		}
	case *Provide:
		c.resolveTypes(n.LayersExpr, resolve)
		c.resolveTypes(n.Body, resolve)
		for i := range n.Layers {
			n.Layers[i].Type = resolve(n.Layers[i].Type)
			for j := range n.Layers[i].Needs {
				n.Layers[i].Needs[j].Type = resolve(n.Layers[i].Needs[j].Type)
			}
			for j := range n.Layers[i].Provides {
				n.Layers[i].Provides[j].Type = resolve(n.Layers[i].Provides[j].Type)
			}
		}
	}
	if info := x.Info(); info != nil && info.Type != nil {
		info.Type = resolve(info.Type)
		for i, predicate := range info.Predicates {
			info.Predicates[i] = resolvePredicate(resolve, predicate)
		}
	}
}
