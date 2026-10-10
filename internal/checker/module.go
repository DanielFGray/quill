package checker

import (
	"io"
	"maps"
	"path/filepath"
	"slices"
	"strings"

	"quill/internal/modulepath"
	"quill/internal/syntax"
	"quill/internal/types"
)

// Config is the checker's configuration, as go/types takes a Config value
// (Config.Trace, Config.Error) and checks through its method. The zero Config
// is the default: no unfold trace, the embedded core. Only a caller that sets
// a field constructs one.
type Config struct {
	// ExplainUnfold, when set, receives a plain-text block for each demand
	// the facts in hand failed to entail. A nil writer is the off state.
	ExplainUnfold io.Writer
	// CoreSource is a replacement for the embedded core's source. Empty
	// means the embedded core. A non-empty source is parsed under the
	// core's file name, so its spans name the core file.
	CoreSource string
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
	// A cached module skips the proof search the trace reports on.
	if c.ExplainUnfold != nil {
		cache = nil
	}
	settings := checkSettings{config: c, core: c.core()}
	// Imported proofs can unfold definitions from modules with no local lemmas.
	// Collect certified bodies first, then check every module with that set.
	programs, diagnostics, verified, unfoldTypes, needed := checkAll(settings, cache, 0, files, unfolding{})
	if !needed {
		return programs, diagnostics
	}
	programs, diagnostics, _, _, _ = checkAll(settings, cache, 1, files, unfolding{definitions: verified, types: unfoldTypes})
	return programs, diagnostics
}

// core is the core a check with this Config runs with: the embedded core, or
// the parse of CoreSource. A CoreSource that does not parse is a programming
// error in the caller, so it panics.
func (c Config) core() []syntax.Decl {
	if c.CoreSource == "" {
		return syntax.Core()
	}
	file, diagnostics := syntax.ParseCore(c.CoreSource)
	if len(diagnostics) != 0 {
		panic("the Config core does not parse: " + diagnostics[0].Error())
	}
	return file.Declarations
}

// CheckAll checks a set of modules together with the zero Config.
func CheckAll(files []*syntax.File) (map[string]*Program, []Diagnostic) {
	return Config{}.CheckAll(files)
}

// CheckAllCached is CheckAllCached with the zero Config.
func CheckAllCached(cache *ModuleCache, files []*syntax.File) (map[string]*Program, []Diagnostic) {
	return Config{}.CheckAllCached(cache, files)
}

// ModuleCache holds the checked state of modules for CheckAllCached. The first
// pass of a check finds the lemma bodies and the second proves with them, so each
// pass has its own entries.
type ModuleCache struct {
	passes          [2]map[string]*moduleState
	implementations string
	coreSource      string
}

// moduleState is one checked module and what a later check needs to reuse it.
type moduleState struct {
	source      string
	program     *Program
	exports     map[string]export
	publicRow   types.Type
	checker     *Checker // retained only for constructor/type metadata at export time
	diagnostics []Diagnostic
	verified    map[DeclarationID]unfoldFunction
	unfoldTypes map[DeclarationID]types.Type
	needed      bool
}

type checkSettings struct {
	config Config
	core   []syntax.Decl
}

type unfolding struct {
	definitions map[DeclarationID]unfoldFunction
	types       map[DeclarationID]types.Type
}

func checkAll(settings checkSettings, cache *ModuleCache, pass int, files []*syntax.File, unfold unfolding) (map[string]*Program, []Diagnostic, map[DeclarationID]unfoldFunction, map[DeclarationID]types.Type, bool) {
	cfg := settings.config
	unfoldDefinitions, unfoldTypes := unfold.definitions, unfold.types
	byPath := map[string]*syntax.File{}
	for _, f := range files {
		byPath[normalizePath(f.Name)] = f
	}
	var diagnostics []Diagnostic
	globalImplementations := map[string]implementationInfo{}
	for path, file := range byPath {
		for _, declaration := range file.Declarations {
			implementation, ok := declaration.(*syntax.ImplementDecl)
			if !ok || len(implementation.Args) != 1 {
				continue
			}
			_, head, valid := implementationHead(implementation.Args)
			if !valid || !implementationContextVariablesValid(implementation) {
				continue
			}
			key := implementation.Protocol + "/" + head
			if prior, duplicate := globalImplementations[key]; duplicate {
				diagnostics = append(diagnostics, Diagnostic{File: path, Span: implementation.Span, Name: implementation.Protocol, Message: "protocol: duplicate implementation for " + prior.head})
				continue
			}
			globalImplementations[key] = implementationInfo{declaration: implementation, protocol: implementation.Protocol, head: head, owner: path, context: syntaxPredicates(implementation.Context)}
		}
	}
	if cache != nil {
		if signature := implementationSignature(globalImplementations, files); cache.implementations != signature || cache.coreSource != cfg.CoreSource {
			cache.implementations = signature
			cache.coreSource = cfg.CoreSource
			cache.passes = [2]map[string]*moduleState{}
		}
		if cache.passes[pass] == nil {
			cache.passes[pass] = map[string]*moduleState{}
		}
	}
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

	states := map[string]*moduleState{}
	reused := map[string]bool{}
	programs := map[string]*Program{}
	verified := map[DeclarationID]unfoldFunction{}
	verifiedTypes := map[DeclarationID]types.Type{}
	neededUnfolding := false

	for _, path := range order {
		file := byPath[path]
		if file == nil {
			continue
		}
		if cache != nil {
			if state := cache.passes[pass][path]; state != nil && state.source == file.Source && importsReused(file, path, reused) {
				states[path], reused[path] = state, true
				diagnostics = append(diagnostics, state.diagnostics...)
				neededUnfolding = neededUnfolding || state.needed
				for id, definition := range state.verified {
					verified[id] = definition
				}
				for id, typ := range state.unfoldTypes {
					verifiedTypes[id] = typ
				}
				programs[path] = state.programCopy()
				continue
			}
		}
		c := newConfiguredChecker(path, cfg, settings.core)
		c.externalImplementations = globalImplementations
		c.unfoldDefinitions = unfoldDefinitions
		if unfoldTypes != nil {
			c.unfoldTypes = unfoldTypes
		}
		c.unfoldingEnabled = unfoldDefinitions != nil
		var importedRows []types.Type
		var importRefs []ImportRef
		var importedBindings []Binding
		refinedImports := map[string]Refinement{}
		for _, d := range file.Declarations {
			imp, ok := d.(*syntax.ImportDecl)
			if !ok {
				continue
			}
			target := modulepath.Resolve(path, imp.Path)
			dep, ok := states[target]
			if !ok {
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
			names := make([]string, 0, len(imp.Names))
			for _, n := range imp.Names {
				ex, found := dep.exports[n.Text]
				if found && ex.protocol != nil {
					c.protocols[n.Text] = *ex.protocol
					c.bindImportedDeclaration(n.Text, ex.identity, n.Span)
					continue
				}
				if !found || !ex.public {
					diagnostics = append(diagnostics, Diagnostic{
						File: path, Span: n.Span, Name: n.Text,
						Message: "S15: import names a binding that is not pub",
					})
					continue
				}
				if ex.refinement != nil {
					c.bindImportedDeclaration(n.Text, ex.identity, n.Span)
					c.refinements[n.Text] = *ex.refinement
					c.typeParams[n.Text] = ex.typeParams
					c.env[n.Text] = ex.typ
					names = append(names, n.Text)
					refinedImports[n.Text] = Refinement{Module: target, Text: ex.refinement.text}
					continue
				}
				if ex.alias != nil {
					c.bindImportedDeclaration(n.Text, ex.identity, n.Span)
					c.typeParams[n.Text] = ex.alias.params
					c.aliases[n.Text] = *ex.alias
					continue
				}
				names = append(names, n.Text)
				importedBindings = append(importedBindings, Binding{Name: n.Text, Type: ex.typ, Imported: true})
				c.bindImportedDeclaration(n.Text, ex.identity, n.Span)
				c.env[n.Text] = ex.typ
				if ex.qualified.Type != nil {
					c.schemes[n.Text] = ex.qualified
				}
				c.monomorphic[n.Text] = types.ContainsConstructor(ex.typ, "Ref", "Map")
				if ex.ctor != nil {
					c.constructors[n.Text] = *ex.ctor
					c.typeOwners[ex.ctor.parent] = ex.owner
				}
				if ex.typeHead {
					c.typeParams[n.Text] = ex.typeParams
					c.adtNames[n.Text] = true
					c.typeOwners[n.Text] = ex.owner
					if ex.shape != nil {
						c.importNamedTypeShape(ex.shape)
					}
				}
				if len(ex.unionMembers) > 0 {
					c.unionMembers[ex.unionKey] = append([]string{}, ex.unionMembers...)
				}
			}
			importedRows = append(importedRows, dep.publicRow)
			importRefs = append(importRefs, ImportRef{Path: target, Names: names})
		}
		program, _ := c.check(file)
		maps.Copy(program.Refinements, refinedImports)
		neededUnfolding = neededUnfolding || c.unfoldNeeded
		for id, definition := range c.verifiedUnfolding {
			verified[id] = definition
		}
		for id, typ := range c.unfoldTypes {
			verifiedTypes[id] = typ
		}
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
		// An imported value binding carries its resolved type, so the emitter can
		// drop a lemma import from the import clause by type (design.md#lemmas):
		// the exporting module erased the lemma's definition and export.
		program.Bindings = append(program.Bindings, importedBindings...)
		program.Verified = verifiedSignatures(verified)
		states[path] = &moduleState{
			source:      file.Source,
			program:     program,
			exports:     collectExports(file, program, c),
			publicRow:   publicRow,
			checker:     c,
			diagnostics: moduleDiagnostics,
			verified:    c.verifiedUnfolding,
			unfoldTypes: c.unfoldTypes,
			needed:      c.unfoldNeeded,
		}
		programs[path] = program
		if cache != nil {
			cache.passes[pass][path] = states[path]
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
	return programs, diagnostics, verified, verifiedTypes, neededUnfolding
}

type export struct {
	identity     DeclarationID
	typ          types.Type
	qualified    types.Qualified
	ctor         *constructor
	typeParams   []types.Param
	unionMembers []string
	unionKey     string
	public       bool
	protocol     *protocolInfo
	alias        *aliasInfo
	shape        *namedTypeShape
	// refinement is set on a public refined type: the importer rebuilds the type's
	// refinement from it, and reads the predicate from it (design.md#checked-run).
	refinement *refinementInfo
	owner      string
	// typeHead says the export names a nominal type itself, as opposed to only a
	// constructor, a value, or an alias. `pub type Color = | Red | Green` exports
	// `Color` as a type head with constructors Red and Green; `pub type V4 = { x:
	// int }` exports `V4` as both a constructor and a type head, because the
	// record's type and constructor share the name (design.md#type-and-
	// constructor-share-a-name). The importer seeds the type-head environment
	// from it, so the name resolves in an annotation and in a match. A nullary
	// type has nil typeParams, so this marker exists rather than inferring the
	// type head from a non-nil params slice.
	typeHead bool
}

func collectProtocolExports(file *syntax.File, c *Checker) map[string]protocolInfo {
	protocols := map[string]protocolInfo{}
	for _, declaration := range file.Declarations {
		protocol, ok := declaration.(*syntax.ProtocolDecl)
		if ok && protocol.Public {
			protocols[protocol.Name] = c.protocols[protocol.Name]
		}
	}
	return protocols
}

func collectExports(file *syntax.File, program *Program, c *Checker) map[string]export {
	out := map[string]export{}
	public := map[string]bool{}
	for _, d := range file.Declarations {
		switch d := d.(type) {
		case *syntax.ValueDecl:
			if d.Public || c.publicSigs[d.Name] {
				public[d.Name] = true
			}
		case *syntax.RecDecl:
			if d.Public || c.publicSigs[d.Name] {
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
		case *syntax.RefinedDecl:
			if d.Public {
				public[d.Name] = true
			}
		case *syntax.ErrorDecl:
			if d.Public {
				public[d.Name] = true
			}
		}
	}
	for _, b := range program.Bindings {
		if !public[b.Name] {
			continue
		}
		qualified, ok := c.schemes[b.Name]
		if !ok {
			qualified = types.Qualified{Type: b.Type, Predicates: b.Dictionaries}
		}
		out[b.Name] = export{typ: b.Type, qualified: qualified, public: true}
	}
	for name, protocol := range collectProtocolExports(file, c) {
		out[name] = export{public: true, protocol: &protocol}
	}
	for name, ctor := range c.constructors {
		if !public[name] {
			continue
		}
		isTypeHead := ctor.parent == name
		var shape *namedTypeShape
		if isTypeHead {
			shape = c.namedTypeShape(ctor.parent)
		}
		ex := export{typ: ctor.typ, ctor: &constructor{typ: ctor.typ, fields: ctor.fields, order: ctor.order, parent: ctor.parent, repr: ctor.repr}, public: true, owner: c.file, typeHead: isTypeHead, shape: shape}
		if params, ok := c.typeParams[ctor.parent]; ok {
			ex.typeParams = params
		}
		key := types.Print(types.Apply{Con: types.NewCon(ctor.parent)})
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
		info := c.refinements[refined.Name]
		out[refined.Name] = export{typ: refinedNamespace(refined.Name, info.base), typeParams: refined.Params, refinement: &info, public: true, owner: c.file}
	}
	for name, params := range c.typeParams {
		if !public[name] {
			continue
		}
		if _, ok := out[name]; ok {
			continue
		}
		out[name] = export{typ: types.Apply{Con: types.NewCon(name, params...)}, typeParams: params, public: true, owner: c.file, typeHead: true, shape: c.namedTypeShape(name)}
	}
	for name, alias := range c.aliases {
		if !public[name] {
			continue
		}
		info := alias
		out[name] = export{typeParams: alias.params, alias: &info, public: true, owner: c.file}
	}
	for name, declaration := range out {
		declaration.identity = c.identities[name]
		out[name] = declaration
	}
	return out
}

// refinedNamespace is the type of a refined type's name used as a value: a record
// whose `check` maps the base to Option of the refined type. The declaring module
// and each module that imports the type build it here, so both read the type alike.
func refinedNamespace(name string, base types.Type) types.Type {
	refined := types.Refined{Name: name, Base: base}
	return types.Record(types.Row(
		types.Entry{Label: "check", Type: types.Function([]types.Type{base}, types.Apply{Con: types.NewCon("Option", types.Param{Name: "a"}), Args: []types.Type{refined}})},
	))
}

func (c *Checker) importDeclaration(name string, id DeclarationID) {
	c.identities[name] = id
}

func (c *Checker) bindImportedDeclaration(name string, id DeclarationID, span syntax.Span) {
	if existing, ok := c.identities[name]; ok && existing.Module == coreModule && !c.shadowableCore[existing] {
		c.report(span, name, "S7: duplicate declaration", nil, nil)
	}
	c.importDeclaration(name, id)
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
// verifiedSignatures keeps the type of each verified function. The decider's
// unfolding table holds whole definitions, which the emitter does not need.
func verifiedSignatures(verified map[DeclarationID]unfoldFunction) map[DeclarationID]types.Type {
	signatures := make(map[DeclarationID]types.Type, len(verified))
	for id, definition := range verified {
		signatures[id] = definition.typ
	}
	return signatures
}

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
func implementationSignature(implementations map[string]implementationInfo, files []*syntax.File) string {
	sources := map[string]string{}
	for _, file := range files {
		sources[normalizePath(file.Name)] = file.Source
	}
	keys := make([]string, 0, len(implementations))
	for key := range implementations {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	var signature strings.Builder
	for _, key := range keys {
		info := implementations[key]
		span := info.declaration.Span
		signature.WriteString(key + "\x00" + info.owner + "\x00")
		if source := sources[info.owner]; span.End.Offset <= len(source) {
			signature.WriteString(source[span.Start.Offset:span.End.Offset])
		}
		signature.WriteByte(0)
	}
	return signature.String()
}
