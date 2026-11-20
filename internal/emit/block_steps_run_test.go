package emit

import "testing"

// lazyMonad is a Monad whose flatMap defers its work until the value is forced,
// as an Effect's does, so a block over it shows where each step runs. Its
// dictionary is in the test module, so the module runs without the prelude's.
const lazyMonad = `type Lazy<a> = Lazy { run: unit -> a }
force : Lazy<a> -> a
force = m -> match m { Lazy { run } -> run(()) }
implement Functor<Lazy> {
  map = (f, m) -> Lazy { run: u -> f(force(m)) }
}
implement Monad<Lazy> {
  of = value -> Lazy { run: u -> value },
  flatMap = (f, m) -> Lazy { run: u -> force(f(force(m))) }
}
`

// A block means flatMap and of (design.md#monad-blocks), so its steps before the
// first bind are lets around the rest: they run once, when the block is evaluated.
// A let after a bind is inside the continuation and runs at each run. Ref.new makes
// the difference observable, so each program counts with a Ref and runs the block's
// Effect twice.
func TestBlockLetsRunWhereTheBindsPutThem(t *testing.T) {
	const header = `import "quill/prelude"
type Out = Result { first: int, second: int }
`
	cases := []struct {
		name   string
		source string
		first  float64
		second float64
	}{
		{
			name: "a let before the first bind is made once, so one cell counts twice",
			source: header + `counter : unit -> Effect<never, never, int>
counter = u -> {
  let n = Ref.new(0);
  do {
    ok(Ref.set(n, Ref.get(n) + 1)),
    ok(Ref.get(n))
  }
}
main = do {
  step <- ok(counter(())),
  a <- step,
  b <- step,
  ok(Result { first: a, second: b })
}
`,
			first: 1, second: 2,
		},
		{
			name: "a top-level block's leading let is made once",
			source: header + `step : Effect<never, never, int> = {
  let n = Ref.new(0);
  do {
    ok(Ref.set(n, Ref.get(n) + 1)),
    ok(Ref.get(n))
  }
}
main = do {
  a <- step,
  b <- step,
  ok(Result { first: a, second: b })
}
`,
			first: 1, second: 2,
		},
		{
			name: "a pure statement between leading lets keeps its place",
			source: header + `counter : unit -> Effect<never, never, int>
counter = u -> {
  let n = Ref.new(0);
  Ref.set(n, 10);
  let start = Ref.get(n);
  do {
    ok(Ref.set(n, Ref.get(n) + 1)),
    ok(start + Ref.get(n))
  }
}
main = do {
  step <- ok(counter(())),
  a <- step,
  b <- step,
  ok(Result { first: a, second: b })
}
`,
			first: 21, second: 22,
		},
		{
			name: "a generic Monad block's leading let is made once",
			source: header + lazyMonad + `counter : unit -> Lazy<int>
counter = u -> {
  let n = Ref.new(0);
  x <- Lazy { run: v -> Ref.set(n, Ref.get(n) + 1) };
  Lazy { run: v -> Ref.get(n) }
}
main = {
  let step = counter(());
  let a = force(step);
  let b = force(step);
  ok(Result { first: a, second: b })
}
`,
			first: 1, second: 2,
		},
		{
			name: "a let after a bind is made at each run",
			source: header + `counter : unit -> Effect<never, never, int>
counter = u -> {
  start <- ok(0);
  let n = Ref.new(start);
  do {
    ok(Ref.set(n, Ref.get(n) + 1)),
    ok(Ref.get(n))
  }
}
main = do {
  step <- ok(counter(())),
  a <- step,
  b <- step,
  ok(Result { first: a, second: b })
}
`,
			first: 1, second: 1,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := runEmittedResult(t, checkSource(t, "block.quill", c.source))
			if got["first"] != c.first || got["second"] != c.second {
				t.Fatalf("got %v, want first %v, second %v", got, c.first, c.second)
			}
		})
	}
}

// A step may rebind a name: the one already in the block, a parameter, or a
// top-level binding, and its own value reads the binding it replaces. The emitted
// const must neither repeat a const of the same scope nor read itself before it is
// initialised, so each program runs, and the value shows which binding each read
// reached.
func TestBlockStepsRebindNames(t *testing.T) {
	const header = `import "quill/prelude"
type Out = Result { first: int, second: int }
`
	cases := []struct {
		name   string
		source string
		first  float64
		second float64
	}{
		{
			name: "a do step rebinds an earlier step",
			source: header + `main = do {
  x <- ok(1),
  y <- ok(x),
  x <- ok(x + 1),
  ok(Result { first: y, second: x })
}
`,
			first: 1, second: 2,
		},
		{
			name: "a do step rebinds a parameter its value reads",
			source: header + `bump : int -> Effect<never, never, int>
bump = x -> do {
  x <- ok(x + 1),
  ok(x * 10)
}
main = do {
  a <- bump(1),
  b <- bump(a),
  ok(Result { first: a, second: b })
}
`,
			first: 20, second: 210,
		},
		{
			name: "a do step rebinds a top-level name its value reads",
			source: header + `x : int = 5
main = do {
  x <- ok(x + 1),
  ok(Result { first: x, second: x + 1 })
}
`,
			first: 6, second: 7,
		},
		{
			name: "a pure block's let rebinds an earlier let",
			source: header + `twice : int -> int
twice = n -> {
  let x = n;
  let x = x + x;
  x
}
main = ok(Result { first: twice(1), second: twice(4) })
`,
			first: 2, second: 8,
		},
		{
			name: "an Effect block's leading let rebinds an earlier one",
			source: header + `bump : int -> Effect<never, never, int>
bump = n -> {
  let x = n;
  let x = x + 1;
  do { ok(x) }
}
main = do {
  a <- bump(1),
  b <- bump(a),
  ok(Result { first: a, second: b })
}
`,
			first: 2, second: 3,
		},
		{
			name: "a generic Monad block's let rebinds a bound name",
			source: header + lazyMonad + `bump : int -> Lazy<int>
bump = n -> {
  x <- Lazy { run: u -> n };
  let x = x + 1;
  Lazy { run: u -> x * 2 }
}
main = ok(Result { first: force(bump(1)), second: force(bump(4)) })
`,
			first: 4, second: 10,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := runEmittedResult(t, checkSource(t, "rebind.quill", c.source))
			if got["first"] != c.first || got["second"] != c.second {
				t.Fatalf("got %v, want first %v, second %v", got, c.first, c.second)
			}
		})
	}
}
