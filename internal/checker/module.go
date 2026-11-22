package checker

import (
	"maps"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"quill/internal/modulepath"
	"quill/internal/syntax"
	"quill/internal/types"
)

// Config is the checker's configuration, as go/types takes a Config value
// (Config.Trace, Config.Error) and checks through its method. The zero Config
// is the default: the embedded core. Only a caller that sets a field
// constructs one.
type Config struct {
	// CoreSource is a replacement for the embedded core's source. Empty
	// means the embedded core. A non-empty source is parsed under the
	// core's file name, so its spans name the core file.
	CoreSource string
	// Host is the host the build runs in. A browser build refuses a module that
	// needs a server host (S29).
	Host Host
}

// Check checks a parsed file and returns a separate tree containing inferred types.
// Files that import other modules should be checked with CheckAll so those
// imports resolve; a lone Check still accepts a file with no imports.
func (c Config) Check(file *syntax.File) (*Program, []Diagnostic) {
	programs, diagnostics := c.CheckAll([]*syntax.File{file})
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

// CheckAll checks a set of modules together, resolving imports by path, rejecting
// cycles (S14), requiring pub targets (S15), and composing each importer's
// Requirements from imported PublicRows.
func (c Config) CheckAll(files []*syntax.File) (map[string]*Program, []Diagnostic) {
	return c.CheckAllCached(nil, files)
}

// CheckAllCached is CheckAll for a caller that checks many file sets which share
// modules, such as one file's variants over its unchanged imports. A module found
// in the cache with the same source, and with every import also reused, is not
// checked again: a module's result depends on its source, on what it imports and
// on the protocol implementations declared anywhere in the set, and the cache
// holds only results made under the same implementations. A nil cache checks
// everything.
func (c Config) CheckAllCached(cache *ModuleCache, files []*syntax.File) (map[string]*Program, []Diagnostic) {
	core, coreUnions := c.core()
	return checkAll(checkSettings{config: c, core: core, coreUnions: coreUnions}, cache, files)
}

// core is the core a check with this Config runs with: the embedded core, or
// the parse of CoreSource. A CoreSource that does not parse is a programming
// error in the caller, so it panics.
func (c Config) core() ([]syntax.Decl, []syntax.Union) {
	if c.CoreSource == "" {
		return syntax.Core(), syntax.CoreUnions()
	}
	file, diagnostics := syntax.ParseCore(c.CoreSource)
	if len(diagnostics) != 0 {
		panic("the Config core does not parse: " + diagnostics[0].Error())
	}
	return file.Declarations, file.Unions
}

// CheckAll checks a set of modules together with the zero Config.
func CheckAll(files []*syntax.File) (map[string]*Program, []Diagnostic) {
	return Config{}.CheckAll(files)
}

// CheckAllCached is CheckAllCached with the zero Config.
func CheckAllCached(cache *ModuleCache, files []*syntax.File) (map[string]*Program, []Diagnostic) {
	return Config{}.CheckAllCached(cache, files)
}

// ModuleCache holds the checked state of modules for CheckAllCached.
type ModuleCache struct {
	modules         map[string]*moduleState
	implementations string
	coreSource      string
}

// moduleState is one checked module and what a later check needs to reuse it.
type moduleState struct {
	source  string
	program *Program
	exports map[string]export
	// label is the label the module gives its importers, or nil when it is not a
	// resource module (design.md#module-label).
	label       *moduleLabel
	publicRow   types.Type
	checker     *Checker // retained only for constructor/type metadata at export time
	diagnostics []Diagnostic
}

type checkSettings struct {
	config     Config
	core       []syntax.Decl
	coreUnions []syntax.Union
}

func checkAll(settings checkSettings, cache *ModuleCache, files []*syntax.File) (map[string]*Program, []Diagnostic) {
	cfg := settings.config
	files = modulepath.WithEmbedded(files)
	byPath := map[string]*syntax.File{}
	for _, f := range files {
		byPath[normalizePath(f.Name)] = f
	}
	var diagnostics []Diagnostic
	color := map[string]int{} // 0 white, 1 gray, 2 black
	var order []string
	var visit func(string, syntax.Span) bool
	visit = func(path string, at syntax.Span) bool {
		switch color[path] {
		case 1:
			diagnostics = append(diagnostics, Diagnostic{
				File: path, Span: at, Name: "import",
				Message: "S14: import cycle",
			})
			return true
		case 2:
			return false
		}
		color[path] = 1
		file := byPath[path]
		if file == nil {
			color[path] = 2
			return false
		}
		for _, d := range file.Declarations {
			imp, ok := d.(*syntax.ImportDecl)
			if !ok {
				continue
			}
			target := modulepath.Resolve(path, imp.Path)
			if visit(target, imp.Span) {
				return true
			}
		}
		color[path] = 2
		order = append(order, path)
		return false
	}
	for path := range byPath {
		if color[path] == 0 {
			visit(path, syntax.Span{})
		}
	}

	diagnostics = append(diagnostics, hostDiagnostics(cfg.Host, byPath, order)...)
	globalImplementations, globalProtocols, registryDiagnostics := collectImplementations(settings, byPath, order)
	diagnostics = append(diagnostics, registryDiagnostics...)
	if cache != nil {
		if signature := implementationSignature(globalImplementations, files); cache.implementations != signature || cache.coreSource != cfg.CoreSource {
			cache.implementations, cache.coreSource = signature, cfg.CoreSource
			cache.modules = nil
		}
		if cache.modules == nil {
			cache.modules = map[string]*moduleState{}
		}
	}
	states := map[string]*moduleState{}
	reused := map[string]bool{}
	programs := map[string]*Program{}
	// registry lets the totality check of one module read the functions of the modules it imports.
	registry := map[string]*Checker{}

	for _, path := range order {
		file := byPath[path]
		if file == nil {
			continue
		}
		if cache != nil {
			if state := cache.modules[path]; state != nil && state.source == file.Source && importsReused(file, path, reused) {
				states[path], reused[path] = state, true
				registry[path] = state.checker
				diagnostics = append(diagnostics, state.diagnostics...)
				programs[path] = state.programCopy()
				continue
			}
		}
		c := newConfiguredChecker(path, cfg, settings.core, settings.coreUnions)
		c.externalImplementations = visibleImplementations(path, byPath, globalImplementations)
		c.totality.registry = registry
		registry[path] = c
		c.protocols = maps.Clone(globalProtocols)
		var importedRows []types.Type
		var importRefs []ImportRef
		var importedBindings []Binding
		refinedImports := map[string]Refinement{}
		brings, ambiguous := wildcardImports(file, declaredNameSet(file.Declarations), func(imp *syntax.ImportDecl) map[string]DeclarationID {
			dep, ok := states[modulepath.Resolve(path, imp.Path)]
			if !ok {
				return nil
			}
			ids := make(map[string]DeclarationID, len(dep.exports))
			for name, ex := range dep.exports {
				ids[name] = ex.identity
			}
			return ids
		})
		c.scope.ambiguous = ambiguous
		for _, d := range file.Declarations {
			imp, ok := d.(*syntax.ImportDecl)
			if !ok {
				continue
			}
			target := modulepath.Resolve(path, imp.Path)
			dep, ok := states[target]
			if !ok {
				if len(imp.Names) == 0 {
					diagnostics = append(diagnostics, Diagnostic{
						File: path, Span: imp.Span, Name: imp.Path,
						Message: "S16: import module not found: " + target,
					})
				}
				for _, n := range imp.Names {
					diagnostics = append(diagnostics, Diagnostic{
						File: path, Span: n.Span, Name: n.Text,
						Message: "S16: import module not found: " + target,
					})
				}
				continue
			}
			for label, service := range dep.checker.services {
				if RowHasLabel(dep.publicRow, label) {
					c.services[label] = service
				}
			}
			c.importModuleLabel(target, dep.label, imp.Span)
			// The default of target reads the labels of the modules it imports, and this file
			// builds that default, so it knows those labels too (design.md#build-captures).
			for label := range dep.checker.services {
				if inner, isModule := states[label]; isModule && label != target {
					c.importModuleLabel(label, inner.label, imp.Span)
				}
			}
			// The facts a signature of dep names may be declared in a module this one does not
			// import by name, so the whole registry comes along (design.md#module-facts-two-kinds).
			for key, fact := range dep.checker.allFacts {
				c.allFacts[key] = fact
			}
			// A refusal reads the predicate of a refined type that dep's types reach, though this
			// module never imports it by name.
			for key, info := range dep.checker.declaredRefinements {
				if info.module == dep.checker.file {
					info.predicate = dep.checker.qualifiedPredicate(info)
				}
				c.declaredRefinements[key] = info
			}
			listed := imp.Names
			switch {
			case imp.Namespace != "":
				listed = namespaceMembers(imp, dep)
				if bound, ok := c.scope.namespaces[imp.Namespace]; ok && modulepath.Resolve(path, bound.imp.Path) != target {
					diagnostics = append(diagnostics, Diagnostic{File: path, Span: imp.NamespaceSpan, Name: imp.Namespace,
						Message: "S7: namespace " + imp.Namespace + " already names " + strconv.Quote(bound.imp.Path)})
				}
				if named, ok := c.scope.moduleNames[target]; ok && named != imp.Namespace {
					diagnostics = append(diagnostics, Diagnostic{File: path, Span: imp.NamespaceSpan, Name: imp.Namespace,
						Message: "S7: " + strconv.Quote(imp.Path) + " is already imported as " + named + "; a file names one module by one namespace"})
				}
				c.scope.bindNamespace(imp, target, dep.publicMembers())
			case !imp.Braced:
				listed = brings[imp]
			}
			listed = withServiceDefaults(listed, dep)
			names := make([]string, 0, len(listed))
			for _, n := range listed {
				ex, found := dep.exports[n.Text]
				// A service label stays bare under a namespace: a row has one label
				// space, so a qualified label would name nothing a provide could
				// supply (design.md#namespace-imports).
				local := n.Text
				if !(found && ex.service) {
					local = imp.Qualified(n.Text)
				}
				if found && ex.public {
					for _, shape := range ex.shapes {
						c.importNamedTypeShape(shape)
					}
				}
				// A namespace binds its members once, above. Any other import binds each
				// name it brings.
				bindsNames := imp.Namespace == ""
				if found && ex.protocol != nil {
					c.protocols[ex.identity] = *ex.protocol
					if bindsNames {
						c.bindImportedDeclaration(local, ex.identity, n.Span)
					}
					continue
				}
				if found && ex.public && ex.service {
					service := dep.checker.services[n.Text]
					if layer := service.defaultLayer; layer != "" && !dep.exports[layer].public {
						diagnostics = append(diagnostics, Diagnostic{
							File: path, Span: n.Span, Name: n.Text,
							Message: "S15: a pub service's default layer " + layer + " is not pub, so " + n.Text + " cannot be imported",
						})
						continue
					}
					// The default layer is a value, so it is bound under the namespace.
					service.defaultLayer = imp.Qualified(service.defaultLayer)
					c.services[n.Text] = service
					continue
				}
				if !found || !ex.public {
					diagnostics = append(diagnostics, Diagnostic{
						File: path, Span: n.Span, Name: n.Text,
						Message: "S15: import names a binding that is not pub",
					})
					continue
				}
				if bindsNames {
					c.bindImportedDeclaration(local, ex.identity, n.Span)
				}
				imported := c.objectFor(ex.identity)
				if ex.refinement != nil {
					imported.refinement = new(*ex.refinement)
					c.typeParams[ex.identity] = ex.typeParams
					imported.typ, _, _ = c.localizeImportedExport(ex)
					names = append(names, local)
					refinedImports[local] = Refinement{Module: target, Text: ex.refinement.text}
					continue
				}
				if ex.fact != nil {
					imported.fact = new(*ex.fact)
					c.allFacts[FactKey{ex.fact.owner, n.Text}] = *ex.fact
					if ex.fact.body != nil {
						imported.predicateAlias = &predicateAliasInfo{params: ex.fact.params, body: ex.fact.body}
					}
					continue
				}
				if ex.alias != nil {
					c.typeParams[ex.identity] = ex.alias.params
					imported.alias = new(*ex.alias)
					continue
				}
				names = append(names, local)
				typ, qualified, ctor := c.localizeImportedExport(ex)
				importedBindings = append(importedBindings, Binding{Name: local, Type: typ, Imported: true})
				imported.importedMarked = ex.marked
				imported.typ = typ
				if ex.qualified.Type != nil {
					imported.scheme = &qualified
				}
				imported.monomorphic = containsMutableType(typ)
				if ctor != nil {
					c.setConstructor(ex.identity, *ctor)
					c.typeOwners[ctor.parent] = ex.owner
					// Constructor exports carry the parent's parameters so
					// instantiateConstructor can freshen rigid/<DeclarationID>/<param>
					// when the type head itself is not imported (local name wins, or
					// only the constructor is listed).
					c.typeParams[ctor.parent] = ex.typeParams
				}
				if ex.typeHead {
					c.typeParams[ex.identity] = ex.typeParams
					c.adtNames[ex.identity] = true
					c.typeOwners[ex.identity] = ex.owner
				}
				if len(ex.unionMembers) > 0 {
					c.unionMembers[ex.unionKey] = append([]string{}, ex.unionMembers...)
				}
			}
			importedRows = append(importedRows, dep.publicRow)
			importRefs = append(importRefs, ImportRef{Path: target, Names: names})
		}
		if c.scope.id("Option") == PreludeOptionDeclID {
			c.installPreludeOption()
		}
		diagnostics = append(diagnostics, c.namespaceClashes(file)...)
		program, _ := c.check(file)
		maps.Copy(program.Refinements, refinedImports)
		publicRow := modulePublicRow(file, program, c)
		reqs := []types.Type{publicRow}
		reqs = append(reqs, importedRows...)
		if program.Main != nil {
			if r, _, _, ok := c.effectRows(program.Main.Type); ok {
				reqs = append(reqs, r)
			}
		}
		program.PublicRow = publicRow
		program.Requirements = c.composeRows(syntax.Span{}, reqs)
		c.closeEffects(syntax.Span{}, "module requirements", types.EffectOf(types.Record(program.Requirements), types.RowEmpty{}, types.Unit))
		program.Requirements = c.u.Resolve(program.Requirements)
		diagnostics = append(diagnostics, c.diagnostics...)
		moduleDiagnostics := c.diagnostics
		program.Imports = importRefs
		// Mark imported bindings so the emitter does not redefine them.
		imported := map[string]bool{}
		for _, ref := range importRefs {
			for _, n := range ref.Names {
				imported[n] = true
			}
		}
		for i := range program.Bindings {
			if imported[program.Bindings[i].Name] {
				program.Bindings[i].Imported = true
			}
		}
		// An imported value binding carries its resolved type, so a checked build
		// can render a call to it from a requires clause (design.md#checked-run).
		program.Bindings = append(program.Bindings, importedBindings...)
		states[path] = &moduleState{
			source:      file.Source,
			program:     program,
			exports:     collectExports(file, program, c),
			label:       c.labelOfModule(file, program),
			publicRow:   publicRow,
			checker:     c,
			diagnostics: moduleDiagnostics,
		}
		programs[path] = program
		if cache != nil {
			cache.modules[path] = states[path]
			programs[path] = states[path].programCopy()
		}
	}
	// A rejects form is decided after every module is checked, because each
	// verdict is a check of the whole file set on a probe copy. Every module in
	// order has a program, including one whose own check failed, so every form
	// gets a verdict. The module's own diagnostics are returned with the verdicts,
	// and the callers that run tests stop at those diagnostics before any verdict
	// is read.
	for _, path := range order {
		program := programs[path]
		forms := rejectsTests(cfg, files, path, diagnostics)
		if len(forms) == 0 {
			continue
		}
		program.Tests = append(program.Tests, forms...)
		sortTestsBySource(program.Tests)
	}
	for _, program := range programs {
		program.ModulePaths = make([]string, len(files))
		for i, file := range files {
			program.ModulePaths[i] = file.Name
		}
	}
	return programs, diagnostics
}

type export struct {
	identity     DeclarationID
	typ          types.Type
	qualified    types.Qualified
	ctor         *constructor
	typeParams   []types.Param
	unionMembers []string
	unionKey     DeclarationID
	public       bool
	protocol     *protocolInfo
	alias        *aliasInfo
	fact         *factInfo
	shapes       []*namedTypeShape
	// refinement is set on a public refined type: the importer rebuilds the type's
	// refinement from it, and reads the predicate from it (design.md#checked-run).
	refinement *refinementInfo
	owner      string
	// typeHead says the export names a nominal type itself, as opposed to only a
	// constructor, a value, or an alias. `pub type Color = Red | Green` exports
	// `Color` as a type head with constructors Red and Green; `pub type V4 = { x:
	// int }` exports `V4` as both a constructor and a type head, because the
	// record's type and constructor share the name (design.md#type-and-
	// constructor-share-a-name). The importer seeds the type-head environment
	// from it, so the name resolves in an annotation and in a match. A nullary
	// type has nil typeParams, so this marker exists rather than inferring the
	// type head from a non-nil params slice.
	typeHead bool
	// parameters names the variables in the export that are declaration parameters
	// (skolems of the producing module). They keep their names on import, because
	// instantiateConstructor and expandAlias replace them by those names.
	// marked says the export is a `let stacksafe` function: an importer calls it with the
	// depth argument (design.md#stacksafe-exports).
	marked     bool
	parameters map[string]bool
	// service says the export is a `pub service`. It has no value: the importer
	// reads its declaration from the exporting module's services.
	service bool
}

// roots is every type in the export that can hold a variable.
func (ex export) roots() []types.Type {
	roots := []types.Type{ex.typ, ex.qualified.Type}
	for _, predicate := range ex.qualified.Predicates {
		roots = append(roots, predicate.Args...)
	}
	if ex.ctor != nil {
		roots = append(roots, ex.ctor.typ)
		for _, field := range ex.ctor.fields {
			roots = append(roots, field)
		}
	}
	return roots
}

func collectProtocolExports(file *syntax.File, c *Checker) map[string]protocolInfo {
	protocols := map[string]protocolInfo{}
	for _, declaration := range file.Declarations {
		protocol, ok := declaration.(*syntax.ProtocolDecl)
		if ok && protocol.Public {
			protocols[protocol.Name] = c.protocols[c.scope.id(protocol.Name)]
		}
	}
	return protocols
}

// publicNames lists the names a module exports. An import without braces brings
// exactly these. A value is public when it is marked pub or when a public
// signature names it, and both cases are read from the file's declarations.
func publicNames(file *syntax.File) map[string]bool {
	public := map[string]bool{}
	for _, d := range file.Declarations {
		switch d := d.(type) {
		case *syntax.ValueDecl:
			if d.Public {
				public[d.Name] = true
			}
		case *syntax.RecDecl:
			if d.Public {
				public[d.Name] = true
			}
		case *syntax.TypeSig:
			if d.Public {
				public[d.Name] = true
			}
		case *syntax.TypeDecl:
			if !d.Public {
				continue
			}
			public[d.Name] = true
			for _, ctor := range d.Constructors {
				public[ctor.Name] = true
			}
		case *syntax.AliasDecl:
			if d.Public {
				public[d.Name] = true
			}
		case *syntax.FactDecl:
			if d.Public {
				public[d.Name] = true
			}
		case *syntax.RefinedDecl:
			if d.Public {
				public[d.Name] = true
			}
		case *syntax.ErrorDecl:
			if d.Public {
				public[d.Name] = true
			}
		case *syntax.ServiceDecl:
			if d.Public {
				public[d.Name] = true
			}
		case *syntax.ProtocolDecl:
			if d.Public {
				public[d.Name] = true
			}
		case *syntax.ForeignDecl:
			if !d.Public {
				continue
			}
			for _, member := range d.Members {
				public[member.Name] = true
			}
		}
	}
	return public
}

func collectExports(file *syntax.File, program *Program, c *Checker) map[string]export {
	out := map[string]export{}
	public := publicNames(file)
	for _, b := range program.Bindings {
		if !public[b.Name] {
			continue
		}
		qualified := types.Qualified{Type: b.Type, Predicates: b.Dictionaries}
		if scheme := c.schemeOf(b.Name); scheme != nil {
			qualified = *scheme
		}
		out[b.Name] = export{typ: b.Type, qualified: qualified, public: true, marked: program.Marked[b.Name]}
	}
	// A bodiless member has a signature and no binding, and an importer calls it
	// through the module's label like any other member (design.md#bodiless-member).
	for name := range c.state.members.bodiless {
		if typ, ok := c.valueType(name); ok {
			qualified := types.Qualified{Type: typ}
			if scheme := c.schemeOf(name); scheme != nil {
				qualified = *scheme
			}
			out[name] = export{typ: typ, qualified: qualified, public: true}
		}
	}
	// A pub foreign block exports its value members as Quill values. Types are
	// exported by the type-head loop below from identities and inferred params
	// (design.md#foreign-export). Use program.Foreign's resolved Type so union
	// holes in error rows are filled the way emission sees them. Duplicate names
	// are already S7 at declaration collection, so each public member is new here.
	for _, binding := range program.Foreign {
		if !binding.Public || binding.Kind == syntax.ForeignType {
			continue
		}
		qualified := types.Qualified{Type: binding.Type}
		if existing := c.schemeOf(binding.Name); existing != nil {
			qualified.Predicates = existing.Predicates
		}
		out[binding.Name] = export{typ: binding.Type, qualified: qualified, public: true}
	}
	for name, protocol := range collectProtocolExports(file, c) {
		out[name] = export{public: true, protocol: &protocol}
	}
	for name := range c.services {
		if public[name] {
			out[name] = export{public: true, service: true}
		}
	}
	for id, ctor := range objectsWith(c, constructorOf) {
		name := id.Name
		if !public[name] || c.scope.id(name) != id {
			continue
		}
		isTypeHead := ctor.parent == c.scope.id(name)
		ex := export{typ: ctor.typ, ctor: &constructor{typ: ctor.typ, fields: ctor.fields, order: ctor.order, parent: ctor.parent, opaque: ctor.opaque, repr: ctor.repr}, public: true, owner: c.file, typeHead: isTypeHead}
		if params, ok := c.typeParams[ctor.parent]; ok {
			ex.typeParams = params
		}
		key := ctor.parent
		if members, ok := c.unionMembers[key]; ok {
			ex.unionMembers = members
			ex.unionKey = key
		}
		out[name] = ex
	}
	// Before the type-head loop below, which would export the name as a bare
	// type application and lose its refinement.
	for _, d := range file.Declarations {
		refined, ok := d.(*syntax.RefinedDecl)
		if !ok || !refined.Public {
			continue
		}
		info, _ := c.refinementNamed(refined.Name)
		out[refined.Name] = export{typ: refinedNamespace(info.module, refined.Name, info.base), typeParams: refined.Params, refinement: &info, public: true, owner: c.file}
	}
	for name, id := range c.scope.bare {
		params, isType := c.typeParams[id]
		if !isType {
			continue
		}
		if !public[name] {
			continue
		}
		if _, ok := out[name]; ok {
			continue
		}
		out[name] = export{typ: types.Apply{Con: c.namedConstructor(name)}, typeParams: params, public: true, owner: c.file, typeHead: true}
	}
	for id, fact := range objectsWith(c, factOf) {
		if !public[id.Name] || fact.owner != c.file {
			continue
		}
		out[id.Name] = export{fact: new(*fact), public: true, owner: c.file}
	}
	for id, alias := range objectsWith(c, aliasOf) {
		if !public[id.Name] || c.scope.id(id.Name) != id {
			continue
		}
		info := *alias
		info.target = c.expandAliases(alias.target)
		out[id.Name] = export{typeParams: alias.params, alias: &info, public: true, owner: c.file}
	}
	for name, declaration := range out {
		declaration.identity = c.scope.id(name)
		declaration.shapes = c.exportTypeShapes(declaration)
		declaration.parameters = c.u.Skolems(declaration.roots()...)
		out[name] = declaration
	}
	return out
}

// Exports retain the fields of types used in their signatures, including private
// types behind an alias. This metadata grants no constructor access, but lets the
// importing checker validate foreign results without trusting the host's facts.
func (c *Checker) exportTypeShapes(declaration export) []*namedTypeShape {
	var shapes []*namedTypeShape
	seen := map[DeclarationID]bool{}
	visit := func(t types.Type) {
		walkApplies(t, func(application types.Apply) {
			id := constructorID(application.Con)
			if seen[id] || (!c.adtNames[id] && c.namedTypeShapes[id] == nil) {
				return
			}
			seen[id] = true
			shapes = append(shapes, c.buildNamedTypeShape(id, map[DeclarationID]*namedTypeShape{}))
		})
	}
	visit(declaration.typ)
	visit(declaration.qualified.Type)
	for _, predicate := range declaration.qualified.Predicates {
		for _, argument := range predicate.Args {
			visit(argument)
		}
	}
	if declaration.alias != nil {
		visit(declaration.alias.target)
	}
	if declaration.protocol != nil {
		protocol := declaration.protocol.declaration
		constraints := append([]syntax.ProtocolConstraint(nil), protocol.Requires...)
		for _, method := range protocol.Methods {
			visit(method.Type)
			constraints = append(constraints, method.Constraints...)
		}
		for _, constraint := range constraints {
			for _, argument := range constraint.Args {
				visit(argument)
			}
		}
	}
	return shapes
}

// refinedNamespace is the type of a refined type's name used as a value: a record
// whose `check` maps the base to Option of the refined type. The declaring module
// and each module that imports the type build it here, so both read the type alike.
func refinedNamespace(module, name string, base types.Type) types.Type {
	refined := types.Refine(base, name, module)
	return types.Record(types.Row(
		types.Entry{Label: "check", Type: types.Function([]types.Type{base}, types.Apply{Con: types.Con{Module: PreludeOptionDeclID.Module, Name: PreludeOptionDeclID.Name, Params: []types.Param{{Name: "a"}}}, Args: []types.Type{refined}})},
	))
}

func modulePublicRow(file *syntax.File, program *Program, c *Checker) types.Type {
	var rows []types.Type
	for _, b := range program.Bindings {
		if !b.Public {
			continue
		}
		if r, ok := requirementOf(c.u.Resolve(b.Type)); ok {
			rows = append(rows, r)
		}
	}
	if len(rows) == 0 {
		return types.RowEmpty{}
	}
	row := c.composeRows(syntax.Span{}, rows)
	c.closeEffects(syntax.Span{}, "public requirements", types.EffectOf(types.Record(row), types.RowEmpty{}, types.Unit))
	return c.u.Resolve(row)
}

// requirementOf peels arrows to find an Effect's requirements row.
func requirementOf(t types.Type) (types.Type, bool) {
	for {
		f, ok := t.(types.Func)
		if !ok {
			break
		}
		t = f.Result()
	}
	r, _, _, ok := types.EffectParts(t)
	if !ok {
		return nil, false
	}
	record, ok := r.(types.RecordType)
	if !ok {
		return nil, false
	}
	return record.Row(), true
}

func normalizePath(path string) string {
	if path == "" {
		return path
	}
	return filepath.Clean(path)
}

// RowHasLabel reports whether a requirements row mentions label. Used by tests.
func RowHasLabel(row types.Type, label string) bool {
	for {
		switch r := row.(type) {
		case types.RecordType:
			row = r.Row()
		case types.RowExtend:
			if r.Label == label {
				return true
			}
			row = r.Tail()
		case types.RowCase:
			if r.Label == label {
				return true
			}
			row = r.Tail()
		default:
			return false
		}
	}
}

// programCopy is the module's program for a caller to change: the cache keeps the
// original, and a rejects form appends to Tests.
func (m *moduleState) programCopy() *Program {
	program := *m.program
	program.Tests = slices.Clip(program.Tests)
	return &program
}

// importsReused reports whether every module the file imports was reused in this
// check, so none of its inputs changed.
func importsReused(file *syntax.File, path string, reused map[string]bool) bool {
	for _, declaration := range file.Declarations {
		if imported, ok := declaration.(*syntax.ImportDecl); ok && !reused[modulepath.Resolve(path, imported.Path)] {
			return false
		}
	}
	return true
}

// implementationSignature names the protocol implementations of a file set by key,
// owner and source text, because every module sees every implementation.
func implementationSignature(implementations map[ImplementationKey]implementationInfo, files []*syntax.File) string {
	sources := map[string]string{}
	for _, file := range files {
		sources[normalizePath(file.Name)] = file.Source
	}
	keys := make([]ImplementationKey, 0, len(implementations))
	for key := range implementations {
		keys = append(keys, key)
	}
	slices.SortFunc(keys, func(a, b ImplementationKey) int { return strings.Compare(a.String(), b.String()) })
	var signature strings.Builder
	for _, key := range keys {
		info := implementations[key]
		span := info.declaration.Span
		signature.WriteString(key.String() + "\x00" + info.owner + "\x00")
		if source := sources[info.owner]; span.End.Offset <= len(source) {
			signature.WriteString(source[span.Start.Offset:span.End.Offset])
		}
		signature.WriteByte(0)
	}
	return signature.String()
}

// namespaceClashes reports each namespace of file whose name also names
// something `Ns.member` would read: a protocol, whose methods are read as
// `Sized.size`, or a value of record type, whose fields are read as
// `String.length`, `Option.map` or `Port.check`. Such a namespace would give
// `Ns.member` two readings. A type, a constructor or an error has no members, so
// it may share a namespace's name: `Stream.fold` is the namespace's and a bare
// `Stream` is the type, as Elm's `import Post exposing (Post)` reads. It runs
// after every import is bound and the prelude's Option is installed, so the
// order of the imports does not matter (design.md#namespace-shares-type-name).
func (c *Checker) namespaceClashes(file *syntax.File) []Diagnostic {
	local := declaredWithMembers(file.Declarations)
	var diagnostics []Diagnostic
	for _, declaration := range file.Declarations {
		imp, ok := declaration.(*syntax.ImportDecl)
		if !ok || imp.Namespace == "" {
			continue
		}
		name := imp.Namespace
		clash := ""
		if kind, ok := local[name]; ok {
			clash = kind + " in this file"
		} else if id, ok := c.scope.lookup(name); ok {
			_, protocol := c.protocols[id]
			_, refined := c.refinementNamed(name)
			t, bound := c.valueType(name)
			_, record := c.u.Resolve(t).(types.RecordType)
			fields := bound && record
			switch {
			case protocol:
				clash = "a protocol from an import of this file"
			case refined:
				clash = "a refined type from an import of this file"
			case fields && id.Module == coreModule:
				clash = name + " from the core"
			case fields:
				clash = "the value " + name + " from an import of this file"
			}
		}
		if clash != "" {
			diagnostics = append(diagnostics, Diagnostic{File: c.file, Span: imp.NamespaceSpan, Name: name,
				Message: "S7: namespace " + name + " has the name of " + clash + ", so " + name + ".name would have two readings"})
		}
	}
	return diagnostics
}

// namespaceMembers lists every public name of dep, in name order, for an import
// with a namespace. The spans point at the import, which is where a diagnostic
// about one of them belongs.
func namespaceMembers(imp *syntax.ImportDecl, dep *moduleState) []syntax.ImportedName {
	var members []syntax.ImportedName
	for _, name := range slices.Sorted(maps.Keys(dep.exports)) {
		if dep.exports[name].public {
			members = append(members, syntax.ImportedName{Span: imp.Span, Text: name})
		}
	}
	return members
}

// withServiceDefaults adds the default layer of each imported pub service to the
// import list. The importer builds the default from the layer's own binding
// (serviceLayerSpecs), so the binding must come across with the service. A default
// that is not pub is left out and reported at the service by the import loop.
func withServiceDefaults(listed []syntax.ImportedName, dep *moduleState) []syntax.ImportedName {
	out := slices.Clone(listed)
	for _, n := range listed {
		ex, found := dep.exports[n.Text]
		if !found || !ex.service {
			continue
		}
		layer := dep.checker.services[n.Text].defaultLayer
		if layer == "" || !dep.exports[layer].public || slices.ContainsFunc(out, func(m syntax.ImportedName) bool { return m.Text == layer }) {
			continue
		}
		out = append(out, syntax.ImportedName{Text: layer, Span: n.Span})
	}
	return out
}

// declaredWithMembers maps each name the declarations bind to something with
// members (a protocol, a refined type or a foreign value) to what it is. The
// file's own declarations are not in env when namespaceClashes runs, so it reads
// them from the syntax.
func declaredWithMembers(declarations []syntax.Decl) map[string]string {
	kinds := map[string]string{}
	for _, declaration := range declarations {
		switch d := declaration.(type) {
		case *syntax.ProtocolDecl:
			kinds[d.Name] = "a protocol"
		case *syntax.RefinedDecl:
			kinds[d.Name] = "a refined type"
		case *syntax.ForeignDecl:
			for _, member := range d.Members {
				if member.Kind != syntax.ForeignType {
					kinds[member.Name] = "a foreign value"
				}
			}
		}
	}
	return kinds
}

// publicMembers is each public declaration of the module by name, which is what
// a namespace that imports the module binds. A service is left out: its label
// stays bare (design.md#namespace-imports).
func (m *moduleState) publicMembers() map[string]DeclarationID {
	members := map[string]DeclarationID{}
	for name, ex := range m.exports {
		if ex.public && !ex.service {
			members[name] = ex.identity
		}
	}
	return members
}
