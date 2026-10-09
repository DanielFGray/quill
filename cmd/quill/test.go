package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"quill/internal/modulepath"
	"strconv"
	"strings"

	"quill/internal/inspect"
)

// runTests runs the tests of each entry. Every entry is its own program with its
// own module graph, so two entries that share a file name cannot collide. With
// several entries, each one's output starts with its path. It returns 1 when any
// test fails, and a
// compile error is returned as an error, after the output of the entries before it.
func runTests(entries []string, runtime string, stdout io.Writer) (int, error) {
	runtime, err := filepath.Abs(runtime)
	if err != nil {
		return 0, err
	}
	status := 0
	entries = uniqueEntries(entries)
	for _, entry := range entries {
		entryStatus, err := runEntryTests(entry, runtime, len(entries) > 1, stdout)
		if err != nil {
			return 0, err
		}
		if entryStatus != 0 {
			status = entryStatus
		}
	}
	return status, nil
}

// runEntryTests compiles one entry and its imports as a test build, runs each
// test declaration under node, and returns node's exit status. When header is
// set, the entry's path is written first, so its lines are read under the path
// that produced them.
func runEntryTests(entry, runtime string, header bool, stdout io.Writer) (int, error) {
	files, err := withImports(entry)
	if err != nil {
		return 0, err
	}
	if err := validateOutputNames(files); err != nil {
		return 0, err
	}
	result := inspect.Compile(inspect.Input{Files: files, Runtime: runtime, Tests: true, CheckInt: true})
	if len(result.Diagnostics) > 0 {
		return 0, fmt.Errorf("%s", inspect.Render(result.Diagnostics, files))
	}
	if header {
		fmt.Fprintf(stdout, "== %s\n", entry)
	}
	dir, err := os.MkdirTemp("", "quill-test-")
	if err != nil {
		return 0, err
	}
	defer os.RemoveAll(dir)
	// The emitted modules are ES modules, and a .js file is one only under a
	// package that says so.
	if err := os.WriteFile(filepath.Join(dir, "package.json"), []byte("{\"type\": \"module\"}\n"), 0o644); err != nil {
		return 0, err
	}
	modules := make([]string, 0, len(result.Files))
	for _, f := range result.Files {
		base := filepath.Join(dir, moduleFile(f.Name))
		if err := os.MkdirAll(filepath.Dir(base), 0o755); err != nil {
			return 0, err
		}
		if err := os.WriteFile(base, []byte(f.Emitted), 0o644); err != nil {
			return 0, err
		}
		modules = append(modules, f.Name)
	}
	runner := filepath.Join(dir, "run-tests.mjs")
	if err := os.WriteFile(runner, []byte(testRunner(runtime, modules)), 0o644); err != nil {
		return 0, err
	}
	cmd := exec.Command("node", runner)
	cmd.Stdout = stdout
	cmd.Stderr = os.Stderr
	err = cmd.Run()
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		return exitErr.ExitCode(), nil
	}
	if err != nil {
		return 0, fmt.Errorf("quill test needs node on the PATH: %w", err)
	}
	return 0, nil
}

// moduleFile is the JavaScript file a Quill module is written to, relative to the
// test directory. It uses slashes, because it is also an import specifier.
func moduleFile(name string) string {
	return filepath.ToSlash(modulepath.Stem(name) + ".js")
}

// testRunner is the program node runs. It imports each module's $tests list,
// runs every test on the runtime with no host, and prints one line per test:
// `ok <file>: <name>`, or `FAIL <file>: <name>: <message>`. The message is the
// typed error's message when it has one, else its tag, else the cause text.
func testRunner(runtime string, modules []string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "import { Run } from %s;\n", strconv.Quote(runtime))
	for i, module := range modules {
		fmt.Fprintf(&b, "import { $tests as $tests%d } from %s;\n", i, strconv.Quote("./"+moduleFile(module)))
	}
	b.WriteString("const suites = [\n")
	for i, module := range modules {
		fmt.Fprintf(&b, "  [%s, $tests%d],\n", strconv.Quote(module), i)
	}
	b.WriteString("];\n")
	b.WriteString(`let failed = 0;
for (const [file, tests] of suites) {
  for (const t of tests) {
    const exit = await Run(t.effect, new Map());
    if (exit.isSuccess()) {
      console.log("ok " + file + ": " + t.name);
      continue;
    }
    failed++;
    const [cause] = exit.cause();
    const [error, typed] = cause.typed();
    const message = typed ? (error.message ?? error._tag) : cause.toString();
    console.log("FAIL " + file + ": " + t.name + ": " + message);
  }
}
process.exitCode = failed > 0 ? 1 : 0;
`)
	return b.String()
}
