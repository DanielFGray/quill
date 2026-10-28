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
			name:   "value-match-typed-declared-accepted",
			source: "../../regress/value-match-typed-declared-accepted.quill",
			driver: resultDriver,
			want:   `{"circle":"shape","happy":"mood","id":"id","mixedColor":1,"mixedId":9,"mixedShape":2,"red":"color","square":"shape","text":"t"}`,
		},
		{
			name:   "value-match-format-accepted",
			source: "../../regress/value-match-format-accepted.quill",
			driver: resultDriver,
			want:   `{"array":"array","number":"number","text":"seven"}`,
		},
		{
			name:   "value-match-rigid-catch-all-accepted",
			source: "../../regress/value-match-rigid-catch-all-accepted.quill",
			driver: resultDriver,
			want:   `{"bound":2,"named":1,"other":2}`,
		},
		{
			name:   "value-match-mixed-representation-accepted",
			source: "../../regress/value-match-mixed-representation-accepted.quill",
			driver: resultDriver,
			want:   `{"error":3,"green":2,"red":1}`,
		},
		{
			name:   "value-match-mixed-field-accepted",
			source: "../../regress/value-match-mixed-field-accepted.quill",
			driver: resultDriver,
			want:   `{"error":3,"green":2,"red":1}`,
		},
		{
			name:   "value-match-mixed-element-accepted",
			source: "../../regress/value-match-mixed-element-accepted.quill",
			driver: resultDriver,
			want:   `{"empty":0,"error":3,"green":2,"red":1}`,
		},
		{
			name:   "value-match-mixed-tuple-accepted",
			source: "../../regress/value-match-mixed-tuple-accepted.quill",
			driver: resultDriver,
			want:   `{"error":13,"green":12,"red":11}`,
		},
		{
			name:   "emit-string-union",
			source: "../../regress/emit-string-union.quill",
			driver: resultDriver,
			want:   `{"named":"green","after":"Red","same":true,"different":true,"paint":{"color":"Blue","coats":2}}`,
		},
	}
	// Release and checked builds must agree: a checked build asserts the demands
	// the checker discharged, and changes no result.
	modes := []struct {
		name    string
		options Options
	}{{"release", Options{}}, {"checked", Options{Checked: true}}}
	for _, c := range cases {
		for _, mode := range modes {
			t.Run(c.name+"/"+mode.name, func(t *testing.T) {
				runDataProgram(t, c.source, c.driver, c.want, mode.options)
			})
		}
	}
}

func runDataProgram(t *testing.T, source, driver, want string, options Options) {
	t.Helper()
	program := checkFile(t, source)
	dir := t.TempDir()
	js := EmitModule(program, absRuntime(t), Origin{Name: source}, options).JS
	if err := os.WriteFile(filepath.Join(dir, "program.mjs"), []byte(js), 0o600); err != nil {
		t.Fatal(err)
	}
	runner := filepath.Join(dir, "run.mjs")
	if err := os.WriteFile(runner, []byte(strings.ReplaceAll(driver, "$EMITTER", emitterModulePath(absRuntime(t)))), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := testutil.NodeCommand(nil, "node", runner).CombinedOutput()
	if err != nil {
		t.Fatalf("node: %v\n%s", err, out)
	}
	if got := strings.TrimSpace(string(out)); got != want {
		t.Fatalf("got %s, want %s", got, want)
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
