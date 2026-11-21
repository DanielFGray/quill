package emit

import "testing"

// A closed update whose base is a call binds the base once and reads each field
// it keeps from it (design.md#record-update). The update may stand where there is
// no statement list to bind into: an argument of an Effect call, which a do step
// or a branch holds. Each program counts the base's calls with a Ref, so a base
// read once per kept field shows up in the count.
func TestClosedUpdateOfACallBaseRunsItOnce(t *testing.T) {
	const header = `import "quill/prelude"
type Out = Result { got: int, calls: int }
calls : Ref<int>
calls <- sync(() -> Ref.new(0))
mk : string -> { a: string, b: int, c: int }
mk = s -> {
  Ref.set(calls, Ref.get(calls) + 1);
  { a: s, b: 1, c: 3 }
}
use : { a: string, b: int, c: int } -> Effect<never, never, int>
use = r -> ok(r.b + r.c)
`
	cases := []struct {
		name   string
		source string
		got    float64
	}{
		{
			name: "an argument of an Effect call in a do step",
			source: header + `main = do {
  n <- use({ ...mk("x"), b: 2 }),
  ok(Result { got: n, calls: Ref.get(calls) })
}
`,
			got: 5,
		},
		{
			name: "an argument of an Effect call in a branch",
			source: header + `pick : bool -> Effect<never, never, int>
pick = flag -> if flag then use({ ...mk("x"), b: 2 }) else ok(0)
main = do {
  n <- pick(true),
  ok(Result { got: n, calls: Ref.get(calls) })
}
`,
			got: 5,
		},
		{
			name: "a pure value in a branch",
			source: header + `pick : bool -> int
pick = flag -> if flag then { ...mk("x"), b: 2 }.c else 0
main = do {
  n <- ok(pick(true)),
  ok(Result { got: n, calls: Ref.get(calls) })
}
`,
			got: 3,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := runEmittedResult(t, checkSource(t, "update.quill", c.source))
			if got["got"] != c.got || got["calls"] != float64(1) {
				t.Fatalf("got %v, want got %v and calls 1", got, c.got)
			}
		})
	}
}
