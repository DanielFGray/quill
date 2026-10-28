package emit

import (
	"os"
	"path/filepath"
	"quill/internal/checker"
	"quill/internal/modulepath"
	"strconv"
	"strings"
	"testing"
)

// First-class all: pass the function value (not an eta-wrap) and a signature-
// annotated stored alias, with a required service and a handled typed failure.
// Distinct from program/file_fanout's direct record-all execution owner.
func TestStdlibGatherAllRecord(t *testing.T) {
	stdlib, err := filepath.Abs("../../stdlib/concurrency.quill")
	if err != nil {
		t.Fatal(err)
	}
	runtime, err := filepath.Abs("../../runtime/js/index.js")
	if err != nil {
		t.Fatal(err)
	}
	entry := filepath.Join(t.TempDir(), "probe.quill")
	source := `
import ` + strconv.Quote(stdlib) + ` { all, Unbounded, Concurrency }
service clock : { now: unit -> int }
error Boom { message: string }
apply = (f, items, options) -> f(items, options)
stored : (Gather<input, Effect<r, e, a>>) => (input, { concurrency: Concurrency }) -> Effect<r, e, a>
stored = all
main = do {
  direct <- apply(all, { count: clock.now(), label: ok("direct"), constructor: ok(true) }, { concurrency: Unbounded }),
  aliased <- stored({ count: clock.now(), label: ok("alias"), constructor: ok(false) }, { concurrency: Unbounded }),
  failed <- match all({ boom: err(Boom { message: "handled" }) }, { concurrency: Unbounded }) {
    Boom { message: message } -> ok({ boom: message })
  },
  ok({ direct: direct, aliased: aliased, failed: failed })
}
`
	if err := os.WriteFile(entry, []byte(source), 0o644); err != nil {
		t.Fatal(err)
	}
	files, err := modulepath.Load(entry)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	programs, diagnostics := checker.CheckAll(files)
	if len(diagnostics) != 0 {
		var messages []string
		for _, diagnostic := range diagnostics {
			messages = append(messages, diagnostic.Error())
		}
		t.Fatalf("check:\n%s", strings.Join(messages, "\n"))
	}
	names := make([]string, 0, len(files))
	for _, file := range files {
		names = append(names, file.Name)
	}
	outputNames, err := modulepath.OutputNames(names)
	if err != nil {
		t.Fatal(err)
	}
	outDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(outDir, "package.json"), []byte(`{"type":"module"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, file := range files {
		program := programs[file.Name]
		if program == nil {
			continue
		}
		relative := modulepath.Stem(outputNames[file.Name]) + ".js"
		path := filepath.Join(outDir, filepath.FromSlash(relative))
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(Emit(program, runtime)), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	probeJS := filepath.ToSlash(modulepath.Stem(outputNames[entry]) + ".js")
	runner := `import { $run } from ` + strconv.Quote("./"+probeJS) + `;
const exit = await $run(new Map([["clock", { now() { return 7; } }]]));
const [value, ok] = exit.value();
if (!ok) { console.error(String(exit.cause()[0])); process.exit(1); }
process.stdout.write(JSON.stringify(value));`
	if err := os.WriteFile(filepath.Join(outDir, "run.mjs"), []byte(runner), 0o644); err != nil {
		t.Fatal(err)
	}
	out, err := runNode(t, outDir)
	if err != nil {
		t.Fatalf("node: %v\n%s", err, out)
	}
	want := `{"aliased":{"constructor":false,"count":7,"label":"alias"},"direct":{"constructor":true,"count":7,"label":"direct"},"failed":{"boom":"handled"}}`
	if got := strings.TrimSpace(out); got != want {
		t.Errorf("main settled on %s, want %s", got, want)
	}
}
