package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"quill/internal/testutil"
	"regexp"
	"strings"
	"testing"

	"quill/internal/inspect"
)

func TestBuildWritesEachModuleWithItsRuntimeImport(t *testing.T) {
	out := t.TempDir()
	if err := build("../../testdata/j-do-failure.quill", "/rt/index.js", out, false); err != nil {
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

func TestCheckMatchesRegressOutcomes(t *testing.T) {
	files, err := filepath.Glob("../../regress/*.quill")
	if err != nil {
		t.Fatal(err)
	}
	outcome := regexp.MustCompile(`(?m)^-- outcome: (ACCEPTED|REJECTED)$`)
	count := 0
	for _, file := range files {
		source, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		match := outcome.FindSubmatch(source)
		if match == nil {
			continue
		}
		count++
		err = check([]string{file}, false)
		wantError := string(match[1]) == "REJECTED"
		if (err != nil) != wantError {
			t.Errorf("check(%s) error = %v, want rejected=%t", filepath.Base(file), err, wantError)
		}
	}
	if count == 0 {
		t.Fatal("no regress files declare an outcome")
	}
}

func TestCheckDiagnosticIncludesSourceLineAndCaret(t *testing.T) {
	err := check([]string{"../../testdata/g-rejected.quill"}, false)
	if err == nil || !strings.Contains(err.Error(), "g-rejected.quill:21:8: S4") || !strings.Contains(err.Error(), "^") {
		t.Fatalf("want positioned diagnostic, source line and caret, got %v", err)
	}
}

func TestBuildReportsDiagnosticsWithTheirPosition(t *testing.T) {
	err := build("../../testdata/g-rejected.quill", "rt", t.TempDir(), false)
	if err == nil || !strings.Contains(err.Error(), "g-rejected.quill:21:8: S4") {
		t.Fatalf("want the S4 diagnostic at its position, got %v", err)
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
	files, err := withImports(entry)
	if err != nil {
		t.Fatalf("text resembling an import caused a filesystem read: %v", err)
	}
	if len(files) != 1 || files[0].Name != "entry.quill" {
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
	err := build(entry, "rt", t.TempDir(), false)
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
	if err := build(filepath.Join(dir, "entry.quill"), "/rt/index.js", out, false); err != nil {
		t.Fatalf("an indented import did not load: %v", err)
	}
	for _, name := range []string{"entry.js", "lib.js"} {
		if _, err := os.Stat(filepath.Join(out, name)); err != nil {
			t.Fatalf("want %s written, got %v", name, err)
		}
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
	err := build(entry, "rt", t.TempDir(), false)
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
// entry-rooted names, while lib/a imports b beside itself. The entry's lib/b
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
// names every source relative to the entry root. Spellings that name one file
// visit it once.
func TestWithImportsResolvesTransitiveImportsRelativeToImporter(t *testing.T) {
	_, entry := writeNestedFixture(t)
	files, err := withImports(entry)
	if err != nil {
		t.Fatalf("a nested transitive import did not load: %v", err)
	}
	wantNames := []string{"entry.quill", "lib/a.quill", "lib/b.quill"}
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
	if byName["lib/b.quill"] != "pub value = 7\n" {
		t.Fatalf("lib/b.quill holds %q, want the file beside its importer", byName["lib/b.quill"])
	}
	if !strings.Contains(byName["lib/a.quill"], "import \"b.quill\"") {
		t.Fatalf("lib/a.quill holds %q, want the transitive import", byName["lib/a.quill"])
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
	if err := build(entry, runtime, out, false); err != nil {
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
	if err := os.WriteFile(runner, []byte("import { run } from \"./entry.js\";\nconst exit = await run();\nconst [value, ok] = exit.value();\nif (!ok) { process.exit(1); }\nprocess.stdout.write(JSON.stringify(value));\n"), 0o644); err != nil {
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
	if err := build(entry, "/rt/index.js", plain, false); err != nil {
		t.Fatal(err)
	}
	if err := build(entry, "/rt/index.js", checked, true); err != nil {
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
