package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"quill/internal/testutil"
	"strconv"
	"strings"
	"testing"

	"quill/internal/checker"
	"quill/internal/inspect"
	"quill/internal/syntax"
)

func TestCoreDiagnosticUsesItsEditedSourceInTextAndJSON(t *testing.T) {
	coreSource, ok := syntax.BuiltinSource(syntax.CoreFileName)
	if !ok {
		t.Fatal("embedded core source is unavailable")
	}
	edited := strings.Replace(coreSource, "name: string, message:", "name: string, name: string, message:", 1)
	if edited == coreSource {
		t.Fatal("the core no longer holds the line this test edits")
	}
	coreSource = edited
	files := []inspect.SourceFile{{Name: "user.quill", Source: "main = ok(1)\n"}}
	result := inspect.Compile(inspect.Input{
		Files:      files,
		CoreSource: coreSource,
	})
	if len(result.Diagnostics) == 0 {
		t.Fatal("edited core produced no diagnostic")
	}
	diagnostic := result.Diagnostics[0]
	if diagnostic.File != syntax.CoreFileName || !strings.Contains(diagnostic.Message, "duplicate label") {
		t.Fatalf("diagnostic = %+v, want duplicate label in %s", diagnostic, syntax.CoreFileName)
	}
	if !strings.Contains(diagnostic.Text, "name: string, name: string, message:") {
		t.Fatalf("diagnostic text does not quote edited core line:\n%s", diagnostic.Text)
	}
	checked := []entryCheck{{entry: "user.quill", files: files, diagnostics: result.Diagnostics}}
	var textOut, textErr bytes.Buffer
	if err := writeCheck(checked, false, &textOut, &textErr); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(textErr.String(), "core.quill:") || !strings.Contains(textErr.String(), "name: string, name: string, message:") {
		t.Fatalf("plain output does not identify and quote the edited core:\n%s", textErr.String())
	}
	var jsonOut, jsonErr bytes.Buffer
	if err := writeCheck(checked, true, &jsonOut, &jsonErr); err != nil {
		t.Fatal(err)
	}
	var report struct {
		Diagnostics []inspect.Diagnostic `json:"diagnostics"`
	}
	if err := json.Unmarshal(jsonOut.Bytes(), &report); err != nil {
		t.Fatalf("invalid JSON diagnostics: %v\n%s", err, jsonOut.String())
	}
	jsonDiagnostics := report.Diagnostics
	if len(jsonDiagnostics) != 1 || jsonDiagnostics[0].File != syntax.CoreFileName || !strings.Contains(jsonDiagnostics[0].Text, "name: string, name: string, message:") {
		t.Fatalf("JSON diagnostics = %+v, want one diagnostic in %s", jsonDiagnostics, syntax.CoreFileName)
	}
}

func TestBuildWritesEachModuleWithItsRuntimeImport(t *testing.T) {
	out := t.TempDir()
	if err := build("../../testdata/j-do-failure.quill", inspect.Input{Runtime: "/rt/index.js"}, out); err != nil {
		t.Fatal(err)
	}
	js, err := os.ReadFile(filepath.Join(out, "j-do-failure.js"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(js), `from "/rt/index.js"`) {
		t.Fatalf("the runtime specifier is not the one given:\n%s", js)
	}
	if _, err := os.Stat(filepath.Join(out, "j-do-failure.js.map")); err != nil {
		t.Fatal(err)
	}
}

func TestCheckIntFlagAddsChecksOnlyWhenRequested(t *testing.T) {
	dir := t.TempDir()
	entry := filepath.Join(dir, "numbers.quill")
	if err := os.WriteFile(entry, []byte("main = do { ok(9007199254740991 + 1) }\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	plain, checked := filepath.Join(dir, "plain"), filepath.Join(dir, "checked")
	runtime, err := filepath.Abs("../../runtime/js/index.js")
	if err != nil {
		t.Fatal(err)
	}
	if err := build(entry, inspect.Input{Runtime: runtime}, plain); err != nil {
		t.Fatal(err)
	}
	if err := build(entry, inspect.Input{Runtime: runtime, CheckInt: true}, checked); err != nil {
		t.Fatal(err)
	}
	plainJS, err := os.ReadFile(filepath.Join(plain, "numbers.js"))
	if err != nil {
		t.Fatal(err)
	}
	checkedJS, err := os.ReadFile(filepath.Join(checked, "numbers.js"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(plainJS), "$checkInt") || !strings.Contains(string(plainJS), "9007199254740991 + 1") {
		t.Fatalf("default build changed arithmetic emission:\n%s", plainJS)
	}
	if !strings.Contains(string(checkedJS), "$checkInt(\"+\", 9007199254740991, 1)") {
		t.Fatalf("-check-int did not wrap int addition:\n%s", checkedJS)
	}
	if _, err := testutil.NodeCommand(nil, "node", "--version").Output(); err != nil {
		t.Skip("node is not on the PATH; checked build runtime test needs node")
	}
	runner := `import { $run } from "./numbers.js";
const exit = await $run();
const [cause] = exit.cause();
if (!cause.isDefect() || !String(cause).includes("int + out of range: 9007199254740991 + 1")) {
  throw new Error("checked build did not return the int defect: " + String(cause));
}`
	runnerPath := filepath.Join(checked, "run.mjs")
	if err := os.WriteFile(runnerPath, []byte(runner), 0o600); err != nil {
		t.Fatal(err)
	}
	if output, err := testutil.NodeCommand(nil, "node", runnerPath).CombinedOutput(); err != nil {
		t.Fatalf("node: %v\n%s", err, output)
	}
}

func TestCheckMatchesRegressOutcomes(t *testing.T) {
	decls, err := syntax.LoadRegressDir("../../regress")
	if err != nil {
		t.Fatal(err)
	}
	count := 0
	for _, decl := range decls {
		if decl.Outcome == "" {
			continue
		}
		count++
		files, loadErr := inspect.LoadFiles(decl.Path)
		if loadErr != nil {
			t.Fatalf("check(%s): %v", filepath.Base(decl.Path), loadErr)
		}
		// A file declares the build host it is checked for; no host is a server build.
		result := inspect.Compile(inspect.Input{Files: files, Host: checker.Host(decl.Host)})
		wantError := decl.Outcome == syntax.RegressRejected
		if rejected := len(result.Diagnostics) > 0; rejected != wantError {
			t.Errorf("check(%s) rejected = %t, want %t", filepath.Base(decl.Path), rejected, wantError)
		}
	}
	if count == 0 {
		t.Fatal("no regress files declare an outcome")
	}
}

func TestCheckDiagnosticIncludesSourceLineAndCaret(t *testing.T) {
	results, err := check([]string{"../../testdata/g-rejected.quill"})
	if err != nil {
		t.Fatal(err)
	}
	requireDiagnostic(t, results, "g-rejected.quill", 21, 8, "S4")
	if text := checkText(results); !strings.Contains(text, "^") {
		t.Fatalf("text rendering has no caret:\n%s", text)
	}
}

// requireDiagnostic fails unless results holds a diagnostic in the file whose base
// name is file, starting at line and column, whose message contains message.
func requireDiagnostic(t *testing.T, results []entryCheck, file string, line, col int, message string) {
	t.Helper()
	diagnostics := allDiagnostics(results)
	for _, d := range diagnostics {
		if filepath.Base(d.File) == file && d.Span.Start.Line == line && d.Span.Start.Col == col && strings.Contains(d.Message, message) {
			return
		}
	}
	t.Fatalf("no diagnostic at %s:%d:%d containing %q in %+v", file, line, col, message, diagnostics)
}

func TestBuildReportsDiagnosticsWithTheirPosition(t *testing.T) {
	err := build("../../testdata/g-rejected.quill", inspect.Input{Runtime: "rt"}, t.TempDir())
	if err == nil || !strings.Contains(err.Error(), "g-rejected.quill:21:8: S4") {
		t.Fatalf("want the S4 diagnostic at its position, got %v", err)
	}
}

func TestBuildReportsInitializerCycleWithPositionAndPath(t *testing.T) {
	dir := t.TempDir()
	entry := filepath.Join(dir, "entry.quill")
	source := `protocol Lookup<a> { get: a -> int }
implement Lookup<int> { get = n -> b }
a = Lookup.get(1)
b = a + 1
main = ok(())
`
	if err := os.WriteFile(entry, []byte(source), 0o644); err != nil {
		t.Fatal(err)
	}
	err := build(entry, inspect.Input{Runtime: "rt"}, t.TempDir())
	if err == nil {
		t.Fatal("build accepted a cycle through a protocol dictionary")
	}
	message := err.Error()
	if !strings.Contains(message, "entry.quill:3:") || !strings.Contains(message, "a -> b -> a") {
		t.Fatalf("cycle diagnostic lacks source position or ordered members: %v", err)
	}
}

// Discovery reads the parser's ImportDecl nodes, so text that only looks like
// an import inside a string or a comment discovers nothing.
func TestWithImportsIgnoresImportLikeTextInStringsAndComments(t *testing.T) {
	dir := t.TempDir()
	entry := filepath.Join(dir, "entry.quill")
	if err := os.WriteFile(entry, []byte(phantomImportLikeSource()), 0o644); err != nil {
		t.Fatal(err)
	}
	files, err := inspect.LoadFiles(entry)
	if err != nil {
		t.Fatalf("text resembling an import caused a filesystem read: %v", err)
	}
	if len(files) != 1 || files[0].Name != filepath.Join(dir, "entry.quill") {
		names := make([]string, len(files))
		for i, f := range files {
			names[i] = f.Name
		}
		t.Fatalf("discovered %v, want only the entry", names)
	}
}

// The phantom-import source is malformed: the same text through a full build
// reports the entry's parse diagnostic, never a missing phantom module.
// Gathering invents no imports, and the compiler owns parser diagnostics.
func TestBuildReportsParseDiagnosticForImportLikeText(t *testing.T) {
	dir := t.TempDir()
	entry := filepath.Join(dir, "entry.quill")
	if err := os.WriteFile(entry, []byte(phantomImportLikeSource()), 0o644); err != nil {
		t.Fatal(err)
	}
	err := build(entry, inspect.Input{Runtime: "rt"}, t.TempDir())
	if err == nil {
		t.Fatal("a malformed entry built successfully")
	}
	if !strings.Contains(err.Error(), "entry.quill:2:") || strings.Contains(err.Error(), "import module not found") {
		t.Fatalf("want the entry's parse diagnostic with no phantom module, got %v", err)
	}
}

// The parser reads an import declaration anywhere it stands, including
// indented from column zero.
func TestBuildLoadsIndentedImports(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "lib.quill"), []byte("pub origin = 1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "entry.quill"), []byte("  import \"lib.quill\" { origin }\nx = origin\nmain = ok(x)\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	out := t.TempDir()
	if err := build(filepath.Join(dir, "entry.quill"), inspect.Input{Runtime: "/rt/index.js"}, out); err != nil {
		t.Fatalf("an indented import did not load: %v", err)
	}
	for _, name := range []string{"entry.js", "lib.js"} {
		if _, err := os.Stat(filepath.Join(out, name)); err != nil {
			t.Fatalf("want %s written, got %v", name, err)
		}
	}
}

func TestLiterateModulesImportAndRun(t *testing.T) {
	if _, err := testutil.NodeCommand(nil, "node", "--version").Output(); err != nil {
		t.Skip("node is not on PATH")
	}
	dir := t.TempDir()
	librarySource := "````text\n```quill\nhidden = @\n````\n" +
		"~~~text\n```quill\nhidden = @\n~~~\n" +
		"<!--\n```quill\nhidden = @\n-->\n" +
		"# Library\n\n```quill\npub value = 42\n```\n"
	if err := os.WriteFile(filepath.Join(dir, "lib.quill.md"), []byte(librarySource), 0o644); err != nil {
		t.Fatal(err)
	}
	entry := filepath.Join(dir, "entry.quill.md")
	entrySource := "# Entry\n\n```quill\nimport \"lib.quill.md\" { value }\ntest \"imported value\" = expect(value == 42)\n```\n"
	if err := os.WriteFile(entry, []byte(entrySource), 0o644); err != nil {
		t.Fatal(err)
	}
	parsed, parseDiagnostics := syntax.Parse("entry.quill.md", entrySource)
	if len(parseDiagnostics) != 0 || len(parsed.Declarations) != 2 {
		t.Fatalf("parsed %d declarations with diagnostics %v", len(parsed.Declarations), parseDiagnostics)
	}
	runtime, err := filepath.Abs("../../runtime/js/index.js")
	if err != nil {
		t.Fatal(err)
	}
	var output strings.Builder
	status, err := runTests([]string{entry}, runtime, &output)
	if err != nil || status != 0 || !strings.Contains(output.String(), "ok entry.quill.md: imported value") {
		t.Fatalf("status %d, err %v, output %q", status, err, output.String())
	}
	files, err := inspect.LoadFiles(entry)
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 2 || files[1].Name != filepath.Join(dir, "lib.quill.md") {
		t.Fatalf("loaded files %v, want entry and lib.quill.md", fileNames(files))
	}
	out := t.TempDir()
	if err := build(entry, inspect.Input{Runtime: runtime}, out); err != nil {
		t.Fatalf("build literate module graph: %v", err)
	}
	for _, name := range []string{"entry.js", "lib.js"} {
		if _, err := os.Stat(filepath.Join(out, name)); err != nil {
			t.Fatalf("missing emitted module %s: %v", name, err)
		}
	}
}

func TestLiterateTypeErrorUsesMarkdownPosition(t *testing.T) {
	dir := t.TempDir()
	entry := filepath.Join(dir, "bad.quill.md")
	source := "# Example\n\n```quill\nvalue: string = 1\n```\n"
	if err := os.WriteFile(entry, []byte(source), 0o644); err != nil {
		t.Fatal(err)
	}
	results, err := check([]string{entry})
	if err != nil {
		t.Fatal(err)
	}
	requireDiagnostic(t, results, "bad.quill.md", 4, 17, "is declared string")
}

func TestBuildAndTestRejectModuleOutputCollisions(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "lib.quill"), []byte("pub first = 1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "lib.quill.md"), []byte("```quill\npub second = 2\n```\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	entry := filepath.Join(dir, "entry.quill")
	entrySource := "import \"lib.quill\" { first }\nimport \"lib.quill.md\" { second }\ntest \"both\" = expect(first + second == 3)\n"
	if err := os.WriteFile(entry, []byte(entrySource), 0o644); err != nil {
		t.Fatal(err)
	}
	runtime, err := filepath.Abs("../../runtime/js/index.js")
	if err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(dir, "out")
	err = build(entry, inspect.Input{Runtime: runtime}, out)
	if err == nil || !strings.Contains(err.Error(), strconv.Quote(filepath.Join(dir, "lib.quill"))) || !strings.Contains(err.Error(), strconv.Quote(filepath.Join(dir, "lib.quill.md"))) {
		t.Fatalf("build error does not name both colliding sources: %v", err)
	}
	if _, err := os.Stat(out); !os.IsNotExist(err) {
		t.Fatalf("build created output before reporting collision: %v", err)
	}
	var output strings.Builder
	if _, err := runTests([]string{entry}, runtime, &output); err == nil || !strings.Contains(err.Error(), strconv.Quote(filepath.Join(dir, "lib.quill.md"))) || !strings.Contains(err.Error(), strconv.Quote(filepath.Join(dir, "lib.quill"))) {
		t.Fatalf("test runner error does not name both colliding sources: %v", err)
	}
}

// Gathering passes a malformed entry through to the compiler instead of
// succeeding without it.
func TestBuildReportsMalformedSourceDiagnostics(t *testing.T) {
	dir := t.TempDir()
	entry := filepath.Join(dir, "entry.quill")
	if err := os.WriteFile(entry, []byte("x =\nmain = ok(())\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	err := build(entry, inspect.Input{Runtime: "rt"}, t.TempDir())
	if err == nil || !strings.Contains(err.Error(), "entry.quill:") {
		t.Fatalf("want the entry's parse diagnostic, got %v", err)
	}
}

// phantomImportLikeSource holds import-like text inside a string and a line
// comment. The grammar has no block comment (P1 is `--` to end of line), so
// the comment half uses a line comment; the string half holds a line that
// starts with import.
func phantomImportLikeSource() string {
	return "text = \"first\nimport \"phantom-string.quill\" { ghost }\nlast\"\n-- import \"phantom-comment.quill\" { ghost }\nmain = ok(())\n"
}

// writeNestedFixture writes the transitive nested fixture and returns its
// directory and entry path: the entry imports lib/a and lib/b by
// paths relative to the entry, while lib/a imports b beside itself. The entry's lib/b
// import uses a non-canonical spelling that names the same file.
func writeNestedFixture(t *testing.T) (string, string) {
	t.Helper()
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "lib"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "lib", "b.quill"), []byte("pub value = 7\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "lib", "a.quill"), []byte("import \"b.quill\" { value }\npub result = value\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	entry := filepath.Join(dir, "entry.quill")
	if err := os.WriteFile(entry, []byte("import \"lib/a.quill\" { result }\nimport \"lib/./b.quill\" { value }\nmain = ok(result + value)\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir, entry
}

// Discovery resolves each relative import from its importer's directory and
// names every source by its cleaned absolute path. Spellings that name one file
// visit it once.
func TestWithImportsResolvesTransitiveImportsRelativeToImporter(t *testing.T) {
	dir, entry := writeNestedFixture(t)
	files, err := inspect.LoadFiles(entry)
	if err != nil {
		t.Fatalf("a nested transitive import did not load: %v", err)
	}
	wantNames := []string{entry, filepath.Join(dir, "lib/a.quill"), filepath.Join(dir, "lib/b.quill")}
	if len(files) != len(wantNames) {
		t.Fatalf("discovered %v, want %v", fileNames(files), wantNames)
	}
	for i, want := range wantNames {
		if files[i].Name != want {
			t.Fatalf("discovered %v, want %v", fileNames(files), wantNames)
		}
	}
	byName := map[string]string{}
	for _, f := range files {
		byName[f.Name] = f.Source
	}
	if byName[filepath.Join(dir, "lib/b.quill")] != "pub value = 7\n" {
		t.Fatalf("lib/b.quill holds %q, want the file beside its importer", byName[filepath.Join(dir, "lib/b.quill")])
	}
	if !strings.Contains(byName[filepath.Join(dir, "lib/a.quill")], "import \"b.quill\"") {
		t.Fatalf("lib/a.quill holds %q, want the transitive import", byName[filepath.Join(dir, "lib/a.quill")])
	}
}

// A nested build keeps the entry-rooted tree and runs it: each module's
// JavaScript and source map land beside its Quill source's relative path,
// the entry imports its nested modules by their tree paths with the runtime
// specifier as given, and the emitted entry executes under Node. The
// transitive import resolves beside its importer, so lib/a.js imports ./b.js
// while the entry imports ./lib/a.js and ./lib/b.js.
func TestBuildNestedTransitiveModulesExecute(t *testing.T) {
	_, entry := writeNestedFixture(t)
	runtime, err := filepath.Abs("../../runtime/js/index.js")
	if err != nil {
		t.Fatal(err)
	}
	out := t.TempDir()
	if err := build(entry, inspect.Input{Runtime: runtime}, out); err != nil {
		t.Fatalf("a nested transitive import did not build: %v", err)
	}
	for _, name := range []string{"entry.js", "lib/a.js", "lib/b.js", "entry.js.map", "lib/a.js.map", "lib/b.js.map"} {
		if _, err := os.Stat(filepath.Join(out, name)); err != nil {
			t.Fatalf("want %s written, got %v", name, err)
		}
	}
	entryJS, err := os.ReadFile(filepath.Join(out, "entry.js"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(entryJS), `from "./lib/a.js"`) {
		t.Fatalf("the entry does not import its nested module:\n%s", entryJS)
	}
	if !strings.Contains(string(entryJS), `from "`+runtime+`"`) {
		t.Fatalf("the runtime specifier is not the one given:\n%s", entryJS)
	}
	bMap, err := os.ReadFile(filepath.Join(out, "lib", "b.js.map"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(bMap), "lib/b.quill") {
		t.Fatalf("the nested source map does not name its canonical source:\n%s", bMap)
	}
	if err := os.WriteFile(filepath.Join(out, "package.json"), []byte(`{"type":"module"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	runner := filepath.Join(out, "run.mjs")
	if err := os.WriteFile(runner, []byte("import { $run } from \"./entry.js\";\nconst exit = await $run();\nconst [value, ok] = exit.value();\nif (!ok) { process.exit(1); }\nprocess.stdout.write(JSON.stringify(value));\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	combined, err := testutil.NodeCommand(nil, "node", runner).CombinedOutput()
	if err != nil {
		t.Fatalf("node: %v\n%s", err, combined)
	}
	var got float64
	if err := json.Unmarshal(combined, &got); err != nil {
		t.Fatalf("json: %v\n%s", err, combined)
	}
	if got != 14 {
		t.Fatalf("got %v, want 14", got)
	}
}

func TestBuildImportsOutsideEntryDirectory(t *testing.T) {
	runtime, err := filepath.Abs("../../runtime/js/index.js")
	if err != nil {
		t.Fatal(err)
	}
	for _, spelling := range []string{"relative", "absolute", "mixed"} {
		t.Run(spelling, func(t *testing.T) {
			dir := t.TempDir()
			library := filepath.Join(dir, "source/lib/value.quill")
			entry := filepath.Join(dir, "source/app/main.quill")
			importPath := "../lib/value.quill"
			if spelling != "relative" {
				importPath = library
			}
			source := "import " + strconv.Quote(importPath) + " { value }\n"
			want := "7"
			outputs := []string{"app/main", "lib/value", "lib/nested/leaf"}
			if spelling == "mixed" {
				source += "import \"relay.quill\" { result }\n"
				want = "14"
				outputs = append(outputs, "app/relay")
			}
			expression := "value"
			if spelling == "mixed" {
				expression = "value + result"
			}
			source += "test \"value\" = expect(" + expression + " == " + want + ")\nmain = ok(" + expression + ")\n"
			for name, content := range map[string]string{
				entry:   source,
				library: "import \"nested/leaf.quill\" { seed }\npub value = seed + 2\n",
				filepath.Join(dir, "source/lib/nested/leaf.quill"): "pub seed = 5\n",
				filepath.Join(dir, "source/app/relay.quill"):       "import \"../lib/./value.quill\" { value }\npub result = value\n",
			} {
				if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(name, []byte(content), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			files, err := inspect.LoadFiles(entry)
			if err != nil || len(files) != len(outputs) {
				t.Fatalf("loaded %d modules, want %d: %v", len(files), len(outputs), err)
			}
			out := filepath.Join(dir, "output")
			if err := build(entry, inspect.Input{Runtime: runtime}, out); err != nil {
				t.Fatal(err)
			}
			// Source directories must not receive outputs from parent imports.
			if err := filepath.WalkDir(dir, func(path string, item os.DirEntry, err error) error {
				if err != nil {
					return err
				}
				if !item.IsDir() && (strings.HasSuffix(path, ".js") || strings.HasSuffix(path, ".js.map")) {
					relative, err := filepath.Rel(out, path)
					if err != nil || !filepath.IsLocal(relative) {
						t.Errorf("output escaped: %s", path)
					}
				}
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			for _, name := range outputs {
				for _, suffix := range []string{".js", ".js.map"} {
					if _, err := os.Stat(filepath.Join(out, name+suffix)); err != nil {
						t.Fatal(err)
					}
				}
			}
			writeDriveModule(t, out)
			runner := filepath.Join(out, "run.mjs")
			if err := os.WriteFile(runner, []byte("import { $run } from './app/main.js';\nconst exit = await $run();\nconst [value, ok] = exit.value();\nif (!ok) process.exit(1);\nprocess.stdout.write(JSON.stringify(value));\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			got, err := testutil.NodeCommand(nil, "node", runner).CombinedOutput()
			if err != nil || string(got) != want {
				t.Fatalf("node: %v, got %s, want %s", err, got, want)
			}
			var transcript bytes.Buffer
			if code, err := runTests([]string{entry}, runtime, &transcript); err != nil || code != 0 {
				t.Fatalf("test runner: %v\n%s", err, &transcript)
			}
		})
	}
}

func TestBuildLambdaReturnsObjectExpressions(t *testing.T) {
	runtime, err := filepath.Abs("../../runtime/js/index.js")
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name, source, value string
	}{
		{
			name: "tagged nullary constructor",
			source: `type Choice = | Empty | Filled { value: int }
empty = ignored -> Empty
main = ok(empty(0))
`,
			value: `{_tag: "Empty"}`,
		},
		{
			name:   "record literal",
			source: "record = ignored -> { x: 1 }\nmain = ok(record(0))\n",
			value:  `{x: 1}`,
		},
		{
			name: "payload constructor",
			source: `type Choice = | Empty | Filled { value: int }
filled = ignored -> Filled { value: 7 }
main = ok(filled(0))
`,
			value: `{_tag: "Filled", value: 7}`,
		},
		{
			name: "record update",
			source: `shift = base -> { ...base, y: 2 }
main = ok(shift({ x: 1, y: 0 }))
`,
			value: `{x: 1, y: 2}`,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			entry := filepath.Join(dir, "entry.quill")
			if err := os.WriteFile(entry, []byte(c.source), 0o644); err != nil {
				t.Fatal(err)
			}
			out := filepath.Join(dir, "out")
			if err := build(entry, inspect.Input{Runtime: runtime}, out); err != nil {
				t.Fatal(err)
			}
			writeDriveModule(t, out)
			runner := filepath.Join(out, "run.mjs")
			script := "import assert from 'node:assert/strict';\nimport { $run } from './entry.js';\nconst exit = await $run();\nconst [value, ok] = exit.value();\nassert.equal(ok, true);\nassert.deepEqual(value, " + c.value + ");\n"
			if err := os.WriteFile(runner, []byte(script), 0o644); err != nil {
				t.Fatal(err)
			}
			if output, err := testutil.NodeCommand(nil, "node", runner).CombinedOutput(); err != nil {
				t.Fatalf("node: %v\n%s", err, output)
			}
		})
	}
}

func TestBuildImportedDataAndValuesExecute(t *testing.T) {
	runtime, err := filepath.Abs("../../runtime/js/index.js")
	if err != nil {
		t.Fatal(err)
	}
	const library = `pub type Color = | Red | Green
pub type Event = | Empty | Value { number: int }
pub type Box = { number: int }
pub origin = Value { number: 7 }
pub count = 3
pub id = value -> value
pub ok = value -> value
pub lemma : (n: int) -> Proof<n == n>
lemma = n -> proof
`
	for _, c := range []struct{ name, source, want string }{
		{"type-only", "import \"lib.quill\" { Color }\nidentity : Color -> Color\nidentity = x -> x\nmain = ok(3)\n", "3"},
		{"nullary", "import \"lib.quill\" { Color, Red }\nidentity : Color -> Color\nidentity = x -> x\nmain = ok(identity(Red))\n", `"Red"`},
		{"imported-core-name", "import \"lib.quill\" { ok }\nimport \"effects.quill\" { make }\nmain = ok(make(5))\n", "5"},
		{"payload-and-values", `import "lib.quill" { Event, Empty, Value, Box, origin, count, id, lemma }
read : Event -> int
read = event -> match event { Empty -> 0, Value { number: n } -> n }
box : Box
box = Box { number: count }
evidence = lemma(count)
main = ok(id(read(origin) + read(Value { number: box.number }) + read(Empty)))
`, "10"},
		// design.md#namespace-imports: a namespace erases to the imported bindings, a
		// constructor built here is matched by its declared tag, and a local or a
		// parameter that shares a member's name is a different binding.
		{"namespace", `import "lib.quill" as Lib
import "lib.quill" { Red }
read : Lib.Event -> int
read = event -> match event { Lib.Empty -> 0, Lib.Value { number: n } -> n }
count = 100
shade : Lib.Color -> int
shade = c -> match c { Lib.Red -> 1, Lib.Green -> 2 }
apply = id -> Lib.id(id)
main = ok(read(Lib.origin) + read(Lib.Value { number: Lib.count }) + count + shade(Red) + apply(1000))
`, "1111"},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			entry := filepath.Join(dir, "entry.quill")
			for name, source := range map[string]string{"entry.quill": c.source, "lib.quill": library, "effects.quill": "pub make = value -> ok(value)\n"} {
				if err := os.WriteFile(filepath.Join(dir, name), []byte(source), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			out := filepath.Join(dir, "out")
			if err := build(entry, inspect.Input{Runtime: runtime}, out); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(out, "package.json"), []byte(`{"type":"module"}`), 0o600); err != nil {
				t.Fatal(err)
			}
			runner := filepath.Join(out, "run.mjs")
			if err := os.WriteFile(runner, []byte(`import {$run} from './entry.js';
const [value, ok] = (await $run()).value();
if (!ok) process.exit(1);
process.stdout.write(JSON.stringify(value));
`), 0o600); err != nil {
				t.Fatal(err)
			}
			output, err := testutil.NodeCommand(nil, "node", runner).CombinedOutput()
			if err != nil || string(output) != c.want {
				t.Fatalf("node: %v, result %s, want %s", err, output, c.want)
			}
		})
	}
}

func fileNames(files []inspect.SourceFile) []string {
	names := make([]string, len(files))
	for i, f := range files {
		names[i] = f.Name
	}
	return names
}

// A checked build of a program with no requires clause and no refinement has
// nothing to assert, so its output equals the unchecked build byte for byte.
func TestCheckedBuildWithNoDemandEqualsTheUncheckedBuild(t *testing.T) {
	const entry = "../../testdata/j-do-failure.quill"
	plain, checked := t.TempDir(), t.TempDir()
	if err := build(entry, inspect.Input{Runtime: "/rt/index.js"}, plain); err != nil {
		t.Fatal(err)
	}
	if err := build(entry, inspect.Input{Runtime: "/rt/index.js", Checked: true}, checked); err != nil {
		t.Fatal(err)
	}
	want, err := os.ReadFile(filepath.Join(plain, "j-do-failure.js"))
	if err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(filepath.Join(checked, "j-do-failure.js"))
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(want) {
		t.Fatalf("checked build differs with nothing to assert:\n%s\n---\n%s", got, want)
	}
}
