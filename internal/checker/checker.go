// Package checker infers expression types and checks static program rules.
package checker

import (
	"fmt"
	"slices"
	"strings"

	"quill/internal/syntax"
	"quill/internal/types"
)

// Expr is a checked expression. It deliberately has its own nodes so inference
// never writes into the parser's tree.
type Expr interface{ Info() *ExprInfo }
type ExprInfo struct {
	Span         syntax.Span
	Type         types.Type
	Dictionaries []DictionaryArgument
	Predicates   []types.Predicate
}

// DictionaryArgument is a resolved source for one dictionary at a use site,
// including applications of implementations to their context dictionaries.
type DictionaryArgument interface{ dictionaryArgument() }

type ImplementationDictionary struct{ Key string }
type AppliedImplementationDictionary struct {
	Key       string
	Arguments []DictionaryArgument
}
type ParameterDictionary struct{ Index int }
type ProjectionDictionary struct {
	Index int
	Path  []string
}

func (ImplementationDictionary) dictionaryArgument()        {}
func (AppliedImplementationDictionary) dictionaryArgument() {}
func (ParameterDictionary) dictionaryArgument()             {}
func (ProjectionDictionary) dictionaryArgument()            {}

func (e *ExprInfo) Info() *ExprInfo { return e }

type Name struct {
	ExprInfo
	Text string
}
type Literal struct {
	ExprInfo
	Value string
}
type Lambda struct {
	ExprInfo
	Parameter string
	Body      Expr
}
type Call struct {
	ExprInfo
	Function  Expr
	Arguments []Expr
}
type Construct struct {
	ExprInfo
	Constructor string
	Fields      map[string]Expr
}
type Record struct {
	ExprInfo
	Fields []RecordField
}
type Update struct {
	ExprInfo
	Base   Expr
	Fields []RecordField
}
type RecordField struct {
	Label string
	Value Expr
}
type Select struct {
	ExprInfo
	Value    Expr
	Field    string
	Protocol string
}
type Unary struct {
	ExprInfo
	Operator syntax.Kind
	Operand  Expr
}
type Binary struct {
	ExprInfo
	Operator    syntax.Kind
	Left, Right Expr
}
type Match struct {
	ExprInfo
	Value Expr
	Arms  []Arm
}
type Arm struct {
	Pattern syntax.Pattern
	Body    Expr
}
type Do struct {
	ExprInfo
	Steps []Step
}
type Let struct {
	ExprInfo
	Bindings []LetBinding
	Body     Expr
}
type LetBinding struct {
	Name  string
	Value Expr
}
type If struct {
	ExprInfo
	Condition Expr
	Then      Expr
	Else      Expr
}
type Step struct {
	Name  string
	Value Expr
}

type Binding struct {
	Name         string
	Type         types.Type
	Value        Expr
	Public       bool
	Imported     bool // bound from another module; emitter must not redefine it
	Dictionaries []types.Predicate
}

// ImportRef records one P19b for the emitter.
type ImportRef struct {
	Path  string // resolved module path (File.Name of the target)
	Names []string
}

type Program struct {
	Bindings        []Binding
	Implementations []CheckedImplementation
	Main            *Binding
	Order           [][]string
	PublicRow       types.Type // inferred capabilities of this module's pub surface
	Requirements    types.Type // PublicRow plus imported modules' PublicRows (and main's R)
	Imports         []ImportRef
}

// CheckedImplementation contains method bodies after type checking and
// dictionary selection, ready for lowering without another inference pass.
type CheckedImplementation struct {
	Protocol     string
	Head         types.Type
	Context      []types.Predicate
	Superclasses []DictionaryArgument
	Methods      []CheckedMethod
}

type CheckedMethod struct {
	Name         string
	Type         types.Type
	Value        Expr
	Dictionaries []types.Predicate
}
type Diagnostic struct {
	File        string
	Span        syntax.Span
	Name        string
	Left, Right types.Type
	Message     string
}

func (d Diagnostic) Error() string {
	msg := d.Message
	if d.Left != nil || d.Right != nil {
		msg += ": " + types.Print(d.Left) + " and " + types.Print(d.Right)
	}
	return fmt.Sprintf("%s:%d:%d: %s", d.File, d.Span.Start.Line, d.Span.Start.Column, msg)
}

type constructor struct {
	typ    types.Type
	fields map[string]types.Type
	parent string
}
type Checker struct {
	file                    string
	u                       *types.Unifier
	fresh                   int
	env                     map[string]types.Type
	monomorphic             map[string]bool
	open                    map[string]bool // group members still being inferred; uses share their type
	constructors            map[string]constructor
	typeParams              map[string][]types.Param
	typeOwners              map[string]string
	names                   map[string]bool
	signatures              map[string]types.Type
	signaturePredicates     map[string][]types.Predicate
	publicSigs              map[string]bool
	unionMembers            map[string][]string
	diagnostics             []Diagnostic
	foreignLabels           map[string]bool
	adtNames                map[string]bool
	seededImports           map[string]bool
	protocols               map[string]protocolInfo
	implementations         map[string]implementationInfo
	externalImplementations map[string]implementationInfo
	currentDeclarations     []syntax.Decl
	schemes                 map[string]types.Qualified
	activePredicates        []types.Predicate
}

// Check checks a parsed file and returns a separate tree containing inferred types.
// Files that import other modules should be checked with CheckAll so those
// imports resolve; a lone Check still accepts a file with no imports.
func Check(file *syntax.File) (*Program, []Diagnostic) {
	programs, diagnostics := CheckAll([]*syntax.File{file})
	if programs == nil {
		return &Program{PublicRow: types.RowEmpty{}, Requirements: types.RowEmpty{}}, diagnostics
	}
	if p, ok := programs[normalizePath(file.Name)]; ok {
		return p, diagnostics
	}
	for _, p := range programs {
		return p, diagnostics
	}
	return &Program{PublicRow: types.RowEmpty{}, Requirements: types.RowEmpty{}}, diagnostics
}

func newChecker(file string) *Checker {
	return &Checker{
		file: file, u: types.New(), env: map[string]types.Type{}, monomorphic: map[string]bool{}, open: map[string]bool{}, constructors: map[string]constructor{},
		typeParams: map[string][]types.Param{}, typeOwners: map[string]string{}, names: map[string]bool{}, signatures: map[string]types.Type{},
		publicSigs: map[string]bool{}, signaturePredicates: map[string][]types.Predicate{}, unionMembers: map[string][]string{}, foreignLabels: map[string]bool{},
		adtNames: map[string]bool{}, seededImports: map[string]bool{},
		protocols: map[string]protocolInfo{}, implementations: map[string]implementationInfo{}, externalImplementations: map[string]implementationInfo{}, schemes: map[string]types.Qualified{},
	}
}
func (c *Checker) freshType() types.Var {
	c.fresh++
	return types.Var{Name: fmt.Sprintf("%s/check/t%d", c.file, c.fresh), Level: 1}
}
func (c *Checker) freshRow() types.RowVar {
	c.fresh++
	return types.RowVar{Name: fmt.Sprintf("%s/check/r%d", c.file, c.fresh), Level: 1}
}
func (c *Checker) report(span syntax.Span, name, message string, left, right types.Type) {
	c.diagnostics = append(c.diagnostics, Diagnostic{File: c.file, Span: span, Name: name, Message: message, Left: left, Right: right})
}
func (c *Checker) unify(span syntax.Span, name string, a, b types.Type) bool {
	if err := c.u.Unify(a, b); err != nil {
		left, right := a, b
		if m, ok := err.(*types.MismatchError); ok {
			left, right = m.Left, m.Right
		}
		c.report(span, name, err.Error(), left, right)
		return false
	}
	return true
}
func (c *Checker) unifyRule(span syntax.Span, name, rule string, a, b types.Type) bool {
	if err := c.u.Unify(a, b); err != nil {
		left, right := a, b
		if mismatch, ok := err.(*types.MismatchError); ok {
			left, right = mismatch.Left, mismatch.Right
		}
		c.report(span, name, rule+": "+err.Error(), left, right)
		return false
	}
	return true
}
func (c *Checker) installBuiltins() {
	refParameter := types.Param{}
	c.typeParams["Ref"] = []types.Param{refParameter}
	c.names["Ref"] = true
	refType := func(value types.Type) types.Type {
		return types.Apply{Con: types.NewCon("Ref", refParameter), Args: []types.Type{value}}
	}
	cell := c.freshType()
	cellRef := refType(cell)
	c.env["Ref"] = types.Record(types.Row(
		types.Entry{Label: "new", Type: types.Arrow(cell, cellRef)},
		types.Entry{Label: "get", Type: types.Arrow(cellRef, cell)},
		types.Entry{Label: "set", Type: types.Arrow(cellRef, types.Arrow(cell, types.Unit))},
		types.Entry{Label: "eq", Type: types.Arrow(cellRef, types.Arrow(cellRef, types.Bool))},
	))
	keyParameter, valueParameter := types.Param{}, types.Param{}
	c.typeParams["Map"] = []types.Param{keyParameter, valueParameter}
	c.names["Map"] = true
	key, value := c.freshType(), c.freshType()
	table := types.Apply{Con: types.NewCon("Map", keyParameter, valueParameter), Args: []types.Type{key, value}}
	c.env["Map"] = types.Record(types.Row(
		types.Entry{Label: "new", Type: types.Arrow(types.Unit, table)},
		types.Entry{Label: "has", Type: types.Arrow(table, types.Arrow(key, types.Bool))},
		types.Entry{Label: "get", Type: types.Arrow(table, types.Arrow(key, types.Arrow(value, value)))},
		types.Entry{Label: "set", Type: types.Arrow(table, types.Arrow(key, types.Arrow(value, types.Unit)))},
	))
	// List's constructors come from the prelude; the left fold is the one
	// operation a program cannot write for itself without recursing.
	element, accumulator := c.freshType(), c.freshType()
	list := types.Apply{Con: types.NewCon("List", types.Param{Name: "a"}), Args: []types.Type{element}}
	c.env["List"] = types.Record(types.Row(
		types.Entry{Label: "fold", Type: types.Arrow(types.Arrow(accumulator, types.Arrow(element, accumulator)), types.Arrow(accumulator, types.Arrow(list, accumulator)))},
	))
	// Option's constructors come from the prelude; getOrElse, map and andThen
	// are the operations the engine's null sites ask for, data-last like List.fold.
	absent, present := c.freshType(), c.freshType()
	optionA := types.Apply{Con: types.NewCon("Option", types.Param{Name: "a"}), Args: []types.Type{absent}}
	optionB := types.Apply{Con: types.NewCon("Option", types.Param{Name: "a"}), Args: []types.Type{present}}
	c.env["Option"] = types.Record(types.Row(
		types.Entry{Label: "getOrElse", Type: types.Arrow(optionA, types.Arrow(absent, absent))},
		types.Entry{Label: "map", Type: types.Arrow(types.Arrow(absent, present), types.Arrow(optionA, optionB))},
		types.Entry{Label: "andThen", Type: types.Arrow(types.Arrow(absent, optionB), types.Arrow(optionA, optionB))},
	))
	for _, n := range []string{"succeed", "fail"} {
		a := c.freshType()
		var result types.Type
		if n == "succeed" {
			result = types.EffectOf(types.Record(types.RowEmpty{}), types.RowEmpty{}, a)
		} else {
			result = types.EffectOf(types.Record(types.RowEmpty{}), a, c.freshType())
		}
		c.env[n] = types.Arrow(a, result)
	}
	for _, n := range []string{"true", "false"} {
		c.env[n] = types.Apply{Con: types.NewCon("bool")}
	}
}
func (c *Checker) check(file *syntax.File) (*Program, []Diagnostic) {
	// The prelude's declarations come first, so a file that declares a prelude
	// name is a duplicate of it (S7).
	withPrelude := *file
	withPrelude.Declarations = append(slices.Clone(syntax.Prelude()), file.Declarations...)
	file = &withPrelude
	c.currentDeclarations = file.Declarations
	// First pass installs names and constructor shapes, allowing forward references.
	for _, d := range file.Declarations {
		switch d := d.(type) {
		case *syntax.TypeDecl:
			c.declare(d.Name, d.Span)
			c.typeParams[d.Name] = d.Params
			c.typeOwners[d.Name] = c.file
			c.adtNames[d.Name] = true
			seenParams := map[string]bool{}
			for _, p := range d.Params {
				if seenParams[p.Name] {
					c.report(d.Span, p.Name, "S12: duplicate type parameter", nil, nil)
				}
				seenParams[p.Name] = true
			}
			for _, ctor := range d.Constructors {
				c.declare(ctor.Name, ctor.Span)
				seenFields := map[string]bool{}
				for _, field := range ctor.Fields {
					if seenFields[field.Name] {
						c.report(field.Span, field.Name, "S12: duplicate label", nil, nil)
					}
					seenFields[field.Name] = true
				}
			}
		case *syntax.ErrorDecl:
			c.declare(d.Name, d.Span)
			c.adtNames[d.Name] = true
			seenFields := map[string]bool{}
			for _, field := range d.Fields {
				if seenFields[field.Name] {
					c.report(field.Span, field.Name, "S12: duplicate label", nil, nil)
				}
				seenFields[field.Name] = true
			}
		case *syntax.ValueDecl:
			c.declare(d.Name, d.Span)
		case *syntax.RecDecl:
			c.declare(d.Name, d.Span)
		case *syntax.MainDecl:
			c.declare("main", d.Span)
		case *syntax.ForeignDecl:
			c.declare(d.Name, d.Span)
		case *syntax.TypeSig:
			c.signatures[d.Name] = d.Type
			c.signaturePredicates[d.Name] = syntaxPredicates(d.Constraints)
			if d.Public {
				c.publicSigs[d.Name] = true
			}
		case *syntax.ImportDecl:
			// Names are seeded by CheckAll before check runs. A missing seed
			// means the importer was checked alone or the module was absent.
			for _, n := range d.Names {
				if !c.seededImports[n.Text] {
					c.report(n.Span, n.Text, "S16: import could not be resolved", nil, nil)
				}
			}
		case *syntax.ProtocolDecl:
			c.declare(d.Name, d.Span)
			c.protocols[d.Name] = protocolInfo{declaration: d, owner: c.file}
		case *syntax.ImplementDecl:
			// Implementations do not introduce value names. Their semantic
			// validation runs after protocol and type declarations are collected.
		}
	}
	c.validateProtocols(file.Declarations)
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
		case *syntax.ForeignDecl:
			c.validateType(d.Type, d.Span)
		}
	}
	c.validateProtocolConstraintKinds(file.Declarations)
	for _, u := range file.Unions {
		seen := map[string]bool{}
		for _, member := range u.Members {
			if app, ok := member.(types.Apply); ok {
				c.validateType(app, u.Span)
				if seen[app.Con.Name] {
					c.report(u.Span, app.Con.Name, "S12: duplicate union label", nil, nil)
				}
				seen[app.Con.Name] = true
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
			if sig, ok := c.signatures[d.Name]; ok {
				t = sig
			}
			c.env[d.Name] = t
		case *syntax.RecDecl:
			declarationSpans[d.Name] = d.Span
			t := d.Type
			if t == nil {
				t = c.freshType()
			}
			if sig, ok := c.signatures[d.Name]; ok {
				t = sig
			}
			c.env[d.Name] = t
		case *syntax.MainDecl:
			declarationSpans["main"] = d.Span
			c.env["main"] = d.Type
		case *syntax.ForeignDecl:
			c.env[d.Name] = foreignType(d.Name, d.Type)
		}
	}
	for _, d := range file.Declarations {
		switch d := d.(type) {
		case *syntax.TypeDecl:
			con := types.NewCon(d.Name, d.Params...)
			app := types.Apply{Con: con}
			if len(d.Params) > 0 {
				app.Args = make([]types.Type, len(d.Params))
				for i, p := range d.Params {
					app.Args[i] = types.Var{Name: "rigid/" + d.Name + "/" + p.Name, Level: -1}
				}
			}
			members := make([]string, 0, len(d.Constructors))
			for _, ctor := range d.Constructors {
				fields := map[string]types.Type{}
				for _, f := range ctor.Fields {
					fields[f.Name] = c.rigid(f.Type, d.Name, d.Params)
				}
				ct := types.Type(app)
				if len(ctor.Fields) > 0 {
					entries := make([]types.Entry, 0, len(ctor.Fields))
					for _, f := range ctor.Fields {
						entries = append(entries, types.Entry{Label: f.Name, Type: fields[f.Name]})
					}
					ct = types.Arrow(types.Record(types.Row(entries...)), ct)
				}
				c.constructors[ctor.Name] = constructor{typ: ct, fields: fields, parent: d.Name}
				c.env[ctor.Name] = ct
				members = append(members, ctor.Name)
			}
			c.unionMembers[types.Print(app)] = members
		case *syntax.ErrorDecl:
			fields := map[string]types.Type{}
			row := types.Type(types.RowEmpty{})
			for i := len(d.Fields) - 1; i >= 0; i-- {
				f := d.Fields[i]
				fields[f.Name] = f.Type
				row = types.Member(f.Name, f.Type, row)
			}
			errType := types.Type(types.Apply{Con: types.NewCon(d.Name)})
			if len(d.Fields) > 0 {
				entries := []types.Entry{}
				for _, f := range d.Fields {
					entries = append(entries, types.Entry{Label: f.Name, Type: f.Type})
				}
				errType = types.Arrow(types.Record(types.Row(entries...)), errType)
			}
			c.constructors[d.Name] = constructor{typ: errType, fields: fields, parent: d.Name}
			c.env[d.Name] = errType
			c.unionMembers[types.Print(types.Apply{Con: types.NewCon(d.Name)})] = []string{d.Name}
			_ = row
		}
	}
	implementations := c.checkImplementationMethods(file.Declarations)
	program := &Program{Implementations: implementations}
	// Deferred union syntax is checked before declarations consume its type variables.
	for _, u := range file.Unions {
		members := []string{}
		var tail types.Type = types.RowEmpty{}
		rowVars := 0
		valid := true
		for _, m := range u.Members {
			switch x := m.(type) {
			case types.Apply:
				members = append(members, x.Con.Name)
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
		for i, name := range members {
			if _, ok := c.constructors[name]; !ok {
				valid = false
			}
			for _, prior := range members[:i] {
				if prior == name {
					valid = false
				}
			}
		}
		if !valid {
			c.report(u.Span, "S13", "union members must be named cases or one row variable", nil, nil)
		}
		c.unify(u.Span, "S13", u.Result, makeUnion(members, tail))
	}
	foreign := map[int]Binding{}
	for i, d := range file.Declarations {
		switch d := d.(type) {
		case *syntax.TypeSig:
			continue
		case *syntax.TypeDecl, *syntax.ErrorDecl:
			continue
		case *syntax.ForeignDecl:
			if !c.validForeign(d.Type) {
				c.report(d.Span, d.Name, "S9: foreign type must contain exactly one capability entry with function members", nil, nil)
			} else if label := foreignLabel(d.Type); c.foreignLabels[label] {
				c.report(d.Span, d.Name, "S9: duplicate foreign capability label", nil, nil)
			} else {
				c.foreignLabels[label] = true
			}
			t := foreignType(d.Name, d.Type)
			c.env[d.Name] = t
			foreign[i] = Binding{Name: d.Name, Type: t, Public: d.Public || c.publicSigs[d.Name]}
		case *syntax.ImportDecl:
			continue
		}
	}
	// Values are inferred in dependency order, then listed in source order.
	checked := map[int]Binding{}
	typingOrder, evaluationOrder, hazardCycles := c.valueOrders(file.Declarations)
	program.Order = evaluationOrder
	for _, cycle := range hazardCycles {
		c.report(declarationSpans[cycle[0]], cycle[0], "S17: eager value cycle: "+strings.Join(cycle, " -> "), nil, nil)
	}
	for _, group := range typingOrder {
		// Inside a group a member without a signature is still being inferred, so a
		// use must share its type rather than instantiate a copy of a free variable.
		for _, i := range group {
			if name, _, _ := valueDeclName(file.Declarations[i]); c.signatures[name] == nil {
				c.open[name] = true
			}
		}
		for _, i := range group {
			checked[i] = c.checkValue(file.Declarations[i])
		}
		clear(c.open)
	}
	program.Bindings = nil
	for i, d := range file.Declarations {
		switch d.(type) {
		case *syntax.ForeignDecl:
			program.Bindings = append(program.Bindings, foreign[i])
		case *syntax.ValueDecl, *syntax.RecDecl:
			program.Bindings = append(program.Bindings, checked[i])
		case *syntax.MainDecl:
			b := checked[i]
			program.Main = &b
		}
	}
	for i := range program.Bindings {
		b := &program.Bindings[i]
		b.Dictionaries = normalizePredicates(c.u, b.Dictionaries)
		c.resolveTypes(b.Value)
		c.elaborateDictionaries(b.Value, b.Dictionaries)
	}
	for i := range program.Implementations {
		for j := range program.Implementations[i].Methods {
			method := &program.Implementations[i].Methods[j]
			c.resolveTypes(method.Value)
			method.Type = c.u.Resolve(method.Type)
			for k, predicate := range method.Dictionaries {
				method.Dictionaries[k] = resolvePredicate(c.u, predicate)
			}
			c.elaborateDictionaries(method.Value, method.Dictionaries)
		}
	}
	if program.Main != nil {
		c.resolveTypes(program.Main.Value)
		c.elaborateDictionaries(program.Main.Value, nil)
	}
	return program, c.diagnostics
}

// checkValue infers one value, let rec or main declaration against its
// signature when it has one.
func (c *Checker) checkValue(decl syntax.Decl) Binding {
	c.activePredicates = nil
	if m, ok := decl.(*syntax.MainDecl); ok {
		c.env["main"] = m.Type
		e := c.inferExpected(m.Body, nil, m.Type)
		c.unify(m.Span, "main", m.Type, e.Info().Type)
		t := c.u.Resolve(m.Type)
		if unresolved := c.resolvePredicates(c.activePredicates, m.Span); len(unresolved) > 0 {
			c.report(m.Span, "main", "protocol: main has unresolved constraint "+constraintKey(unresolved[0]), nil, nil)
		}
		if _, errRow, _, ok := types.EffectParts(t); ok {
			if !types.Equal(c.u.Resolve(errRow), types.RowEmpty{}) {
				c.report(m.Span, "main", "S4: main leaves a typed error unhandled", c.u.Resolve(errRow), types.RowEmpty{})
			}
		} else {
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
		t = c.env[name]
	}
	if sig, ok := c.signatures[name]; ok {
		t = sig
	}
	e := c.inferExpected(body, nil, t)
	c.unify(span, name, t, e.Info().Type)
	t = c.u.Resolve(t)
	declared := c.signaturePredicates[name]
	if len(declared) == 0 {
		switch declaration := decl.(type) {
		case *syntax.ValueDecl:
			declared = syntaxPredicates(declaration.Constraints)
		case *syntax.RecDecl:
			declared = syntaxPredicates(declaration.Constraints)
		}
	}
	declared = c.resolvePredicates(declared, span)
	resolved := c.resolvePredicates(c.activePredicates, span)
	constraints := resolved
	hasSignature := c.signatures[name] != nil || len(declared) > 0 || hasExplicitBindingType(decl)
	if hasSignature {
		for _, predicate := range resolved {
			if !c.predicateEntailed(declared, predicate) {
				c.report(span, name, "protocol: missing constraint "+constraintKey(predicate), nil, nil)
			}
		}
		for _, predicate := range declared {
			if c.predicateHasAmbiguousVariable(predicate, t) {
				c.report(span, name, "protocol: ambiguous constraint "+constraintKey(predicate), nil, nil)
			}
		}
		constraints = declared
	} else if len(resolved) > 0 {
		if _, function := body.(*syntax.Lambda); !function {
			c.report(span, name, "protocol: value binding has unresolved constraint "+constraintKey(resolved[0])+"; add a signature or parameter", nil, nil)
		}
		for _, predicate := range resolved {
			if c.predicateHasAmbiguousVariable(predicate, t) {
				c.report(span, name, "protocol: ambiguous constraint "+constraintKey(predicate), nil, nil)
			}
		}
	}
	c.env[name] = t
	c.monomorphic[name] = types.ContainsConstructor(t, "Ref", "Map")
	c.schemes[name] = types.Qualified{Type: t, Predicates: constraints}
	return Binding{Name: name, Type: t, Value: e, Public: public || c.publicSigs[name], Dictionaries: constraints}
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

// resolveTypes replaces every node's type with its final form. Inference leaves
// a node holding the variable that was current when it was visited, so a later
// consumer reading Info().Type would otherwise see an unresolved variable.
func (c *Checker) resolveTypes(x Expr) {
	switch n := x.(type) {
	case nil:
		return
	case *Lambda:
		c.resolveTypes(n.Body)
	case *Call:
		c.resolveTypes(n.Function)
		for _, a := range n.Arguments {
			c.resolveTypes(a)
		}
	case *Construct:
		for _, f := range n.Fields {
			c.resolveTypes(f)
		}
	case *Record:
		for _, f := range n.Fields {
			c.resolveTypes(f.Value)
		}
	case *Update:
		c.resolveTypes(n.Base)
		for _, f := range n.Fields {
			c.resolveTypes(f.Value)
		}
	case *Select:
		c.resolveTypes(n.Value)
	case *Unary:
		c.resolveTypes(n.Operand)
	case *Binary:
		c.resolveTypes(n.Left)
		c.resolveTypes(n.Right)
	case *Match:
		c.resolveTypes(n.Value)
		for _, arm := range n.Arms {
			c.resolveTypes(arm.Body)
		}
	case *Do:
		for _, s := range n.Steps {
			c.resolveTypes(s.Value)
		}
	}
	if info := x.Info(); info != nil && info.Type != nil {
		info.Type = c.u.Resolve(info.Type)
		for i, predicate := range info.Predicates {
			info.Predicates[i] = resolvePredicate(c.u, predicate)
		}
	}
}

func foreignType(name string, declared types.Type) types.Type {
	var domains []types.Type
	cur := declared
	for {
		f, ok := cur.(types.Func)
		if !ok {
			break
		}
		domains = append(domains, f.Domain())
		cur = f.Codomain()
	}
	capRecord, ok := cur.(types.RecordType)
	if !ok {
		return declared
	}
	capRow, ok := capRecord.Row().(types.RowExtend)
	if !ok {
		return declared
	}
	surfaceRecord, ok := capRow.Value().(types.RecordType)
	if !ok {
		return declared
	}
	surface, ok := surfaceRecord.Row().(types.RowExtend)
	if !ok {
		return declared
	}
	for {
		if surface.Label == name {
			if f, ok := surface.Value().(types.Func); ok {
				var result types.Type = types.EffectOf(capRecord, types.RowEmpty{}, f.Codomain())
				for i := len(domains) - 1; i >= 0; i-- {
					result = types.Arrow(domains[i], result)
				}
				return result
			}
		}
		tail, ok := surface.Tail().(types.RowExtend)
		if !ok {
			break
		}
		surface = tail
	}
	return declared
}
func (c *Checker) declare(name string, span syntax.Span) {
	if c.names[name] {
		c.report(span, name, "S7: duplicate declaration", nil, nil)
	}
	c.names[name] = true
}

func (c *Checker) validateType(t types.Type, span syntax.Span) {
	if err := c.u.DefaultKinds(t); err != nil {
		c.report(span, "type", "S11: "+err.Error(), t, nil)
		return
	}
	c.validateTypeStructure(t, span)
}

func (c *Checker) validateTypeStructure(t types.Type, span syntax.Span) {
	c.validateTypeStructureWithArity(t, span, false)
}

func (c *Checker) validateImplementationType(t types.Type, span syntax.Span) {
	if err := c.u.DefaultKinds(t); err != nil {
		c.report(span, "type", "S11: "+err.Error(), t, nil)
		return
	}
	c.validateTypeStructureWithArity(t, span, true)
}

func (c *Checker) validateTypeStructureWithArity(t types.Type, span syntax.Span, allowPartial bool) {
	switch x := t.(type) {
	case types.Apply:
		name := x.Con.Name
		params, known := c.typeParams[name]
		if name == "Effect" {
			params, known = types.Effect.Params, true
			if len(x.Args) > 0 {
				switch c.u.Resolve(x.Args[0]).(type) {
				case types.RecordType, types.Var:
				default:
					c.report(span, name, "S11: Effect requirements must be a record type", x.Args[0], nil)
				}
			}
		}
		if c.adtNames[name] {
			known = true
		}
		if name == "never" || name == "int" || name == "string" || name == "bool" || name == "float" || name == "unit" || name == "bytes" {
			known = true
		}
		if !known {
			c.report(span, name, "S11: type application head is undeclared", nil, nil)
		} else {
			if (!allowPartial && len(x.Args) != len(params)) || (allowPartial && len(x.Args) > len(params)) {
				c.report(span, name, "S11: type application has wrong arity", nil, nil)
			}
		}
		for _, arg := range x.Args {
			c.validateTypeStructureWithArity(arg, span, allowPartial)
		}
	case types.ApplyVar:
		for _, arg := range x.Args {
			c.validateTypeStructureWithArity(arg, span, allowPartial)
		}
	case types.Func:
		c.validateTypeStructureWithArity(x.Domain(), span, allowPartial)
		c.validateTypeStructureWithArity(x.Codomain(), span, allowPartial)
	case types.RecordType:
		c.validateTypeStructureWithArity(x.Row(), span, allowPartial)
	case types.RowExtend:
		entries, _ := flattenRecordType(x)
		seen := map[string]bool{}
		for _, entry := range entries {
			if seen[entry.Label] {
				c.report(span, entry.Label, "S12: duplicate row label", nil, nil)
			}
			seen[entry.Label] = true
			c.validateTypeStructureWithArity(entry.Type, span, allowPartial)
		}
	case types.RowCase:
		seen := map[string]bool{}
		for row := types.Type(x); ; {
			member, ok := row.(types.RowCase)
			if !ok {
				break
			}
			if seen[member.Label] {
				c.report(span, member.Label, "S12: duplicate union label", nil, nil)
			}
			seen[member.Label] = true
			c.validateTypeStructureWithArity(member.Value(), span, allowPartial)
			row = member.Tail()
		}
	}
}

func flattenRecordType(row types.RowExtend) ([]types.Entry, types.Type) {
	entries := []types.Entry{}
	var rest types.Type = row
	for {
		member, ok := rest.(types.RowExtend)
		if !ok {
			return entries, rest
		}
		entries = append(entries, types.Entry{Label: member.Label, Type: member.Value()})
		rest = member.Tail()
	}
}

func (c *Checker) instantiateConstructor(con constructor) (types.Type, map[string]types.Type) {
	replacements := map[string]types.Type{}
	for _, p := range c.typeParams[con.parent] {
		replacements["rigid/"+con.parent+"/"+p.Name] = c.freshType()
	}
	fields := make(map[string]types.Type, len(con.fields))
	for name, field := range con.fields {
		fields[name] = replaceTypeVars(field, replacements)
	}
	return replaceTypeVars(con.typ, replacements), fields
}

func replaceTypeVars(t types.Type, replacements map[string]types.Type) types.Type {
	switch x := t.(type) {
	case types.Var:
		if replacement, ok := replacements[x.Name]; ok {
			return replacement
		}
	case types.Apply:
		args := make([]types.Type, len(x.Args))
		for i, arg := range x.Args {
			args[i] = replaceTypeVars(arg, replacements)
		}
		x.Args = args
		return x
	case types.Func:
		return types.Arrow(replaceTypeVars(x.Domain(), replacements), replaceTypeVars(x.Codomain(), replacements))
	case types.RecordType:
		return types.Record(replaceTypeVars(x.Row(), replacements))
	case types.RowExtend:
		return types.Member(x.Label, replaceTypeVars(x.Value(), replacements), replaceTypeVars(x.Tail(), replacements))
	case types.RowCase:
		return types.Case(x.Label, replaceTypeVars(x.Value(), replacements), replaceTypeVars(x.Tail(), replacements))
	}
	return t
}
func (c *Checker) rigid(t types.Type, owner string, params []types.Param) types.Type {
	if v, ok := t.(types.Var); ok {
		for _, p := range params {
			if p.Name != "" && containsVarText(v.Name, "/"+p.Name) {
				return types.Var{Name: "rigid/" + owner + "/" + p.Name, Level: -1}
			}
		}
	}
	switch x := t.(type) {
	case types.Apply:
		for i, a := range x.Args {
			x.Args[i] = c.rigid(a, owner, params)
		}
		return x
	case types.Func:
		return types.Arrow(c.rigid(x.Domain(), owner, params), c.rigid(x.Codomain(), owner, params))
	case types.RecordType:
		return types.Record(c.rigid(x.Row(), owner, params))
	case types.RowExtend:
		return types.Member(x.Label, c.rigid(x.Value(), owner, params), c.rigid(x.Tail(), owner, params))
	case types.RowCase:
		return types.Case(x.Label, c.rigid(x.Value(), owner, params), c.rigid(x.Tail(), owner, params))
	}
	return t
}
func containsVarText(name, p string) bool { return len(name) >= len(p) && name[len(name)-len(p):] == p }

func findCase(row types.Type, label string) (types.Type, bool) {
	for {
		switch x := row.(type) {
		case types.RowCase:
			if x.Label == label {
				return x.Value(), true
			}
			row = x.Tail()
		case types.RowVar:
			return nil, false
		default:
			return nil, false
		}
	}
}

func (c *Checker) validMatchScrutinee(t types.Type) bool {
	if types.Equal(t, types.Bool) {
		return true
	}
	app, ok := t.(types.Apply)
	return ok && c.adtNames[app.Con.Name]
}

func foreignLabel(t types.Type) string {
	for {
		f, ok := t.(types.Func)
		if !ok {
			break
		}
		t = f.Codomain()
	}
	record, ok := t.(types.RecordType)
	if !ok {
		return ""
	}
	outer, ok := record.Row().(types.RowExtend)
	if !ok {
		return ""
	}
	return outer.Label
}
func makeUnion(names []string, tail types.Type) types.Type {
	row := tail
	for i := len(names) - 1; i >= 0; i-- {
		name := names[i]
		row = types.Case(name, types.Apply{Con: types.NewCon(name)}, row)
	}
	return row
}
func (c *Checker) validForeign(t types.Type) bool {
	cur := t
	for {
		f, ok := cur.(types.Func)
		if !ok {
			break
		}
		cur = f.Codomain()
	}
	record, ok := cur.(types.RecordType)
	if !ok {
		return false
	}
	row, ok := record.Row().(types.RowExtend)
	if !ok {
		return false
	}
	if _, ok := row.Tail().(types.RowEmpty); !ok {
		return false
	}
	surface, ok := row.Value().(types.RecordType)
	if !ok {
		return false
	}
	inner, ok := surface.Row().(types.RowExtend)
	if !ok {
		return false
	}
	for {
		if _, ok := inner.Value().(types.Func); !ok {
			return false
		}
		tail, ok := inner.Tail().(types.RowExtend)
		if !ok {
			_, end := inner.Tail().(types.RowEmpty)
			return end
		}
		inner = tail
	}
}

func (c *Checker) inferExpected(x syntax.Expr, local map[string]types.Type, expected types.Type) Expr {
	if lambda, ok := x.(*syntax.Lambda); ok {
		parameterType := types.Type(lambda.Parameter.Type)
		var bodyExpected types.Type
		if function, ok := c.u.Resolve(expected).(types.Func); ok {
			parameterType = function.Domain()
			bodyExpected = function.Codomain()
		}
		child := copyEnv(local)
		child[lambda.Parameter.Name] = parameterType
		body := c.inferExpected(lambda.Body, child, bodyExpected)
		return &Lambda{ExprInfo: ExprInfo{Span: lambda.Info().Span, Type: types.Arrow(parameterType, body.Info().Type)}, Parameter: lambda.Parameter.Name, Body: body}
	}
	return c.infer(x, local)
}

func (c *Checker) infer(x syntax.Expr, local map[string]types.Type) Expr {
	info := func(t types.Type) ExprInfo { return ExprInfo{Span: x.Info().Span, Type: t} }
	switch n := x.(type) {
	case *syntax.Literal:
		return &Literal{ExprInfo: info(n.Type), Value: n.Value}
	case *syntax.Name:
		if n.Kind == syntax.UpperName {
			if con, ok := c.constructors[n.Text]; ok {
				typ, _ := c.instantiateConstructor(con)
				return &Name{ExprInfo: info(typ), Text: n.Text}
			}
		}
		if local != nil {
			if t, ok := local[n.Text]; ok {
				return &Name{ExprInfo: info(t), Text: n.Text}
			}
		}
		if t, ok := c.env[n.Text]; ok {
			if scheme, exists := c.schemes[n.Text]; exists && !c.open[n.Text] && !c.monomorphic[n.Text] {
				instance := c.u.InstantiateQualified(scheme)
				c.activePredicates = append(c.activePredicates, instance.Predicates...)
				return &Name{ExprInfo: ExprInfo{Span: n.Span, Type: instance.Type, Predicates: instance.Predicates}, Text: n.Text}
			}
			if _, isCon := c.constructors[n.Text]; !isCon && !c.monomorphic[n.Text] && !c.open[n.Text] {
				t = c.u.Instantiate(t)
			}
			return &Name{ExprInfo: info(t), Text: n.Text}
		}
		c.report(n.Span, n.Text, "unbound name", nil, nil)
		return &Name{ExprInfo: info(c.freshType()), Text: n.Text}
	case *syntax.Lambda:
		var t types.Type = n.Parameter.Type
		child := copyEnv(local)
		child[n.Parameter.Name] = t
		body := c.infer(n.Body, child)
		return &Lambda{ExprInfo: info(types.Arrow(t, body.Info().Type)), Parameter: n.Parameter.Name, Body: body}
	case *syntax.Call:
		fn := c.infer(n.Function, local)
		if named, ok := n.Function.(*syntax.Name); ok && (named.Text == "succeed" || named.Text == "fail") && len(n.Arguments) == 1 {
			arg := c.infer(n.Arguments[0], local)
			if named.Text == "succeed" {
				return &Call{ExprInfo: info(types.EffectOf(types.Record(types.RowEmpty{}), types.RowEmpty{}, arg.Info().Type)), Function: fn, Arguments: []Expr{arg}}
			}
			label := "unknown"
			if cn, ok := n.Arguments[0].(*syntax.Construct); ok {
				if nn, ok := cn.Constructor.(*syntax.Name); ok {
					label = nn.Text
				}
			}
			return &Call{ExprInfo: info(types.EffectOf(types.Record(types.RowEmpty{}), types.Case(label, types.Apply{Con: types.NewCon(label)}, types.RowEmpty{}), c.freshType())), Function: fn, Arguments: []Expr{arg}}
		}
		args := make([]Expr, 0, len(n.Arguments))
		result := fn.Info().Type
		for _, arg := range n.Arguments {
			av := c.infer(arg, local)
			args = append(args, av)
			out := c.freshType()
			c.unify(arg.Info().Span, "call", result, types.Arrow(av.Info().Type, out))
			result = out
		}
		return &Call{ExprInfo: info(result), Function: fn, Arguments: args}
	case *syntax.Construct:
		name, ok := n.Constructor.(*syntax.Name)
		if !ok {
			c.report(n.Span, "construct", "constructor expected", nil, nil)
			return &Construct{ExprInfo: info(c.freshType())}
		}
		con, ok := c.constructors[name.Text]
		if !ok {
			c.report(n.Span, name.Text, "unknown constructor", nil, nil)
			return &Construct{ExprInfo: info(c.freshType())}
		}
		fields := map[string]Expr{}
		result, ctorFields := c.instantiateConstructor(con)
		seenFields := map[string]bool{}
		for _, field := range n.Fields {
			if seenFields[field.Name] {
				c.report(field.Span, field.Name, "S12: duplicate constructor field", nil, nil)
			}
			seenFields[field.Name] = true
		}
		if f, ok := result.(types.Func); ok {
			payload := types.Type(types.RowEmpty{})
			if len(n.Fields) > 0 {
				entries := []types.Entry{}
				for _, pf := range n.Fields {
					entries = append(entries, types.Entry{Label: pf.Name, Type: ctorFields[pf.Name]})
				}
				payload = types.Row(entries...)
			}
			c.unify(n.Span, name.Text, f.Domain(), types.Record(payload))
			result = f.Codomain()
		}
		for _, f := range n.Fields {
			v := c.infer(f.Value, local)
			fields[f.Name] = v
			ft := fieldType(ctorFields, f.Name)
			if ft == nil {
				c.report(f.Span, f.Name, "unknown constructor field", nil, nil)
			} else {
				c.unify(f.Span, f.Name, ft, v.Info().Type)
			}
		}
		return &Construct{ExprInfo: info(result), Constructor: name.Text, Fields: fields}
	case *syntax.RecordExpr:
		inferFields := func() ([]RecordField, []types.Entry) {
			fields := make([]RecordField, 0, len(n.Fields))
			entries := make([]types.Entry, 0, len(n.Fields))
			seen := map[string]bool{}
			for _, field := range n.Fields {
				if seen[field.Name] {
					c.report(field.Span, field.Name, "S12: duplicate record field", nil, nil)
				}
				seen[field.Name] = true
				value := c.infer(field.Value, local)
				fields = append(fields, RecordField{Label: field.Name, Value: value})
				entries = append(entries, types.Entry{Label: field.Name, Type: value.Info().Type})
			}
			return fields, entries
		}
		if n.Base == nil {
			fields, entries := inferFields()
			return &Record{ExprInfo: info(types.Record(types.Row(entries...))), Fields: fields}
		}
		labels := make([]string, 0, len(n.Fields))
		for _, field := range n.Fields {
			if !slices.Contains(labels, field.Name) {
				labels = append(labels, field.Name)
			}
		}
		slices.Sort(labels)
		tail := c.freshRow()
		tail.Lacks = labels
		inputRow := types.Type(tail)
		for _, label := range labels {
			inputRow = types.Member(label, c.freshType(), inputRow)
		}
		input := types.Type(types.Record(inputRow))
		base := c.infer(n.Base, local)
		c.unify(n.Span, "record update", base.Info().Type, input)
		fields, _ := inferFields()
		output := types.Type(tail)
		for _, label := range labels {
			for _, field := range fields {
				if field.Label == label {
					output = types.Member(label, field.Value.Info().Type, output)
					break
				}
			}
		}
		return &Update{ExprInfo: info(types.Record(output)), Base: base, Fields: fields}
	case *syntax.Select:
		if qualifier, ok := n.Value.(*syntax.Name); ok {
			if protocol, found := c.protocols[qualifier.Text]; found {
				for _, method := range protocol.declaration.Methods {
					if method.Name != n.Field {
						continue
					}
					replacements := map[string]types.Type{}
					arguments := make([]types.Type, len(protocol.declaration.Params))
					for i, parameter := range protocol.declaration.Params {
						target := c.freshType()
						replacements[parameter.Name] = target
						arguments[i] = target
					}
					predicates := []types.Predicate{{Protocol: protocol.declaration.Name, Args: arguments}}
					predicates = append(predicates, syntaxPredicates(method.Constraints)...)
					qualified := types.SubstituteQualified(types.Qualified{Type: method.Type, Predicates: predicates}, replacements)
					instance := c.u.InstantiateQualified(qualified)
					c.activePredicates = append(c.activePredicates, instance.Predicates...)
					return &Select{ExprInfo: ExprInfo{Span: n.Span, Type: instance.Type, Predicates: instance.Predicates}, Field: method.Name, Protocol: protocol.declaration.Name}
				}
				c.report(n.Span, n.Field, "protocol: unknown method "+qualifier.Text+"."+n.Field, nil, nil)
				return &Select{ExprInfo: info(c.freshType()), Field: n.Field, Protocol: qualifier.Text}
			}
		}
		v := c.infer(n.Value, local)
		var out types.Type = c.freshType()
		resolved := c.u.Resolve(v.Info().Type)
		if record, ok := resolved.(types.RecordType); ok {
			resolved = c.u.Resolve(record.Row())
		}
		if app, ok := resolved.(types.Apply); ok {
			var found *constructor
			count := 0
			for _, con := range c.constructors {
				if con.parent == app.Con.Name {
					count++
					found = &con
				}
			}
			if count == 1 && found != nil {
				ct, fields := c.instantiateConstructor(*found)
				result := ct
				if f, ok := result.(types.Func); ok {
					result = f.Codomain()
				}
				if ft := fields[n.Field]; ft != nil {
					c.unify(n.Span, n.Field, resolved, result)
					return &Select{ExprInfo: info(c.u.Resolve(ft)), Value: v, Field: n.Field}
				}
			}
			c.report(n.Span, n.Field, "S8: field access requires a record or single-constructor ADT field", nil, resolved)
			return &Select{ExprInfo: info(out), Value: v, Field: n.Field}
		}
		if row, ok := resolved.(types.RowExtend); ok {
			for {
				if row.Label == n.Field {
					return &Select{ExprInfo: info(row.Value()), Value: v, Field: n.Field}
				}
				tail, ok := c.u.Resolve(row.Tail()).(types.RowExtend)
				if !ok {
					break
				}
				row = tail
			}
			if _, open := c.u.Resolve(row.Tail()).(types.RowVar); !open {
				c.report(n.Span, n.Field, "S8: record has no such field", nil, resolved)
				return &Select{ExprInfo: info(out), Value: v, Field: n.Field}
			}
		} else if _, variable := resolved.(types.Var); !variable {
			c.report(n.Span, n.Field, "S8: field access requires a record or single-constructor ADT", nil, resolved)
			return &Select{ExprInfo: info(out), Value: v, Field: n.Field}
		}
		row := types.Member(n.Field, out, c.freshRow())
		if !c.unify(n.Span, n.Field, v.Info().Type, row) {
			c.report(n.Span, n.Field, "S8: field access requires a record or single-constructor ADT", nil, resolved)
		}
		return &Select{ExprInfo: info(out), Value: v, Field: n.Field}
	case *syntax.Unary:
		v := c.infer(n.Operand, local)
		out := c.u.Resolve(v.Info().Type)
		if !types.Equal(out, types.Float) {
			c.unify(n.Span, "unary", out, types.Int)
			out = types.Int
		}
		return &Unary{ExprInfo: info(out), Operator: n.Operator, Operand: v}
	case *syntax.Binary:
		l := c.infer(n.Left, local)
		r := c.infer(n.Right, local)
		var out types.Type = c.freshType()
		switch n.Operator {
		case syntax.Plus, syntax.Minus, syntax.Star:
			c.unify(n.Span, "operator", l.Info().Type, r.Info().Type)
			lt := c.u.Resolve(l.Info().Type)
			if types.Equal(lt, types.Float) {
				out = types.Float
			} else {
				c.unify(n.Span, "operator", lt, types.Int)
				out = types.Int
			}
		case syntax.Slash:
			c.unify(n.Span, "operator", l.Info().Type, types.Float)
			c.unify(n.Span, "operator", r.Info().Type, types.Float)
			out = types.Float
		case syntax.Concat:
			c.unify(n.Span, "operator", l.Info().Type, types.String)
			c.unify(n.Span, "operator", r.Info().Type, types.String)
			out = types.String
		case syntax.Equal, syntax.NotEqual:
			c.unify(n.Span, "operator", l.Info().Type, r.Info().Type)
			out = types.Bool
		default:
			c.unify(n.Span, "operator", l.Info().Type, r.Info().Type)
			c.unify(n.Span, "operator", l.Info().Type, types.Int)
			out = types.Bool
		}
		return &Binary{ExprInfo: info(out), Operator: n.Operator, Left: l, Right: r}
	case *syntax.DoExpr:
		child := copyEnv(local)
		steps := make([]Step, 0, len(n.Steps))
		var last types.Type = types.Unit
		var effects []types.Type
		var requirements []types.Type
		for _, s := range n.Steps {
			v := c.infer(s.Value, child)
			r, e, a, ok := c.effectRows(v.Info().Type)
			if !ok {
				c.report(s.Span, "do", "S10: each do step must be Effect", nil, v.Info().Type)
				continue
			}
			effects = append(effects, e)
			requirements = append(requirements, r)
			last = a
			name := ""
			if s.Binding != nil {
				name = s.Binding.Name
				child[name] = a
			}
			steps = append(steps, Step{Name: name, Value: v})
		}
		return &Do{ExprInfo: info(types.EffectOf(types.Record(unionRows(requirements, true)), unionRows(effects, false), last)), Steps: steps}
	case *syntax.LetExpr:
		child := copyEnv(local)
		bindings := make([]LetBinding, 0, len(n.Bindings))
		seen := map[string]bool{}
		for _, binding := range n.Bindings {
			if seen[binding.Name] {
				c.report(binding.Span, binding.Name, "duplicate local let binding", nil, nil)
			}
			seen[binding.Name] = true
			value := c.infer(binding.Value, child)
			bindings = append(bindings, LetBinding{Name: binding.Name, Value: value})
			child[binding.Name] = value.Info().Type
		}
		body := c.infer(n.Body, child)
		return &Let{ExprInfo: info(body.Info().Type), Bindings: bindings, Body: body}
	case *syntax.IfExpr:
		condition := c.infer(n.Condition, local)
		c.unify(n.Condition.Info().Span, "if condition", condition.Info().Type, types.Bool)
		thenBranch := c.infer(n.Then, local)
		elseBranch := c.infer(n.Else, local)
		c.unify(n.Span, "if branches", thenBranch.Info().Type, elseBranch.Info().Type)
		return &If{ExprInfo: info(thenBranch.Info().Type), Condition: condition, Then: thenBranch, Else: elseBranch}
	case *syntax.MatchExpr:
		return c.inferMatch(n, local)
	}
	c.report(x.Info().Span, "expression", "unsupported expression", nil, nil)
	return &Literal{ExprInfo: info(c.freshType())}
}

// markMutableCandidates identifies bindings that must stay monomorphic even
// when a declaration that uses them appears earlier in the file. Their final
// restriction is confirmed from the resolved inferred type after inference.
func (c *Checker) markMutableCandidates(file *syntax.File) {
	for changed := true; changed; {
		changed = false
		for _, declaration := range file.Declarations {
			var name string
			var typ types.Type
			var body syntax.Expr
			switch declaration := declaration.(type) {
			case *syntax.ValueDecl:
				name, typ, body = declaration.Name, declaration.Type, declaration.Body
			case *syntax.RecDecl:
				name, typ, body = declaration.Name, declaration.Type, declaration.Body
			default:
				continue
			}
			if !c.monomorphic[name] && (types.ContainsConstructor(typ, "Ref", "Map") || mutableCandidateExpr(body, c.monomorphic)) {
				c.monomorphic[name] = true
				changed = true
			}
		}
	}
}

func mutableCandidateExpr(expression syntax.Expr, candidates map[string]bool) bool {
	switch expression := expression.(type) {
	case *syntax.Name:
		return candidates[expression.Text]
	case *syntax.Lambda:
		return mutableCandidateExpr(expression.Body, candidates)
	case *syntax.Call:
		if selectExpr, ok := expression.Function.(*syntax.Select); ok {
			if base, ok := selectExpr.Value.(*syntax.Name); ok && (base.Text == "Map" || base.Text == "Ref") && selectExpr.Field == "new" {
				return true
			}
		}
		return mutableCandidateExpr(expression.Function, candidates)
	case *syntax.Construct:
		for _, field := range expression.Fields {
			if mutableCandidateExpr(field.Value, candidates) {
				return true
			}
		}
	case *syntax.RecordExpr:
		if mutableCandidateExpr(expression.Base, candidates) {
			return true
		}
		for _, field := range expression.Fields {
			if mutableCandidateExpr(field.Value, candidates) {
				return true
			}
		}
	case *syntax.Select:
		return mutableCandidateExpr(expression.Value, candidates)
	case *syntax.MatchExpr:
		for _, arm := range expression.Arms {
			if mutableCandidateExpr(arm.Body, candidates) {
				return true
			}
		}
	case *syntax.DoExpr:
		if len(expression.Steps) > 0 {
			return mutableCandidateExpr(expression.Steps[len(expression.Steps)-1].Value, candidates)
		}
	}
	return false
}

func copyEnv(src map[string]types.Type) map[string]types.Type {
	dst := map[string]types.Type{}
	for k, v := range src {
		dst[k] = v
	}
	return dst
}
func fieldType(fields map[string]types.Type, name string) types.Type { return fields[name] }
func (c *Checker) effectRows(t types.Type) (r, e, a types.Type, ok bool) {
	requirements, e, a, ok := types.EffectParts(c.u.Resolve(t))
	if !ok {
		return nil, nil, nil, false
	}
	if _, variable := requirements.(types.Var); variable {
		record := types.Record(c.freshRow())
		if err := c.u.Unify(requirements, record); err != nil {
			return nil, nil, nil, false
		}
		requirements = c.u.Resolve(record)
	}
	record, ok := requirements.(types.RecordType)
	if !ok {
		return nil, nil, nil, false
	}
	return record.Row(), e, a, true
}

func unionRows(rows []types.Type, requirements bool) types.Type {
	_ = requirements
	entries := map[string]types.Entry{}
	var tail types.Type = types.RowEmpty{}
	notation := 0
	for _, row := range rows {
		for {
			switch r := row.(type) {
			case types.RowExtend:
				notation = 1
				entries[r.Label] = types.Entry{Label: r.Label, Type: r.Value()}
				row = r.Tail()
			case types.RowCase:
				notation = 2
				entries[r.Label] = types.Entry{Label: r.Label, Type: r.Value()}
				row = r.Tail()
			case types.RowVar:
				tail = r
				row = types.RowEmpty{}
			case types.RowEmpty:
				row = nil
			default:
				row = nil
			}
			if row == nil {
				break
			}
		}
	}
	labels := make([]string, 0, len(entries))
	for k := range entries {
		labels = append(labels, k)
	}
	slices.Sort(labels)
	for i := len(labels) - 1; i >= 0; i-- {
		e := entries[labels[i]]
		if notation == 2 {
			tail = types.Case(e.Label, e.Type, tail)
		} else {
			tail = types.Member(e.Label, e.Type, tail)
		}
	}
	return tail
}

func (c *Checker) inferMatch(n *syntax.MatchExpr, local map[string]types.Type) Expr {
	scrut := c.infer(n.Value, local)
	st := c.u.Resolve(scrut.Info().Type)
	r, e, a, isEffect := c.effectRows(st)
	if !isEffect {
		a = st
		e = types.RowEmpty{}
		r = types.RowEmpty{}
	}
	var result types.Type
	var errRows, reqRows []types.Type
	seen := map[string]bool{}
	arms := make([]Arm, 0, len(n.Arms))
	var cases []string
	if app, ok := a.(types.Apply); ok {
		for name, con := range c.constructors {
			if con.parent == app.Con.Name {
				cases = append(cases, name)
			}
		}
		slices.Sort(cases)
	}
	if types.Equal(c.u.Resolve(a), types.Bool) {
		cases = []string{"false", "true"}
	}
	for _, arm := range n.Arms {
		child := copyEnv(local)
		patternLabels := map[string]bool{}
		for _, field := range arm.Pattern.Fields {
			if patternLabels[field.Name] {
				c.report(field.Span, field.Name, "S12: duplicate pattern label", nil, nil)
			}
			patternLabels[field.Name] = true
		}
		patternType := types.Type(types.Apply{Con: types.NewCon(arm.Pattern.Name)})
		con, knownConstructor := c.constructors[arm.Pattern.Name]
		var patternFields map[string]types.Type
		if knownConstructor {
			patternType, patternFields = c.instantiateConstructor(con)
			if f, ok := patternType.(types.Func); ok {
				patternType = f.Codomain()
			}
			for _, f := range arm.Pattern.Fields {
				if ft := patternFields[f.Name]; ft != nil {
					child[f.Binding.Name] = c.u.Resolve(ft)
				} else {
					c.report(f.Span, f.Name, "S5: pattern names no field of this constructor", nil, nil)
				}
			}
		} else if arm.Pattern.Name == "true" || arm.Pattern.Name == "false" {
			patternType = types.Bool
		}
		if isEffect {
			caseType, found := findCase(e, arm.Pattern.Name)
			if !found || !knownConstructor {
				c.report(arm.Span, arm.Pattern.Name, "S5: pattern is not an inhabitant of the Effect error row", nil, e)
			} else {
				c.unifyRule(arm.Span, arm.Pattern.Name, "S5", caseType, patternType)
			}
		} else {
			validPattern := false
			current := c.u.Resolve(a)
			if _, unknown := current.(types.Var); unknown {
				validPattern = knownConstructor || arm.Pattern.Name == "true" || arm.Pattern.Name == "false"
			} else if types.Equal(current, types.Bool) {
				validPattern = arm.Pattern.Name == "true" || arm.Pattern.Name == "false"
			} else if app, ok := current.(types.Apply); ok {
				validPattern = knownConstructor && con.parent == app.Con.Name
			}
			if !validPattern {
				c.report(arm.Span, arm.Pattern.Name, "S5: pattern is not an inhabitant of the scrutinee type", nil, a)
			} else if knownConstructor || arm.Pattern.Name == "true" || arm.Pattern.Name == "false" {
				c.unifyRule(arm.Span, arm.Pattern.Name, "S5", a, patternType)
			}
		}
		if seen[arm.Pattern.Name] {
			c.report(arm.Span, arm.Pattern.Name, "duplicate match case", nil, nil)
		}
		seen[arm.Pattern.Name] = true
		body := c.infer(arm.Body, child)
		if isEffect {
			br, be, ba, ok := c.effectRows(body.Info().Type)
			if !ok {
				c.report(arm.Span, arm.Pattern.Name, "Effect match arms must return Effect", nil, body.Info().Type)
			} else {
				if result == nil {
					result = ba
				} else {
					c.unify(arm.Span, "match result", result, ba)
				}
				errRows = append(errRows, be)
				reqRows = append(reqRows, br)
			}
		} else {
			if result == nil {
				result = body.Info().Type
			} else {
				lr, le, la, leftEffect := c.effectRows(result)
				rr, re, ra, rightEffect := c.effectRows(body.Info().Type)
				if leftEffect && rightEffect {
					c.unify(arm.Span, "match result", la, ra)
					result = types.EffectOf(types.Record(unionRows([]types.Type{lr, rr}, true)), unionRows([]types.Type{le, re}, false), la)
				} else {
					c.unify(arm.Span, "match result", result, body.Info().Type)
				}
			}
		}
		arms = append(arms, Arm{Pattern: arm.Pattern, Body: body})
	}
	if !isEffect {
		resolvedScrutinee := c.u.Resolve(a)
		if !c.validMatchScrutinee(resolvedScrutinee) {
			c.report(n.Span, "match", "S3: scrutinee must be a closed ADT or Effect", nil, resolvedScrutinee)
		}
		if len(cases) == 0 {
			if app, ok := resolvedScrutinee.(types.Apply); ok {
				for name, con := range c.constructors {
					if con.parent == app.Con.Name {
						cases = append(cases, name)
					}
				}
				slices.Sort(cases)
			} else if types.Equal(resolvedScrutinee, types.Bool) {
				cases = []string{"false", "true"}
			}
		}
	}
	if len(cases) > 0 && !isEffect {
		for _, name := range cases {
			if !seen[name] {
				c.report(n.Span, name, "non-exhaustive match: missing "+name, nil, nil)
			}
		}
	}
	if !isEffect && len(cases) == 0 {
		for _, arm := range n.Arms {
			if con, ok := c.constructors[arm.Pattern.Name]; ok {
				cases = c.unionMembers[types.Print(types.Apply{Con: types.NewCon(con.parent)})]
				break
			}
		}
		for _, name := range cases {
			if !seen[name] {
				c.report(n.Span, name, "non-exhaustive match: missing "+name, nil, nil)
			}
		}
	}
	if isEffect {
		residual := filterRow(e, seen)
		// Unhandled tags stay errors. Requirements are the scrutinee's plus every arm's.
		result = types.EffectOf(types.Record(unionRows(append(reqRows, r), true)), unionRows(append(errRows, residual), false), result)
	}
	return &Match{ExprInfo: ExprInfo{Span: n.Span, Type: result}, Value: scrut, Arms: arms}
}

func filterRow(row types.Type, handled map[string]bool) types.Type {
	entries := []types.Entry{}
	var tail types.Type = types.RowEmpty{}
	for {
		switch x := row.(type) {
		case types.RowCase:
			if !handled[x.Label] {
				entries = append(entries, types.Entry{Label: x.Label, Type: x.Value()})
			}
			row = x.Tail()
		case types.RowVar:
			tail = x
			row = types.RowEmpty{}
		case types.RowEmpty:
			row = nil
		default:
			row = nil
		}
		if row == nil {
			break
		}
	}
	for i := len(entries) - 1; i >= 0; i-- {
		tail = types.Case(entries[i].Label, entries[i].Type, tail)
	}
	return tail
}
