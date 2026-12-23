package checker

import (
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"quill/internal/modulepath"
	"quill/internal/syntax"
	"quill/internal/testutil"
	"quill/internal/types"
)

// TestEnumerateIllTypedDeclaredSites replaces each call argument and function
// result whose declared type is concrete with a literal of another type, and
// requires the checker to reject the variant. scripts/nightly runs it; a change's
// gate skips it (testutil.RequireSweep).
func TestEnumerateIllTypedDeclaredSites(t *testing.T) {
	testutil.RequireSweep(t)
	all, accepted, err := enumerateCorpus(t)
	if err != nil {
		t.Fatal(err)
	}
	programs, diagnostics := CheckAll(accepted)
	if len(diagnostics) != 0 {
		t.Fatalf("accepted corpus has %d diagnostics", len(diagnostics))
	}
	filesByPath := map[string]*syntax.File{}
	for _, file := range accepted {
		filesByPath[normalizePath(file.Name)] = file
	}

	var sites []enumerateSite
	siteCounts := map[string]int{"call argument": 0, "function result": 0, "typed let": 0}
	for _, file := range accepted {
		program := programs[normalizePath(file.Name)]
		if program == nil {
			continue
		}
		callIDs := enumerateCallDeclarations(program)
		callSites := enumerateCallSites(file, callIDs, filesByPath)
		resultSites := enumerateFunctionResultSites(file)
		sites = append(sites, callSites...)
		sites = append(sites, resultSites...)
		for _, site := range callSites {
			siteCounts[site.kind]++
		}
		for _, site := range resultSites {
			siteCounts[site.kind]++
		}
	}
	// The syntax tree has no type annotation on a local let binding. P30 parses
	// only `name = expression`, so this corpus has no typed-let mutation sites.

	var attempts []enumerateAttempt
	unresolvedAliases := 0
	for _, site := range sites {
		replacements, unresolved := enumerateLiterals(site.expected, site.file, filesByPath)
		if unresolved {
			unresolvedAliases++
			continue
		}
		for _, replacement := range replacements {
			attempts = append(attempts, enumerateAttempt{site: site, replacement: replacement})
		}
	}
	byFile := map[string][]enumerateAttempt{}
	for _, attempt := range attempts {
		byFile[attempt.site.file.Name] = append(byFile[attempt.site.file.Name], attempt)
	}
	// Each file runs as a parallel subtest and writes only its own slot; the
	// group returns when all have finished, and the tally below reads the slots.
	results := make([]enumerateFileResult, len(accepted))
	t.Run("files", func(t *testing.T) {
		for i, file := range accepted {
			t.Run(file.Name, func(t *testing.T) {
				t.Parallel()
				results[i] = enumerateFile(file, byFile[file.Name], accepted)
			})
		}
	})
	var holes []string
	variants, parseRejected, rejectedLocal, rejectedElsewhere := 0, 0, 0, 0
	for _, r := range results {
		variants += r.variants
		parseRejected += r.parseRejected
		rejectedLocal += r.rejectedLocal
		rejectedElsewhere += r.rejectedElsewhere
		holes = append(holes, r.holes...)
	}

	// Holes are printed before the allowlist comparison so a new finding can be
	// clustered and reviewed before it is recorded.
	sort.Strings(holes)
	t.Logf("files scanned: %d; accepted files: %d; call arguments: %d; function results: %d; typed lets: %d; unresolved aliases: %d; variants tried: %d; parse rejected: %d; checker rejected locally: %d; rejected elsewhere: %d; holes: %d", len(all), len(accepted), siteCounts["call argument"], siteCounts["function result"], siteCounts["typed let"], unresolvedAliases, variants, parseRejected, rejectedLocal, rejectedElsewhere, len(holes))
	if variants > 0 && parseRejected*100 > variants*2 {
		t.Fatalf("%d of %d variants failed to parse, above the 2%% limit", parseRejected, variants)
	}
	for _, hole := range holes {
		t.Logf("accepted: %s", hole)
	}
	allowlist, err := os.ReadFile("testdata/enumerate-allow.txt")
	if err != nil {
		t.Fatal(err)
	}
	got, want := strings.TrimSpace(strings.Join(holes, "\n")), strings.TrimSpace(string(allowlist))
	if got != want {
		t.Fatalf("enumerated holes differ from testdata/enumerate-allow.txt\nwant:\n%s\ngot:\n%s", want, got)
	}
}

type enumerateSite struct {
	file     *syntax.File
	span     syntax.Span
	context  syntax.Span
	kind     string
	expected types.Type
}

type enumerateAttempt struct {
	site        enumerateSite
	replacement string
}

// enumerateFileResult is what the variants of one file found.
type enumerateFileResult struct {
	variants, parseRejected, rejectedLocal, rejectedElsewhere int
	holes                                                     []string
}

// enumerateFile checks the variants of one file, at most enumerateVariantLimit
// of them, each with the file's imports from accepted. It shuffles choices in
// place, so the caller passes a slice no other file shares.
func enumerateFile(file *syntax.File, choices []enumerateAttempt, accepted []*syntax.File) enumerateFileResult {
	var result enumerateFileResult
	if limit := enumerateVariantLimit(file); len(choices) > limit {
		seed := int64(0x6e756c6c)
		for _, b := range []byte(file.Name) {
			seed = seed*31 + int64(b)
		}
		rng := rand.New(rand.NewSource(seed))
		rng.Shuffle(len(choices), func(i, j int) { choices[i], choices[j] = choices[j], choices[i] })
		choices = choices[:limit]
	}
	moduleSet := enumerateDependencies(file, accepted)
	// A variant changes one file; its imports check once for all its variants.
	cache := &ModuleCache{}
	for _, attempt := range choices {
		result.variants++
		span := attempt.site.span
		source := file.Source[:span.Start.Offset] + attempt.replacement + file.Source[span.End.Offset:]
		variant, parseErrors := syntax.Parse(file.Name, source)
		if len(parseErrors) != 0 {
			result.parseRejected++
			continue
		}
		variantFiles := append([]*syntax.File(nil), moduleSet...)
		for i, dependency := range variantFiles {
			if dependency.Name == file.Name {
				variantFiles[i] = variant
				break
			}
		}
		_, checkErrors := CheckAllCached(cache, variantFiles)
		if len(checkErrors) != 0 {
			local := false
			for _, diagnostic := range checkErrors {
				if diagnostic.File == variant.Name && (enumerateOverlaps(diagnostic.Span, span) || enumerateOverlaps(diagnostic.Span, attempt.site.context)) {
					local = true
					break
				}
			}
			if local {
				result.rejectedLocal++
			} else {
				result.rejectedElsewhere++
			}
			continue
		}
		original := file.Source[span.Start.Offset:span.End.Offset]
		result.holes = append(result.holes, fmt.Sprintf("%s:%d [%s] %q -> %q; checker accepted a replacement with an incompatible declared type", filepath.ToSlash(file.Name), span.Start.Line, attempt.site.kind, original, attempt.replacement))
	}
	return result
}

func enumerateCallSites(file *syntax.File, callIDs map[string]DeclarationID, files map[string]*syntax.File) []enumerateSite {
	declarations := enumerateDeclaredFunctions(files)
	var sites []enumerateSite
	var walk func(syntax.Expr)
	walk = func(expr syntax.Expr) {
		if expr == nil {
			return
		}
		switch e := expr.(type) {
		case *syntax.Call:
			if id, ok := callIDs[enumerateSpanKey(e.Info().Span)]; ok {
				if declaration, found := declarations[id]; found {
					if fn, ok := declaration.annotation.(types.Func); ok && enumerateParametersAreConcrete(fn) {
						parameters := fn.Parameters()
						for i, arg := range e.Arguments {
							if i < len(parameters) {
								sites = append(sites, enumerateSite{file: file, span: arg.Info().Span, context: e.Info().Span, kind: "call argument", expected: parameters[i]})
							}
						}
					}
				}
			}
			walk(e.Function)
			for _, arg := range e.Arguments {
				walk(arg)
			}
		case *syntax.Lambda:
			walk(e.Body)
		case *syntax.Construct:
			walk(e.Constructor)
			for _, field := range e.Fields {
				walk(field.Value)
			}
		case *syntax.RecordExpr:
			walk(e.Base)
			for _, field := range e.Fields {
				walk(field.Value)
			}
		case *syntax.Select:
			walk(e.Value)
		case *syntax.Unary:
			walk(e.Operand)
		case *syntax.Binary:
			walk(e.Left)
			walk(e.Right)
		case *syntax.RangeExpr:
			walk(e.Lo)
			walk(e.Hi)
		case *syntax.MatchExpr:
			walk(e.Value)
			for _, arm := range e.Arms {
				walk(arm.Body)
			}
		case *syntax.DoExpr:
			for _, step := range e.Steps {
				walk(step.Value)
			}
		case *syntax.ProvideExpr:
			walk(e.Layers)
			walk(e.Body)
		case *syntax.LetExpr:
			for _, binding := range e.Bindings {
				walk(binding.Value)
			}
			walk(e.Body)
		case *syntax.IfExpr:
			walk(e.Condition)
			walk(e.Then)
			walk(e.Else)
		case *syntax.Array:
			for _, element := range e.Elements {
				walk(element.Value)
			}
		case *syntax.Tuple:
			for _, element := range e.Elements {
				walk(element)
			}
		}
	}
	for _, declaration := range file.Declarations {
		switch d := declaration.(type) {
		case *syntax.ValueDecl:
			walk(d.Body)
		case *syntax.RecDecl:
			walk(d.Body)
		case *syntax.MainDecl:
			walk(d.Body)
		case *syntax.ImplementDecl:
			for _, method := range d.Methods {
				walk(method.Body)
			}
		}
	}
	return sites
}

type enumerateDeclaration struct{ annotation types.Type }

func enumerateDeclaredFunctions(files map[string]*syntax.File) map[DeclarationID]enumerateDeclaration {
	declarations := map[DeclarationID]enumerateDeclaration{}
	for path, file := range files {
		signatures := map[string]types.Type{}
		for _, declaration := range file.Declarations {
			if sig, ok := declaration.(*syntax.TypeSig); ok {
				signatures[sig.Name] = sig.Type
			}
		}
		for _, declaration := range file.Declarations {
			var name string
			var annotation types.Type
			switch d := declaration.(type) {
			case *syntax.ValueDecl:
				name, annotation = d.Name, d.Type
			case *syntax.RecDecl:
				name, annotation = d.Name, d.Type
			}
			if signature := signatures[name]; signature != nil {
				annotation = signature
			}
			if name != "" && annotation != nil {
				declarations[DeclarationID{Module: path, Name: name}] = enumerateDeclaration{annotation}
			}
		}
	}
	return declarations
}

func enumerateFunctionResultSites(file *syntax.File) []enumerateSite {
	signatures := map[string]types.Type{}
	for _, declaration := range file.Declarations {
		if sig, ok := declaration.(*syntax.TypeSig); ok {
			signatures[sig.Name] = sig.Type
		}
	}
	var sites []enumerateSite
	for _, declaration := range file.Declarations {
		var name string
		var body syntax.Expr
		var annotation types.Type
		switch d := declaration.(type) {
		case *syntax.ValueDecl:
			name, body, annotation = d.Name, d.Body, d.Type
		case *syntax.RecDecl:
			name, body, annotation = d.Name, d.Body, d.Type
		}
		if signature := signatures[name]; signature != nil {
			annotation = signature
		}
		fn, ok := annotation.(types.Func)
		if !ok || enumerateHasTypeVariable(fn.Result()) {
			continue
		}
		returned, ok := enumerateFunctionBody(body, len(fn.Parameters()))
		if ok {
			sites = append(sites, enumerateSite{file: file, span: returned.Info().Span, context: returned.Info().Span, kind: "function result", expected: fn.Result()})
		}
	}
	return sites
}

func enumerateFunctionBody(body syntax.Expr, parameterCount int) (syntax.Expr, bool) {
	remaining := parameterCount
	for {
		lambda, ok := body.(*syntax.Lambda)
		if !ok || remaining == 0 {
			return nil, false
		}
		remaining -= len(lambda.Parameters)
		if remaining < 0 {
			return nil, false
		}
		body = lambda.Body
		if remaining == 0 {
			return body, true
		}
	}
}

func enumerateParametersAreConcrete(fn types.Func) bool {
	for _, parameter := range fn.Parameters() {
		if enumerateHasTypeVariable(parameter) {
			return false
		}
	}
	return true
}

func enumerateHasTypeVariable(typ types.Type) bool {
	switch t := typ.(type) {
	case types.Var, types.ApplyVar, types.RowVar:
		return true
	case types.Apply:
		for _, arg := range t.Args {
			if enumerateHasTypeVariable(arg) {
				return true
			}
		}
	case types.Func:
		for _, arg := range t.Parameters() {
			if enumerateHasTypeVariable(arg) {
				return true
			}
		}
		return enumerateHasTypeVariable(t.Result())
	case types.RecordType:
		return enumerateHasTypeVariable(t.Row())
	case types.RowExtend:
		return enumerateHasTypeVariable(t.Value()) || enumerateHasTypeVariable(t.Tail())
	case types.RowCase:
		return enumerateHasTypeVariable(t.Value()) || enumerateHasTypeVariable(t.Tail())
	case types.Slotted:
		return enumerateHasTypeVariable(t.Rest())
	}
	return false
}

func enumerateLiterals(expected types.Type, file *syntax.File, files map[string]*syntax.File) ([]string, bool) {
	base, resolved := enumerateResolvedBase(expected, file, files, map[string]bool{})
	if !resolved {
		return nil, true
	}
	choices := []struct {
		name, source string
		kind         uint8
	}{{"int", "0", 0}, {"string", `"x"`, 1}, {"bool", "true", 2}, {"unit", "()", 3}, {"record", `{ value: 0 }`, 4}}
	result := make([]string, 0, len(choices))
	for _, choice := range choices {
		if base != choice.kind {
			result = append(result, choice.source)
		}
	}
	return result, false
}

func enumerateResolvedBase(typ types.Type, file *syntax.File, files map[string]*syntax.File, seen map[string]bool) (uint8, bool) {
	switch t := typ.(type) {
	case types.Primitive:
		switch types.Print(t) {
		case "int":
			return 0, true
		case "string":
			return 1, true
		case "bool":
			return 2, true
		case "unit":
			return 3, true
		}
	case types.RecordType:
		return 4, true
	case types.Slotted:
		return enumerateResolvedBase(t.Rest(), file, files, seen)
	case types.Apply:
		if len(t.Args) == 0 && !seen[t.Con.Name] {
			seen[t.Con.Name] = true
			for _, declaration := range file.Declarations {
				if alias, ok := declaration.(*syntax.AliasDecl); ok && alias.Name == t.Con.Name && len(alias.Params) == 0 {
					return enumerateResolvedBase(alias.Target, file, files, seen)
				}
				if refined, ok := declaration.(*syntax.RefinedDecl); ok && refined.Name == t.Con.Name && len(refined.Params) == 0 {
					return enumerateResolvedBase(refined.Base, file, files, seen)
				}
			}
			for _, declaration := range file.Declarations {
				imp, ok := declaration.(*syntax.ImportDecl)
				if !ok {
					continue
				}
				for _, imported := range imp.Names {
					if imported.Text != t.Con.Name {
						continue
					}
					dep := files[normalizePath(modulepath.Resolve(normalizePath(file.Name), imp.Path))]
					if dep == nil {
						continue
					}
					for _, target := range dep.Declarations {
						if alias, ok := target.(*syntax.AliasDecl); ok && alias.Name == imported.Text && len(alias.Params) == 0 {
							return enumerateResolvedBase(alias.Target, dep, files, seen)
						}
						if refined, ok := target.(*syntax.RefinedDecl); ok && refined.Name == imported.Text && len(refined.Params) == 0 {
							return enumerateResolvedBase(refined.Base, dep, files, seen)
						}
					}
				}
			}
		}
	}
	return 255, true
}

func enumerateOverlaps(a, b syntax.Span) bool {
	return a.Start.Offset <= b.End.Offset && b.Start.Offset <= a.End.Offset
}

func enumerateCallDeclarations(program *Program) map[string]DeclarationID {
	result := map[string]DeclarationID{}
	var walk func(Expr)
	walk = func(expr Expr) {
		if expr == nil {
			return
		}
		switch e := expr.(type) {
		case *Call:
			if name, ok := e.Function.(*Name); ok {
				result[enumerateSpanKey(e.Info().Span)] = name.Declaration
			}
			walk(e.Function)
			for _, arg := range e.Arguments {
				walk(arg)
			}
		case *Construct:
			for _, field := range e.Fields {
				walk(field.Value)
			}
		case *Record:
			for _, field := range e.Fields {
				walk(field.Value)
			}
		case *Update:
			walk(e.Base)
			for _, field := range e.Fields {
				walk(field.Value)
			}
		case *Select:
			walk(e.Value)
		case *Unary:
			walk(e.Operand)
		case *Binary:
			walk(e.Left)
			walk(e.Right)
		case *Range:
			walk(e.Lo)
			walk(e.Hi)
		case *Match:
			walk(e.Value)
			for _, arm := range e.Arms {
				walk(arm.Body)
			}
		case *Do:
			for _, step := range e.Steps {
				walk(step.Value)
			}
		case *Provide:
			walk(e.LayersExpr)
			walk(e.Body)
		case *Let:
			for _, binding := range e.Bindings {
				walk(binding.Value)
			}
			walk(e.Body)
		case *If:
			walk(e.Condition)
			walk(e.Then)
			walk(e.Else)
		case *Array:
			for _, element := range e.Elements {
				walk(element.Value)
			}
		case *Tuple:
			for _, element := range e.Elements {
				walk(element)
			}
		case *Lambda:
			walk(e.Body)
		}
	}
	for _, binding := range program.Bindings {
		walk(binding.Value)
	}
	if program.Main != nil {
		walk(program.Main.Value)
	}
	for _, implementation := range program.Implementations {
		for _, method := range implementation.Methods {
			walk(method.Value)
		}
	}
	return result
}

func enumerateSpanKey(span syntax.Span) string {
	return fmt.Sprintf("%d:%d", span.Start.Offset, span.End.Offset)
}

// enumerateVariantLimit is how many mutated variants of a file the test checks.
// Each variant rechecks the whole file, and a file that states proofs
// (`Proof<...>`) discharges them again each time, at 0.1 to 0.4 s a variant where
// an ordinary file costs a few milliseconds. The 13 proof files in the corpus
// took 80 of the test's 114 s at 40 variants each. The sites of a proof file
// are ordinary call arguments and function results, so a few variants of each
// exercise the same type rules.
func enumerateVariantLimit(file *syntax.File) int {
	if strings.Contains(file.Source, "Proof<") {
		return 6
	}
	return 40
}

func enumerateCorpus(t *testing.T) ([]*syntax.File, []*syntax.File, error) {
	t.Helper()
	decls, err := syntax.LoadRegressReaching(filepath.Join("..", "..", "regress"), syntax.RegressCheck)
	if err != nil {
		return nil, nil, err
	}
	files := make([]*syntax.File, 0, len(decls))
	for _, decl := range decls {
		file, diagnostics := syntax.Parse(decl.Path, decl.Source)
		if len(diagnostics) == 0 {
			files = append(files, file)
		}
	}
	var paths []string
	if err := filepath.WalkDir(filepath.Join("..", "..", "program"), func(path string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if !entry.IsDir() && filepath.Ext(path) == ".quill" {
			paths = append(paths, path)
		}
		return nil
	}); err != nil {
		return nil, nil, err
	}
	sort.Strings(paths)
	for _, path := range paths {
		source, err := os.ReadFile(path)
		if err != nil {
			return nil, nil, err
		}
		file, diagnostics := syntax.Parse(path, string(source))
		if len(diagnostics) == 0 {
			files = append(files, file)
		}
	}
	// A file imports modules outside the walked directories, such as the standard
	// library; the loader finds them as `quill check` does.
	imported, err := modulepath.LoadMissing(files)
	if err != nil {
		return nil, nil, err
	}
	files = append(files, imported...)
	_, diagnostics := CheckAll(files)
	bad := map[string]bool{}
	for _, diagnostic := range diagnostics {
		bad[filepath.Clean(diagnostic.File)] = true
	}
	// A file that imports a rejected module cannot be checked without it, so the
	// accepted corpus is closed under imports.
	byPath := make(map[string]*syntax.File, len(files))
	for _, file := range files {
		byPath[normalizePath(file.Name)] = file
	}
	for changed := true; changed; {
		changed = false
		for _, file := range files {
			if bad[filepath.Clean(file.Name)] {
				continue
			}
			for _, declaration := range file.Declarations {
				imp, ok := declaration.(*syntax.ImportDecl)
				if !ok {
					continue
				}
				if dependency := byPath[normalizePath(modulepath.Resolve(normalizePath(file.Name), imp.Path))]; dependency != nil && bad[filepath.Clean(dependency.Name)] {
					bad[filepath.Clean(file.Name)] = true
					changed = true
					break
				}
			}
		}
	}
	accepted := make([]*syntax.File, 0, len(files))
	for _, file := range files {
		if !bad[filepath.Clean(file.Name)] {
			accepted = append(accepted, file)
		}
	}
	return files, accepted, nil
}

func enumerateDependencies(root *syntax.File, accepted []*syntax.File) []*syntax.File {
	byPath := make(map[string]*syntax.File, len(accepted))
	for _, file := range accepted {
		byPath[normalizePath(file.Name)] = file
	}
	selected := map[string]*syntax.File{}
	var visit func(*syntax.File)
	visit = func(file *syntax.File) {
		path := normalizePath(file.Name)
		if selected[path] != nil {
			return
		}
		selected[path] = file
		for _, declaration := range file.Declarations {
			if imp, ok := declaration.(*syntax.ImportDecl); ok {
				if dependency := byPath[normalizePath(modulepath.Resolve(path, imp.Path))]; dependency != nil {
					visit(dependency)
				}
			}
		}
	}
	visit(root)
	result := make([]*syntax.File, 0, len(selected))
	for _, file := range selected {
		result = append(result, file)
	}
	sort.Slice(result, func(i, j int) bool { return result[i].Name < result[j].Name })
	return result
}
