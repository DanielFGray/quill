package emit

import (
	"fmt"
	"os"
	"path/filepath"
	"quill/internal/testutil"
	"sort"
	"strings"
	"testing"

	"quill/internal/checker"
	"quill/internal/modulepath"
	"quill/internal/syntax"
)

// corpusPaths lists every Quill source the emitter measures: the two flat
// directories plus the whole program/ tree.
func corpusPaths(t *testing.T) []string {
	t.Helper()
	paths := make([]string, 0)
	for _, dir := range []string{"../../testdata", "../../regress"} {
		matches, err := filepath.Glob(filepath.Join(dir, "*.quill"))
		if err != nil {
			t.Fatal(err)
		}
		paths = append(paths, matches...)
	}
	if err := filepath.WalkDir("../../program", func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !entry.IsDir() && filepath.Ext(path) == ".quill" {
			paths = append(paths, path)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	return paths
}

// corpusCache shares checked modules between corpus entries: many entries import the
// same proof-heavy library modules, and the tests run one at a time.
var corpusCache = &checker.ModuleCache{}

// TestEmitCorpusMetrics prints a stable baseline for the complete source corpus.
// It is intentionally an output-producing test so the coordinator can capture
// numbers alongside the package gate.
//
// A module the emitter refuses is a row with the reason, not a skipped file and
// not a crash. Keeping refusal rows visible makes the corpus totals auditable.
func TestEmitCorpusMetrics(t *testing.T) {
	runtime := absRuntime(t)
	paths := corpusPaths(t)
	sort.Strings(paths)

	var total metricCounts
	var existing metricCounts
	var linearProgram metricCounts
	skipped := 0
	var refused []string
	fmt.Println("module\thelper_refs\tnesting\tbytes")
	for _, path := range paths {
		source, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		file, parseErrors := syntax.Parse(path, string(source))
		if len(parseErrors) != 0 {
			skipped++
			if strings.HasPrefix(filepath.Base(path), "emit-") {
				t.Errorf("new emitter source %s does not parse: %v", path, parseErrors)
			}
			continue
		}
		// The module checks with the modules it imports, as `quill check` checks it.
		files, err := modulepath.Load(path)
		if err != nil {
			t.Fatal(err)
		}
		programs, diagnostics := checker.CheckAllCached(corpusCache, files)
		program := programs[filepath.Clean(file.Name)]
		if len(diagnostics) != 0 {
			skipped++
			if strings.HasPrefix(filepath.Base(path), "emit-") {
				t.Errorf("new emitter source %s does not check: %v", path, diagnostics)
			}
			continue
		}
		js, reason := emitOrRefuse(program, runtime)
		if reason != "" {
			name, err := filepath.Rel("../..", path)
			if err != nil {
				t.Fatal(err)
			}
			refused = append(refused, name+": "+reason)
			fmt.Printf("%s\t-\t-\t-\tREFUSED: %s\n", filepath.ToSlash(name), reason)
			continue
		}
		counts := measureJS(js)
		total.helpers += counts.helpers
		if counts.nesting > total.nesting {
			total.nesting = counts.nesting
		}
		total.bytes += counts.bytes
		if filepath.Base(path) == "linear-array-workers.quill" {
			linearProgram.bytes += counts.bytes
			linearProgram.helpers += counts.helpers
			if counts.nesting > linearProgram.nesting {
				linearProgram.nesting = counts.nesting
			}
		} else {
			existing.helpers += counts.helpers
			existing.bytes += counts.bytes
			if counts.nesting > existing.nesting {
				existing.nesting = counts.nesting
			}
		}
		name, err := filepath.Rel("../..", path)
		if err != nil {
			t.Fatal(err)
		}
		fmt.Printf("%s\t%d\t%d\t%d\n", filepath.ToSlash(name), counts.helpers, counts.nesting, counts.bytes)
	}
	t.Logf("skipped %d source files that do not parse or check", skipped)
	for _, refusal := range refused {
		t.Logf("refused %s", refusal)
	}
	fmt.Printf("TOTAL\t%d\t%d\t%d\n", total.helpers, total.nesting, total.bytes)
	fmt.Printf("EXISTING-CORPUS\t%d\t%d\t%d\n", existing.helpers, existing.nesting, existing.bytes)
	fmt.Printf("LINEAR-PROGRAM\t%d\t%d\t%d\n", linearProgram.helpers, linearProgram.nesting, linearProgram.bytes)
	fmt.Printf("REFUSED\t%d module(s) the emitter has no encoding for\n", len(refused))
}

// TestD40PureGoldensRunUnderNode runs the goldens that today's runtime can already
// run. A golden that calls a runtime or helper API design.md#type-directed-emission changes (gen, the flat-tag
// runtime, the prelude helpers at definition arity) joins this list in the slice that
// changes that API.
func TestD40PureGoldensRunUnderNode(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "internal", "emit", "testdata", "golden")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "package.json"), []byte(`{"type":"module"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	copyTree(t, "../../runtime/js", filepath.Join(root, "runtime", "js"))
	files := []string{
		"b-do-block.js",
		"f-finalized.js",
		"j-do-failure.js",
		"service-callback.js",
		"d-adt-match.js",
		"emit-call-conventions.js",
		"effect-mutual-recursion.js",
		"emit-constructor-field-collision.js",
		"emit-hazard-order.js",
		"emit-array-prelude.js",
		"option-doubled.js",
		"option-map.js",
		"range-fold.js",
		"consumer.js",
	}
	for _, name := range files {
		source, err := os.ReadFile(filepath.Join("testdata", "golden", name))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name), source, 0o600); err != nil {
			t.Fatal(err)
		}
	}

	checks := []struct {
		name string
		src  string
		want string
	}{
		{"b-do-block.js", `import { title } from "./b-do-block.js"; import { Run } from "../../../../runtime/js/index.js"; const exit = await Run(title, new Map([["io", {getName: () => "Ada"}], ["count", {countChars: (name) => name.length}], ["render", {describe: (name, n) => name + ":" + n}]])); console.log(JSON.stringify(exit.value()[0]));`, `"Ada:3"`},
		{"f-finalized.js", `import { $run } from "./f-finalized.js"; const lines = []; const exit = await $run(new Map([["file", {readFile: () => "hello"}], ["out", {printLine: (line) => lines.push(line)}]])); console.log(JSON.stringify([exit.isSuccess(), lines]));`, `[true,["hello"]]`},
		{"j-do-failure.js", `import { $run } from "./j-do-failure.js"; const lines = []; const exit = await $run(new Map([["out", {printLine: (line) => lines.push(line)}]])); console.log(JSON.stringify([exit.isSuccess(), lines]));`, `[true,["before","stopped: middle step"]]`},
		{"service-callback.js", `import { $run } from "./service-callback.js"; const exit = await $run(new Map([["array", {map: (f, xs) => [f(4, 6)]}]])); console.log(JSON.stringify(exit.value()[0]));`, `[10]`},
		{"emit-constructor-field-collision.js", `import { main } from "./emit-constructor-field-collision.js"; import { Run } from "../../../../runtime/js/index.js"; const exit = await Run(main); console.log(JSON.stringify(exit.value()[0]));`, `{"discriminated":"round,flat","caught":"Other","same":true,"different":true,"keyed":5}`},
		{"consumer.js", "", "20"},
		{"d-adt-match.js", `import * as m from "./d-adt-match.js"; console.log(JSON.stringify([m.area({_tag:"Square",side:4}),m.total,m.pi]));`, `[16,6,3.141592653589793]`},
		{"emit-call-conventions.js", `import * as m from "./emit-call-conventions.js"; console.log(JSON.stringify([m.combine(2,3),m.sum,m.spaced,m.nested]));`, `[5,15,3,7]`},
		{"effect-mutual-recursion.js", `import * as m from "./effect-mutual-recursion.js"; console.log(JSON.stringify([m.down(4),m.up(3)]));`, `[0,0]`},
		{"emit-hazard-order.js", `import * as m from "./emit-hazard-order.js"; console.log(JSON.stringify([typeof m.v.h,m.v.h(0)===m.v]));`, `["function",true]`},
		{"emit-array-prelude.js", `import * as m from "./emit-array-prelude.js"; console.log(JSON.stringify([m.shape([]),m.shape([1]),m.shape([1,2]),m.total,m.size,m.head]));`, `["empty","one","many",6,3,{"_tag":"Some","value":1}]`},
		{"option-doubled.js", `import * as m from "./option-doubled.js"; console.log(JSON.stringify([m.doubled]));`, `[{"_tag":"Some","value":6}]`},
		{"option-map.js", `import * as m from "./option-map.js"; console.log(JSON.stringify([m.doubled,m.empty]));`, `[{"_tag":"Some","value":6},{"_tag":"None"}]`},
	}
	for i, check := range checks {
		t.Run(check.name, func(t *testing.T) {
			path := filepath.Join(dir, check.name)
			if check.src != "" {
				runner := filepath.Join(dir, fmt.Sprintf("check-%d.mjs", i))
				if err := os.WriteFile(runner, []byte(check.src), 0o600); err != nil {
					t.Fatal(err)
				}
				path = runner
			}
			cmd := testutil.NodeCommand(nil, "node", path)
			cmd.Dir = dir
			out, err := cmd.CombinedOutput()
			if err != nil {
				t.Fatalf("node: %v\n%s", err, out)
			}
			if got := strings.TrimSpace(string(out)); got != check.want {
				t.Fatalf("output = %q, want %q", got, check.want)
			}
		})
	}
}

func copyTree(t *testing.T, source, target string) {
	t.Helper()
	err := filepath.WalkDir(source, func(path string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		relative, err := filepath.Rel(source, path)
		if err != nil {
			return err
		}
		out := filepath.Join(target, relative)
		if entry.IsDir() {
			return os.MkdirAll(out, 0o700)
		}
		contents, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		return os.WriteFile(out, contents, 0o600)
	})
	if err != nil {
		t.Fatal(err)
	}
}

type metricCounts struct {
	helpers int
	nesting int
	bytes   int
}

func measureJS(js string) metricCounts {
	// Count actual helper identifier occurrences in generated JS, including imports.
	helperNames := map[string]bool{}
	for _, helper := range []string{
		// runtime/js/emitter.js (compiler-only locals; design.md#emitted-compiler-names)
		"$Array", "$Option", "$fromNullable", "$gen",
		// runtime/js/index.js
		"$Succeed", "$Fail", "$FlatMap", "$CatchTag", "$Sync", "$Service", "$Run",
		"$Ok", "$RefNew", "$RefGet", "$RefSet", "$RefEq", "$DataEqual", "$MapNew",
		"$MapHas", "$MapGet", "$MapSet", "$Scoped", "$Provide", "$AcquireRelease",
		"$AddFinalizer", "$Perform", "$MakeRunner", "$RunWith", "$RunExitWith", "$ForkWith",
	} {
		helperNames[helper] = true
	}
	helpers := 0
	for i := 0; i < len(js); {
		if isIdentifierByte(js[i]) {
			start := i
			for i < len(js) && isIdentifierByte(js[i]) {
				i++
			}
			if helperNames[js[start:i]] {
				helpers++
			}
			continue
		}
		i++
	}
	return metricCounts{helpers: helpers, nesting: maxDelimiterDepth(js), bytes: len(js)}
}

func isIdentifierByte(char byte) bool {
	return char == '$' || char == '_' || char >= 'a' && char <= 'z' || char >= 'A' && char <= 'Z' || char >= '0' && char <= '9'
}

func maxDelimiterDepth(js string) int {
	depth, maximum := 0, 0
	var quote byte
	lineComment, blockComment, escaped := false, false, false
	for i := 0; i < len(js); i++ {
		char := js[i]
		if lineComment {
			if char == '\n' {
				lineComment = false
			}
			continue
		}
		if blockComment {
			if char == '*' && i+1 < len(js) && js[i+1] == '/' {
				blockComment = false
				i++
			}
			continue
		}
		if quote != 0 {
			if escaped {
				escaped = false
			} else if char == '\\' {
				escaped = true
			} else if char == quote {
				quote = 0
			}
			continue
		}
		if char == '/' && i+1 < len(js) {
			if js[i+1] == '/' {
				lineComment = true
				i++
				continue
			}
			if js[i+1] == '*' {
				blockComment = true
				i++
				continue
			}
		}
		if char == '\'' || char == '"' || char == '`' {
			quote = char
			continue
		}
		switch char {
		case '(', '[', '{':
			depth++
			if depth > maximum {
				maximum = depth
			}
		case ')', ']', '}':
			depth--
		}
	}
	return maximum
}

// emitOrRefuse emits a checked program, or returns the reason the emitter
// refused it. Only a deliberate refusal is caught: a defect in the emitter still
// panics, so a corpus sweep cannot pass by swallowing a bug.
func emitOrRefuse(program *checker.Program, runtime string) (js string, reason string) {
	defer func() {
		switch r := recover().(type) {
		case nil:
		case Unlowerable:
			reason = r.Error()
		default:
			panic(r)
		}
	}()
	return Emit(program, runtime), ""
}
