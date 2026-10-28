package emit

import (
	"os"
	"path/filepath"
	"quill/internal/testutil"
	"strings"
	"testing"
)

// TestDataProgramsRunUnderNode emits the data-heavy corpus programs, runs them under
// node, and reads results the way a JavaScript consumer would: multi-constructor
// values are tagged objects, one-constructor types are plain objects, errors retain
// their tags, and all-nullary types are string unions.
func TestDataProgramsRunUnderNode(t *testing.T) {
	cases := []struct {
		name   string
		source string
		driver string
		want   string
	}{
		{
			name:   "d-adt-match",
			source: "../../testdata/d-adt-match.quill",
			driver: `import * as m from './program.mjs';
console.log(JSON.stringify([m.area({ _tag: 'Square', side: 4 }), m.area({ _tag: 'Circle', radius: 1 }), m.total]));`,
			want: `[16,3.141592653589793,6]`,
		},
		{
			name:   "f-finalized",
			source: "../../testdata/f-finalized.quill",
			driver: hostDriver(`new Map([["file", { readFile: (path) => path === "in.txt" ? "" : "ok" }], ["out", { printLine: (text) => { log.push(text); } }]])`),
			want:   `["empty input"]`,
		},
		{
			name:   "f-finalized-missing",
			source: "../../testdata/f-finalized.quill",
			driver: hostDriver(`new Map([["file", { readFile: () => "missing" }], ["out", { printLine: (text) => { log.push(text); } }]])`),
			want:   `["in.txt"]`,
		},
		{
			name:   "j-do-failure",
			source: "../../testdata/j-do-failure.quill",
			driver: hostDriver(`new Map([["out", { printLine: (text) => { log.push(text); } }]])`),
			want:   `["before","stopped: middle step"]`,
		},
		{
			name:   "emit-constructor-field-collision",
			source: "../../regress/emit-constructor-field-collision.quill",
			driver: resultDriver,
			want:   `{"discriminated":"round,flat","caught":"Other","same":true,"different":true,"keyed":5}`,
		},
		{
			name:   "value-match-tagged-accepted",
			source: "../../regress/value-match-tagged-accepted.quill",
			driver: resultDriver,
			want:   `{"root":2,"field":3,"element":4,"tuple":5,"closed":6}`,
		},
		{
			name:   "emit-string-union",
			source: "../../regress/emit-string-union.quill",
			driver: resultDriver,
			want:   `{"named":"green","after":"Red","same":true,"different":true,"paint":{"color":"Blue","coats":2}}`,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			program := checkFile(t, c.source)
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, "program.mjs"), []byte(Emit(program, absRuntime(t))), 0o600); err != nil {
				t.Fatal(err)
			}
			runner := filepath.Join(dir, "run.mjs")
			if err := os.WriteFile(runner, []byte(strings.ReplaceAll(c.driver, "$EMITTER", emitterModulePath(absRuntime(t)))), 0o600); err != nil {
				t.Fatal(err)
			}
			out, err := testutil.NodeCommand(nil, "node", runner).CombinedOutput()
			if err != nil {
				t.Fatalf("node: %v\n%s", err, out)
			}
			if got := strings.TrimSpace(string(out)); got != c.want {
				t.Fatalf("got %s, want %s", got, c.want)
			}
		})
	}
}

// resultDriver prints main's success value as JSON.
const resultDriver = `import { $run } from './program.mjs';
const [value, ok] = (await $run()).value();
if (!ok) throw new Error('program failed');
console.log(JSON.stringify(value));`

// hostDriver runs main against a host Map and prints what the program logged.
func hostDriver(host string) string {
	return `import { $run } from './program.mjs';
const log = [];
const [, ok] = (await $run(` + host + `)).value();
if (!ok) throw new Error('program failed');
console.log(JSON.stringify(log));`
}
