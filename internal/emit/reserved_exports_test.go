package emit

import (
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"quill/internal/checker"
	"quill/internal/syntax"
	"quill/internal/testutil"
)

func TestReservedExportNamesAcrossModules(t *testing.T) {
	cases := []struct {
		name, declaration, call, argument string
	}{
		{"public", "pub public : int -> int = n -> n + 1", "public(41)", "41"},
		{"static", "pub static : int -> int = n -> n + 1", "static(41)", "41"},
		{"yield", "pub yield : int -> int = n -> n + 1", "yield(41)", "41"},
		{"await", "pub await : int -> int = n -> n + 1", "await(41)", "41"},
		{"private", "pub let rec private : Array<int> -> int = xs -> match xs { [] -> 0, [h, ...t] -> h + private(t) }", "private([1, 2, 39])", "[1, 2, 39]"},
		{"enum", "pub let bounded enum = n -> if n == 0 then 42 else partner(n - 1)\nlet bounded partner = n -> if n == 0 then 42 else enum(n - 1)", "enum(10000)", "10000"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			lib, diagnostics := syntax.Parse("lib.quill", c.declaration+"\n")
			if len(diagnostics) != 0 {
				t.Fatal(diagnostics)
			}
			app, diagnostics := syntax.Parse("app.quill", "import \"lib.quill\" { "+c.name+" }\nmain = ok("+c.call+")\n")
			if len(diagnostics) != 0 {
				t.Fatal(diagnostics)
			}
			programs, errors := checker.CheckAll([]*syntax.File{lib, app})
			if len(errors) != 0 {
				t.Fatal(errors)
			}
			dir := t.TempDir()
			for _, module := range []string{"lib", "app"} {
				if err := os.WriteFile(filepath.Join(dir, module+".js"), []byte(Emit(programs[module+".quill"], absRuntime(t))), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.WriteFile(filepath.Join(dir, "package.json"), []byte(`{"type":"module"}`), 0o600); err != nil {
				t.Fatal(err)
			}
			runner := filepath.Join(dir, "run.mjs")
			if err := os.WriteFile(runner, []byte(`
import * as library from './lib.js';
import { $run } from './app.js';
const [value, ok] = (await $run()).value();
if (!ok || value !== 42) throw new Error('Quill import returned the wrong result');
if (library[`+strconv.Quote(c.name)+`](`+c.argument+`) !== 42) throw new Error('JavaScript export lost its source name');
process.stdout.write('42');
`), 0o600); err != nil {
				t.Fatal(err)
			}
			out, err := testutil.NodeCommand(nil, "node", runner).CombinedOutput()
			if err != nil || string(out) != "42" {
				t.Fatalf("module execution: %v\n%s", err, out)
			}
		})
	}
}
