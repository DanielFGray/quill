package emit

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const assumedForeignSource = `import foreign js "./host.mjs" {
  assume port : (name: string) -> int where p -> p >= 0,
  assume floor : (n: int) -> int where r -> r >= n
}
main = ok(port("web") + floor(3))
`

// A checked build tests the pure result fact of an assumed foreign member, and a release
// build trusts the host (design.md#assume).
func TestCheckedRunTestsAnAssumedForeignResult(t *testing.T) {
	cases := []struct {
		name    string
		host    string
		checked bool
		want    string
	}{
		{"host keeps its word", "export const port = () => 80; export const floor = (n) => n + 1;", true, "84"},
		{"checked build catches a negative result", "export const port = () => -1; export const floor = (n) => n + 1;", true, "RefinementViolation"},
		{"release build trusts the host", "export const port = () => -1; export const floor = (n) => n + 1;", false, "3"},
		{"a fact that names a parameter", "export const port = () => 80; export const floor = (n) => n - 1;", true, "RefinementViolation"},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			js := EmitModule(checkSource(t, "app.quill", assumedForeignSource), absRuntime(t), Origin{Name: "app.quill", Source: assumedForeignSource}, Options{Checked: test.checked}).JS
			dir := foreignDir(t, js)
			if err := os.WriteFile(filepath.Join(dir, "host.mjs"), []byte(test.host), 0o644); err != nil {
				t.Fatal(err)
			}
			runner := `try {
  const { $run } = await import("./program.mjs");
  const exit = await $run();
  const [value, ok] = exit.value();
  process.stdout.write(ok ? String(value) : String(exit.cause()[0].name ?? exit.cause()[0]));
} catch (error) {
  process.stdout.write(error.name);
}`
			if err := os.WriteFile(filepath.Join(dir, "run.mjs"), []byte(runner), 0o644); err != nil {
				t.Fatal(err)
			}
			out, err := runNode(t, dir)
			if err != nil {
				t.Fatalf("node: %v\n%s\nmodule:\n%s", err, out, js)
			}
			if !strings.Contains(out, test.want) {
				t.Errorf("printed %q, want %q\nmodule:\n%s", out, test.want, js)
			}
		})
	}
}

const assumedBindingSource = `import "quill/prelude"
fact positive(n) = n > 0

assume stores : Effect<never, never, { bump: (n: int) -> int where r -> r > n, name: string }>
stores = ok({ bump: n -> n - 1, name: "x" })

main = do { s <- stores, ok(s.bump(5)) }
`

// An assumed binding's declared type is tested through functions, records and Effect values.
func TestCheckedRunTestsAnAssumedBinding(t *testing.T) {
	for _, checked := range []bool{true, false} {
		js := EmitModule(checkSource(t, "app.quill", assumedBindingSource), absRuntime(t), Origin{Name: "app.quill", Source: assumedBindingSource}, Options{Checked: checked}).JS
		dir := foreignDir(t, js)
		runner := `try {
  const { $run } = await import("./program.mjs");
  const exit = await $run();
  const [value, ok] = exit.value();
  process.stdout.write(ok ? String(value) : String(exit.cause()[0].name ?? exit.cause()[0]));
} catch (error) {
  process.stdout.write(error.name);
}`
		if err := os.WriteFile(filepath.Join(dir, "run.mjs"), []byte(runner), 0o644); err != nil {
			t.Fatal(err)
		}
		out, err := runNode(t, dir)
		if err != nil {
			t.Fatalf("node: %v\n%s\nmodule:\n%s", err, out, js)
		}
		want := "4"
		if checked {
			want = "stores was assumed to return a value with r > n; result 4"
		}
		if !strings.Contains(out, want) {
			t.Errorf("checked=%v printed %q, want %q\nmodule:\n%s", checked, out, want, js)
		}
	}
}

// A fact with a body in an assumed result is tested: the checker's typed body is lowered into
// the guard, so a checked build refuses nothing and the release build has no guard.
func TestCheckedBuildTestsAnAssumedFactWithABody(t *testing.T) {
	const source = `fact positive(n) = n > 0
assume pick : (n: int) -> int where r -> positive(r)
pick = n -> n
`
	program := checkSource(t, "app.quill", source)
	release := EmitModule(program, absRuntime(t), Origin{Name: "app.quill", Source: source}, Options{})
	if strings.Contains(release.JS, "RefinementViolation") {
		t.Errorf("a release build tests the fact:\n%s", release.JS)
	}
	module := EmitModule(program, absRuntime(t), Origin{Name: "app.quill", Source: source}, Options{Checked: true})
	if len(module.Refused) != 0 || !strings.Contains(module.JS, "RefinementViolation") {
		t.Errorf("refused = %v; module:\n%s", module.Refused, module.JS)
	}
}

func emitRefusal(t *testing.T, source string, options Options) string {
	t.Helper()
	program := checkSource(t, "app.quill", source)
	// A checked build collects its refusals in Module.Refused; any other refusal stops the emission.
	reason := ""
	func() {
		defer func() {
			if refusal, ok := recover().(Unlowerable); ok {
				reason = refusal.Reason
			}
		}()
		module := EmitModule(program, absRuntime(t), Origin{Name: "app.quill", Source: source}, options)
		if len(module.Refused) > 0 {
			reason = module.Refused[0].Reason
		}
	}()
	return reason
}

// The expression form assume(value, P) is not tested at run time, so a checked build refuses one
// whose fact a run could test, and builds one that names a bodiless fact.
func TestCheckedBuildRefusesAnUntestedAssumeExpression(t *testing.T) {
	const testable = `fact positive(n) = n > 0
pub f : (n: int) -> int
f = n -> assume(n, positive(n))
`
	const bodiless = `fact owns(n)
pub f : (n: int) -> int
f = n -> assume(n, owns(n))
`
	if reason := emitRefusal(t, testable, Options{Checked: true}); !strings.Contains(reason, "the expression form is not tested yet") {
		t.Errorf("refusal = %q", reason)
	}
	if reason := emitRefusal(t, testable, Options{}); reason != "" {
		t.Errorf("a release build refused: %q", reason)
	}
	if reason := emitRefusal(t, bodiless, Options{Checked: true}); reason != "" {
		t.Errorf("a bodiless fact refused: %q", reason)
	}
}

// An assumed binding emitted as a shared loop skips the guard, so a checked build refuses it.
func TestCheckedBuildRefusesAnAssumedLinearBinding(t *testing.T) {
	const source = `assume nonTailSum : (xs: Array<int>) -> int where r -> r >= 0
nonTailSum = xs -> match xs {
  [] -> 0,
  [x, ...rest] -> x + nonTailSum(rest)
}
`
	if reason := emitRefusal(t, source, Options{Checked: true}); !strings.Contains(reason, "assumed result facts are not tested there yet") {
		t.Errorf("refusal = %q", reason)
	}
	if reason := emitRefusal(t, source, Options{}); reason != "" {
		t.Errorf("a release build refused: %q", reason)
	}
}

// A checked build records every demand it cannot test, not the first, and each only once
// although the emitter reads a function's demands more than once.
func TestCheckedBuildCollectsEveryRefusal(t *testing.T) {
	const source = `fact positive(n) = n > 0
assume pick : (xs: Array<int>) -> int where r -> r >= 0
pick = xs -> match xs {
  [] -> 0,
  [x, ...rest] -> x + pick(rest)
}
assume other : (xs: Array<int>) -> int where r -> r >= 0
other = xs -> match xs {
  [] -> 0,
  [x, ...rest] -> x + other(rest)
}
pub f : (n: int) -> int
f = n -> assume(n, positive(n))
`
	program := checkSource(t, "app.quill", source)
	module := EmitModule(program, absRuntime(t), Origin{Name: "app.quill", Source: source}, Options{Checked: true})
	if len(module.Refused) != 3 {
		t.Fatalf("refused = %v, want pick, other and the assume expression", module.Refused)
	}
}

const assumedNamedResultSource = `import "quill/prelude"
type Day = string where s -> String.length(s) == 10

assume format : (y: int) -> Day
format = y -> Int.toString(y)

main = ok(format(%s))
`

// A checked build tests a named refined type that an assumed binding states of its result, by
// the type's own predicate; a release build trusts the declaration (design.md#assume).
func TestCheckedRunTestsAnAssumedNamedResult(t *testing.T) {
	for _, test := range []struct {
		name    string
		year    string
		checked bool
		want    string
	}{
		{"a result that holds", "1234567890", true, "1234567890"},
		{"a result that fails", "2026", true, "format was assumed to return a Day; result 2026"},
		{"a release build trusts it", "2026", false, "2026"},
	} {
		t.Run(test.name, func(t *testing.T) {
			source := strings.Replace(assumedNamedResultSource, "%s", test.year, 1)
			js := EmitModule(checkSource(t, "app.quill", source), absRuntime(t), Origin{Name: "app.quill", Source: source}, Options{Checked: test.checked}).JS
			dir := foreignDir(t, js)
			runner := `try {
  const { $run } = await import("./program.mjs");
  const exit = await $run();
  const [value, ok] = exit.value();
  process.stdout.write(ok ? String(value) : String(exit.cause()[0].message ?? exit.cause()[0]));
} catch (error) {
  process.stdout.write(error.message);
}`
			if err := os.WriteFile(filepath.Join(dir, "run.mjs"), []byte(runner), 0o644); err != nil {
				t.Fatal(err)
			}
			out, err := runNode(t, dir)
			if err != nil {
				t.Fatalf("node: %v\n%s\nmodule:\n%s", err, out, js)
			}
			if !strings.Contains(out, test.want) {
				t.Errorf("printed %q, want %q\nmodule:\n%s", out, test.want, js)
			}
		})
	}
}
