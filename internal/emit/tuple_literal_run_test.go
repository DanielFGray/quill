package emit

import "testing"

// Each case is a tuple match whose arm has a literal inside the tuple. The checker
// accepts each one, and the decision tree tests the literal as one column of the
// tuple. The host's out service records each value, so the lines show which arm won.
func TestTupleLiteralSubpatternsRunInNode(t *testing.T) {
	const header = `import "quill/prelude"
service out : { putInt: int -> unit, putBool: bool -> unit, putStr: string -> unit }
`
	const outType = `{ out: { putInt: int -> unit, putBool: bool -> unit, putStr: string -> unit } }`
	cases := []struct {
		name   string
		source string
		want   string
	}{
		{
			name: "int literal in a tuple, Effect-typed",
			source: header + `main : Effect<` + outType + `, never, unit> = do { v <- match (1, 2) { (1, b) -> ok(b), _ -> ok(0) }, out.putInt(v) }
`,
			want: `["i 2"]`,
		},
		{
			name: "int literal in a tuple falls through to the catch-all",
			source: header + `main : Effect<` + outType + `, never, unit> = do { v <- match (3, 2) { (1, b) -> ok(b), _ -> ok(0) }, out.putInt(v) }
`,
			want: `["i 0"]`,
		},
		{
			name: "int literal in a tuple, pure result",
			source: header + `v : int
v = match (1, 2) { (1, b) -> b, _ -> 0 }
main : Effect<` + outType + `, never, unit> = out.putInt(v)
`,
			want: `["i 2"]`,
		},
		{
			name: "string literal in a tuple, tested in source order",
			source: header + `main : Effect<` + outType + `, never, unit> = do { v <- match ("b", 7) { ("a", n) -> ok(n), ("b", n) -> ok(n + 1), _ -> ok(0) }, out.putInt(v) }
`,
			want: `["i 8"]`,
		},
		{
			name: "string literal in a tuple, catch-all arm",
			source: header + `main : Effect<` + outType + `, never, unit> = do { v <- match ("c", 7) { ("a", n) -> ok(n), ("b", n) -> ok(n + 1), _ -> ok(0) }, out.putInt(v) }
`,
			want: `["i 0"]`,
		},
		{
			name: "bool literal in a tuple",
			source: header + `main : Effect<` + outType + `, never, unit> = do { v <- match (false, 5) { (true, n) -> ok(n), (false, n) -> ok(0 - n) }, out.putInt(v) }
`,
			want: `["i -5"]`,
		},
		{
			name: "literal nested in a tuple inside a tuple",
			source: header + `main : Effect<` + outType + `, never, unit> = do { v <- match ((1, 2), 3) { ((1, x), 3) -> ok(x), _ -> ok(0) }, out.putInt(v) }
`,
			want: `["i 2"]`,
		},
		{
			name: "literal in a tuple with a shared catch-all after a literal in another column",
			source: header + `main : Effect<` + outType + `, never, unit> = do { v <- match (2, true) { (1, true) -> ok(1), (2, false) -> ok(2), (_, true) -> ok(3), _ -> ok(4) }, out.putInt(v) }
`,
			want: `["i 3"]`,
		},
		{
			name: "or-pattern of tuples with literals binds from the matched alternative",
			source: header + `main : Effect<` + outType + `, never, unit> = do { v <- match (2, 5) { (1, b) | (2, b) -> ok(b), _ -> ok(0) }, out.putInt(v) }
`,
			want: `["i 5"]`,
		},
		{
			name: "literal in a tuple inside a constructor field, matching",
			source: header + `type Box = Wrap { pair: (int, int) } | Empty
b : Box
b = Wrap { pair: (1, 7) }
v : int
v = match b { Wrap { pair: (1, n) } -> n, Wrap { pair: x } -> 1, Empty -> 0 }
main : Effect<` + outType + `, never, unit> = out.putInt(v)
`,
			want: `["i 7"]`,
		},
		{
			name: "literal in a tuple inside a constructor field, falling through",
			source: header + `type Box = Wrap { pair: (int, int) } | Empty
b : Box
b = Wrap { pair: (2, 7) }
v : int
v = match b { Wrap { pair: (1, n) } -> n, Wrap { pair: x } -> 1, Empty -> 0 }
main : Effect<` + outType + `, never, unit> = out.putInt(v)
`,
			want: `["i 1"]`,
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
