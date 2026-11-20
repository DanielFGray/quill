package emit

import (
	"os"
	"strings"
	"testing"
)

// Each case is an Effect match the checker accepts, run under Node in the checked
// build the fuzz oracle uses. The host's out service records one line per call, so
// the expected lines show which arm ran. The first matching arm wins, and a catch-all
// receives the failure that no earlier arm took.
func TestEffectMatchArmsRunInNode(t *testing.T) {
	fixture := func(name string) string {
		t.Helper()
		source, err := os.ReadFile("testdata/effect-match/" + name)
		if err != nil {
			t.Fatal(err)
		}
		return string(source)
	}
	const header = `import "quill/prelude"
error A { why: string }
error B { why: string }
error C { why: string }
service out : { putInt: int -> unit, putBool: bool -> unit, putStr: string -> unit }
`
	const outType = `{ out: { putInt: int -> unit, putBool: bool -> unit, putStr: string -> unit } }`
	cases := []struct {
		name   string
		source string
		want   string
	}{
		{
			name: "a catch-all alone on a pure scrutinee",
			source: header + `main : Effect<` + outType + `, never, unit> = do { v <- match 2 { _ -> ok(3) }, out.putInt(v) }
`,
			want: `["i 3"]`,
		},
		{
			name: "a binding alone on a pure scrutinee",
			source: header + `main : Effect<` + outType + `, never, unit> = do { v <- match 2 { n -> ok(n) }, out.putInt(v) }
`,
			want: `["i 2"]`,
		},
		{
			name:   "or-pattern of whole tags with a catch-all",
			source: fixture("effect-match-or-pattern-and-rest-arm.quill"),
			want:   `["i 1"]`,
		},
		{
			name:   "binding rest arm after a tag arm",
			source: fixture("effect-match-binding-rest-arm.quill"),
			want:   `["i 3"]`,
		},
		{
			name: "a tag arm before a catch-all wins for its own tag",
			source: header + `e0 : Effect<` + outType + `, (A | B), int>
e0 = err(A { why: "x" })
main : Effect<` + outType + `, never, unit> = do { v <- match e0 { A { why: w } -> ok(1), _ -> ok(3) }, out.putInt(v) }
`,
			want: `["i 1"]`,
		},
		{
			name: "or-pattern binds a name from differently named fields",
			source: header + `error D { reason: string }
e0 : Effect<` + outType + `, (A | D), string>
e0 = err(D { reason: "r" })
main : Effect<` + outType + `, never, unit> = do { s <- match e0 { A { why: w } | D { reason: w } -> ok(w) }, out.putStr(s) }
`,
			want: `["s r"]`,
		},
		{
			name: "or-pattern binds the field of the alternative that matched",
			source: header + `error D { reason: string }
e0 : Effect<` + outType + `, (A | D), string>
e0 = err(A { why: "q" })
main : Effect<` + outType + `, never, unit> = do { s <- match e0 { A { why: w } | D { reason: w } -> ok(w) }, out.putStr(s) }
`,
			want: `["s q"]`,
		},
		{
			name:   "a failure raised by the A arm is not caught by the B arm",
			source: fixture("effect-match-arm-failure-caught-by-sibling-arm.quill"),
			want:   `["s failed B ","s from the A arm"]`,
		},
		{
			name: "a failure raised by the B arm is not caught by the A arm",
			source: header + `e0 : Effect<never, (A), string>
e0 = match (if true then err(B { why: "b" }) else err(A { why: "a" })) { B { why: x } -> err(A { why: "from the B arm" }), A { why: y } -> ok("the A arm ran") }
main : Effect<` + outType + `, never, unit> = match (do { v <- e0, out.putStr(v) }) { A { why: w } -> do { out.putStr("failed A "), out.putStr(w) } }
`,
			want: `["s failed A ","s from the B arm"]`,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := runServiceProgram(t, tc.source); got != tc.want {
				t.Errorf("lines:\n%s\nwant:\n%s", got, tc.want)
			}
		})
	}
}

// runServiceProgram compiles a module in the checked build the fuzz oracle uses,
// runs its main under Node with a host out service, and returns the lines the host
// recorded as JSON. A run that fails prints its defect and fails the test.
func runServiceProgram(t *testing.T, source string) string {
	t.Helper()
	js := EmitModule(checkSource(t, "app.quill", source), absRuntime(t), Origin{Name: "app.quill", Source: source}, Options{Checked: true}).JS
	runner := `import { $run } from "./program.mjs";
const lines = [];
const out = {
  putInt: (n) => { lines.push("i " + n); },
  putBool: (b) => { lines.push("b " + b); },
  putStr: (s) => { lines.push("s " + s); },
};
const exit = await $run(new Map([["out", out]]));
if (!exit.isSuccess()) {
  console.error(String(exit.cause()[0]));
  process.exit(1);
}
console.log(JSON.stringify(lines));
`
	out, err := runNodeOn(t, js, runner)
	if err != nil {
		t.Fatalf("node: %v\n%s\nmodule:\n%s", err, out, js)
	}
	return strings.TrimSpace(string(out))
}
