package emit

import "testing"

// Each case is a `requires` clause whose equality has a compound operand. The
// checked build renders the clause as JavaScript and must group it as the Quill
// source does, so a call that satisfies the clause returns its argument.
func TestCheckedEqualityOperandsRunInNode(t *testing.T) {
	cases := []struct {
		name   string
		source string
		print  string
		want   string
	}{
		{
			name: "comparison as the right operand of equality",
			source: `import "quill/prelude"
pub check : (n: int) -> int requires false == (n == 0)
check = n -> n
`,
			print: "m.check(5)",
			want:  `5`,
		},
		{
			name: "disjunction as the left operand of equality",
			source: `import "quill/prelude"
pub check : (n: int) -> int requires (n > 0 or n < 0) == true
check = n -> n
`,
			print: "m.check(5)",
			want:  `5`,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			js := EmitModule(checkSource(t, "app.quill", tc.source), absRuntime(t), Origin{Name: "app.quill", Source: tc.source}, Options{Checked: true}).JS
			runner := `import * as m from "./program.mjs";
console.log(JSON.stringify(` + tc.print + `));
`
			out, err := runNodeOn(t, js, runner)
			if err != nil {
				t.Fatalf("node: %v\n%s", err, out)
			}
			if want := tc.want + "\n"; string(out) != want {
				t.Errorf("printed:\n%s\nwant:\n%s", out, want)
			}
		})
	}
}
