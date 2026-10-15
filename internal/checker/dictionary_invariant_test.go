package checker

import (
	"os"
	"path/filepath"
	"testing"

	"quill/internal/modulepath"
	"quill/internal/syntax"
)

// Each root is checked with its own import closure, so unrelated programs do
// not share implementation registries or influence whether a root is clean.
func TestCleanCorpusHasCompleteDictionaryElaboration(t *testing.T) {
	regressions, err := syntax.LoadRegressDir(regressDir(t))
	if err != nil {
		t.Fatal(err)
	}
	accepted := 0
	checkedAccepted := 0
	for _, regression := range regressions {
		if regression.Outcome != syntax.RegressAccepted {
			continue
		}
		accepted++
		t.Run(regression.ID, func(t *testing.T) {
			programs, diagnostics, parseErrors := checkDictionaryRoot(t, regression.Path)
			if len(parseErrors) != 0 || len(diagnostics) != 0 {
				t.Fatalf("accepted regression is not clean: parse=%v, check=%v", parseErrors, diagnostics)
			}
			checkedAccepted++
			for _, program := range programs {
				assertProgramDictionaries(t, program)
			}
		})
	}
	if accepted == 0 {
		t.Fatal("no accepted regressions")
	}
	roots := 0
	clean := 0
	var paths []string
	err = filepath.WalkDir("../../program", func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !entry.IsDir() && filepath.Ext(path) == ".quill" {
			paths = append(paths, path)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	imported := importedPaths(t, paths)
	for _, path := range paths {
		// A file another file imports is checked, with its dictionaries, as part
		// of that importer's closure; checking it again as a root repeats the work.
		if imported[normalizePath(path)] {
			continue
		}
		roots++
		t.Run(path, func(t *testing.T) {
			programs, diagnostics, parseErrors := checkDictionaryRoot(t, path)
			if len(parseErrors) != 0 || len(diagnostics) != 0 {
				t.Skipf("program is not clean: %d parse diagnostics, %d check diagnostics", len(parseErrors), len(diagnostics))
			}
			clean++
			for _, program := range programs {
				assertProgramDictionaries(t, program)
			}
		})
	}
	if roots == 0 || clean == 0 {
		t.Fatalf("program roots=%d, clean=%d", roots, clean)
	}
	t.Logf("checked dictionaries in %d/%d accepted regressions and %d/%d clean program roots", checkedAccepted, accepted, clean, roots)
}

func checkDictionaryRoot(t *testing.T, path string) (map[string]*Program, []Diagnostic, []syntax.Diagnostic) {
	t.Helper()
	files, err := modulepath.Load(path)
	if err != nil {
		t.Fatalf("load %s: %v", path, err)
	}
	var parseErrors []syntax.Diagnostic
	for _, file := range files {
		_, diagnostics := syntax.Parse(file.Name, file.Source)
		parseErrors = append(parseErrors, diagnostics...)
	}
	if len(parseErrors) != 0 {
		return nil, nil, parseErrors
	}
	programs, diagnostics := CheckAll(files)
	return programs, diagnostics, nil
}

func mustRead(t *testing.T, path string) string {
	t.Helper()
	source, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return string(source)
}

func assertProgramDictionaries(t *testing.T, program *Program) {
	t.Helper()
	for _, binding := range program.Bindings {
		assertExpressionDictionaries(t, binding.Value)
	}
	if program.Main != nil {
		assertExpressionDictionaries(t, program.Main.Value)
	}
	for _, implementation := range program.Implementations {
		for _, source := range implementation.Superclasses {
			assertDictionaryArgument(t, source)
		}
		for _, method := range implementation.Methods {
			assertExpressionDictionaries(t, method.Value)
		}
	}
}

func assertDictionaryArgument(t *testing.T, source DictionaryArgument) {
	t.Helper()
	switch source := source.(type) {
	case nil:
		t.Fatal("clean program contains a nil dictionary argument")
	case AppliedImplementationDictionary:
		for _, argument := range source.Arguments {
			assertDictionaryArgument(t, argument)
		}
	case ImplementationDictionary, ParameterDictionary, ProjectionDictionary, GatherRecordDictionary:
	default:
		t.Fatalf("unhandled dictionary argument %T", source)
	}
}

func assertExpressionDictionaries(t *testing.T, expression Expr) {
	t.Helper()
	if expression == nil {
		return
	}
	info := expression.Info()
	if len(info.Dictionaries) != len(info.Predicates) {
		t.Fatalf("dictionary/predicate count differs at %v: %d/%d", info.Span, len(info.Dictionaries), len(info.Predicates))
	}
	for _, source := range info.Dictionaries {
		assertDictionaryArgument(t, source)
	}
	switch expression := expression.(type) {
	case *Name, *Literal:
	case *Lambda:
		assertExpressionDictionaries(t, expression.Body)
	case *Call:
		assertExpressionDictionaries(t, expression.Function)
		for _, argument := range expression.Arguments {
			assertExpressionDictionaries(t, argument)
		}
	case *Construct:
		for _, field := range expression.Fields {
			assertExpressionDictionaries(t, field.Value)
		}
	case *Record:
		for _, field := range expression.Fields {
			assertExpressionDictionaries(t, field.Value)
		}
	case *Update:
		assertExpressionDictionaries(t, expression.Base)
		for _, field := range expression.Fields {
			assertExpressionDictionaries(t, field.Value)
		}
	case *Select:
		assertExpressionDictionaries(t, expression.Value)
	case *Unary:
		assertExpressionDictionaries(t, expression.Operand)
	case *Binary:
		assertExpressionDictionaries(t, expression.Left)
		assertExpressionDictionaries(t, expression.Right)
	case *Range:
		assertExpressionDictionaries(t, expression.Lo)
		assertExpressionDictionaries(t, expression.Hi)
	case *Match:
		assertExpressionDictionaries(t, expression.Value)
		for _, arm := range expression.Arms {
			assertExpressionDictionaries(t, arm.Body)
		}
	case *Do:
		for _, step := range expression.Steps {
			assertExpressionDictionaries(t, step.Value)
		}
	case *Provide:
		assertExpressionDictionaries(t, expression.LayersExpr)
		assertExpressionDictionaries(t, expression.Body)
	case *Let:
		for _, binding := range expression.Bindings {
			assertExpressionDictionaries(t, binding.Value)
		}
		assertExpressionDictionaries(t, expression.Body)
	case *If:
		assertExpressionDictionaries(t, expression.Condition)
		assertExpressionDictionaries(t, expression.Then)
		assertExpressionDictionaries(t, expression.Else)
	case *Array:
		for _, element := range expression.Elements {
			assertExpressionDictionaries(t, element.Value)
		}
	case *Tuple:
		for _, element := range expression.Elements {
			assertExpressionDictionaries(t, element)
		}
	default:
		t.Fatalf("unhandled checked expression %T", expression)
	}
}

// importedPaths returns the normalized paths that some file in paths imports.
func importedPaths(t *testing.T, paths []string) map[string]bool {
	t.Helper()
	imported := map[string]bool{}
	for _, path := range paths {
		file, _ := syntax.Parse(path, mustRead(t, path))
		if file == nil {
			continue
		}
		for _, name := range modulepath.Imports(file) {
			imported[normalizePath(name)] = true
		}
	}
	return imported
}
