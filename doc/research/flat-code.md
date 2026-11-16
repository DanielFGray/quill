# Flat code: early exit on a missing value

Status: research. This file decides nothing and recommends nothing. The design is the
coordinator's. Task: ts-457ee8.

## Summary

- Quill code nests one level per optional value. In the corpus, the only program that
  does this at scale is `examples/webgl/main.quill`: 13 of its 13 two-arm Option
  matches have a None arm that is a bare constant exit (`ok(None)`), and
  `createShaderProgram` nests 9 constructs deep (Part 1).
- Every language studied has one construct, or one library function, that turns "this
  value is absent, so the whole computation ends with this result" into a single
  line. They differ on three points: what the exit returns, whether the exit is fixed
  by the construct or chosen by the programmer, and whether it composes with an effect
  that wraps the optional value (Part 2).
- Quill already has the parts for some candidate forms, and lacks the parts for
  others. Part 3 lists each candidate with what it needs from the checker. It does not
  rank them.

Terms used in this file:

- **Early exit**: a step that ends the enclosing block with a result and skips the
  remaining steps.
- **Exit value**: the result the early exit gives (`None`, `Err(e)`, `ok(None)`).
- **The webgl case**: an effect whose success value is an Option, such as
  `Effect<{}, never, Option<ShaderHandle>>`. The step runs, and the value it produced
  may then be absent.

## Part 1. The corpus

### Method

`measure.js` (in `doc/research/flat-code/`) builds the compiler, runs
`quill dump-syntax` on every `.quill` file under `examples/`, `program/` and `stdlib/`
(files under `regress/` and `testdata/` skipped), and walks the syntax tree the
compiler's own parser produced. Rerun it from the repository root:

```bash
bun doc/research/flat-code/measure.js > /tmp/flat-code-table.md
```

The header comment of the script holds the exact definitions. In short:

- **depth**: the most `match` arm bodies, `do` blocks and `if` branches inside one
  another in one function. An `else if` stays at the level of its `if`. A lambda adds
  nothing.
- **matchDepth**: the same walk counting only `match` arm bodies.
- **optionMatch**: a match with exactly two arms, no guards, with the constructor
  patterns `None` and `Some`.
- **noneExit**: an optionMatch whose None arm is `None`, `ok(None)`, `ok(())` or `()`.
- **noneFail**: an optionMatch whose None arm is `err(..)` or `Err {..}`.
- **resultMatch**: a match with exactly two arms, no guards, with `Ok` and `Err`.
- **errRaise**: a resultMatch whose Err arm passes the bound error on unchanged
  (`Err { cause: e }` or `err(e)`). **errWrap**: its Err arm builds a new error.
- **catchRaise**: any match arm that is a bare variable whose body is `err(v)` for
  that variable. This is the Effect-match re-raise of
  [design.md#catch-all-binder](../design.md#catch-all-binder).

Limits. The checker does not run, so a "Result match" is any match on `Ok` and `Err`
constructors, and an Effect match is recognised only by its catch-all arm. A user type
that defines its own `Some`, `None`, `Ok` or `Err` would be counted. A function is a
top-level value, `let rec`, `main`, `test`, or protocol-implementation method; a
lambda inside it counts toward the function. `.quill.md` files are not read (none sit
in these roots).

### Result (script output, 62 files, 880 functions)

Files that declare no function are omitted from the table.

| file | fns | depth | matchDepth | optionMatch | noneExit | noneFail | resultMatch | errRaise | errWrap | catchRaise |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| examples/adt-match/main.quill | 5 | 1 | 1 | 0 | 0 | 0 | 0 | 0 | 0 | 0 |
| examples/do-block/main.quill | 2 | 1 | 0 | 0 | 0 | 0 | 0 | 0 | 0 | 0 |
| examples/launch/main.quill | 5 | 2 | 1 | 1 | 0 | 1 | 0 | 0 | 0 | 0 |
| examples/operators/main.quill | 18 | 1 | 1 | 0 | 0 | 0 | 0 | 0 | 0 | 0 |
| examples/pure-values/main.quill | 5 | 1 | 0 | 0 | 0 | 0 | 0 | 0 | 0 | 0 |
| examples/rejected-main/main.quill | 2 | 2 | 2 | 0 | 0 | 0 | 0 | 0 | 0 | 0 |
| examples/rejected-match/main.quill | 2 | 1 | 1 | 0 | 0 | 0 | 0 | 0 | 0 | 0 |
| examples/services/main.quill | 6 | 2 | 1 | 0 | 0 | 0 | 0 | 0 | 0 | 0 |
| examples/webgl/main.quill | 10 | 9 | 5 | 13 | 13 | 0 | 0 | 0 | 0 | 0 |
| program/catalog/catalog.quill | 22 | 3 | 2 | 5 | 0 | 3 | 3 | 0 | 1 | 0 |
| program/compiler/types/lemmas/unifier.quill | 13 | 3 | 0 | 0 | 0 | 0 | 0 | 0 | 0 | 0 |
| program/compiler/types/pure_unifier.quill | 59 | 9 | 8 | 0 | 0 | 0 | 0 | 0 | 0 | 0 |
| program/compiler/types/recursion_probes.quill | 12 | 2 | 1 | 0 | 0 | 0 | 0 | 0 | 0 | 0 |
| program/compiler/types/run_cases.quill | 22 | 2 | 2 | 0 | 0 | 0 | 0 | 0 | 0 | 0 |
| program/compiler/types/tree/usage.quill | 5 | 1 | 1 | 0 | 0 | 0 | 0 | 0 | 0 | 0 |
| program/compiler/types/tree_unifier.quill | 60 | 9 | 8 | 0 | 0 | 0 | 0 | 0 | 0 | 0 |
| program/compiler/types/types.quill | 175 | 7 | 7 | 0 | 0 | 0 | 0 | 0 | 0 | 0 |
| program/config-fallback/main.quill | 5 | 4 | 1 | 0 | 0 | 0 | 0 | 0 | 0 | 0 |
| program/config-fallback/today.quill | 5 | 1 | 1 | 0 | 0 | 0 | 0 | 0 | 0 | 0 |
| program/file_fanout/fanout.quill | 9 | 2 | 1 | 0 | 0 | 0 | 0 | 0 | 0 | 0 |
| program/geometry/index.quill | 2 | 0 | 0 | 0 | 0 | 0 | 0 | 0 | 0 | 0 |
| program/geometry/lorentz-applied.quill | 29 | 0 | 0 | 0 | 0 | 0 | 0 | 0 | 0 | 0 |
| program/geometry/lorentz.quill | 29 | 0 | 0 | 0 | 0 | 0 | 0 | 0 | 0 | 0 |
| program/geometry/point-reflection.quill | 4 | 0 | 0 | 0 | 0 | 0 | 0 | 0 | 0 | 0 |
| program/geometry/seed.quill | 12 | 2 | 2 | 0 | 0 | 0 | 0 | 0 | 0 | 0 |
| program/geometry/tiling.quill | 23 | 3 | 3 | 0 | 0 | 0 | 0 | 0 | 0 | 0 |
| program/posts/posts.quill | 15 | 4 | 1 | 2 | 1 | 0 | 0 | 0 | 0 | 0 |
| program/posts/schema.quill | 5 | 3 | 1 | 1 | 0 | 1 | 0 | 0 | 0 | 0 |
| program/posts/sql.quill | 5 | 0 | 0 | 0 | 0 | 0 | 0 | 0 | 0 | 0 |
| program/protocols/core.quill | 54 | 3 | 3 | 5 | 0 | 0 | 0 | 0 | 0 | 0 |
| program/showcase/facts-leak.quill | 2 | 0 | 0 | 0 | 0 | 0 | 0 | 0 | 0 | 0 |
| program/showcase/facts.quill | 3 | 2 | 0 | 0 | 0 | 0 | 0 | 0 | 0 | 0 |
| program/showcase/mixed-blocks.quill | 3 | 3 | 0 | 0 | 0 | 0 | 0 | 0 | 0 | 0 |
| program/showcase/protocols.quill | 4 | 1 | 1 | 0 | 0 | 0 | 0 | 0 | 0 | 0 |
| program/showcase/result-guarantees.quill | 8 | 2 | 0 | 0 | 0 | 0 | 0 | 0 | 0 | 0 |
| program/showcase/shipper-future.quill | 3 | 0 | 0 | 0 | 0 | 0 | 0 | 0 | 0 | 0 |
| program/showcase/shipper.quill | 9 | 4 | 1 | 1 | 0 | 1 | 0 | 0 | 0 | 0 |
| program/showcase/tests-future.quill | 2 | 1 | 0 | 0 | 0 | 0 | 0 | 0 | 0 | 0 |
| program/showcase/types.quill | 6 | 1 | 1 | 1 | 0 | 0 | 0 | 0 | 0 | 0 |
| program/tasks/app.quill | 36 | 5 | 2 | 7 | 0 | 0 | 0 | 0 | 0 | 0 |
| program/tasks/commands.quill | 31 | 4 | 1 | 9 | 0 | 0 | 0 | 0 | 0 | 0 |
| program/tasks/entry.quill | 30 | 2 | 2 | 1 | 0 | 0 | 0 | 0 | 0 | 0 |
| program/tasks/store.quill | 2 | 0 | 0 | 0 | 0 | 0 | 0 | 0 | 0 | 0 |
| program/tasks/stories.quill | 30 | 1 | 1 | 0 | 0 | 0 | 0 | 0 | 0 | 0 |
| program/tasks/view.quill | 21 | 3 | 1 | 0 | 0 | 0 | 0 | 0 | 0 | 0 |
| program/tests/arithmetic.quill | 3 | 0 | 0 | 0 | 0 | 0 | 0 | 0 | 0 | 0 |
| program/tests/broken-rejects.quill | 1 | 0 | 0 | 0 | 0 | 0 | 0 | 0 | 0 | 0 |
| program/tests/broken.quill | 3 | 0 | 0 | 0 | 0 | 0 | 0 | 0 | 0 | 0 |
| program/tests/rejects.quill | 2 | 0 | 0 | 0 | 0 | 0 | 0 | 0 | 0 | 0 |
| program/tuples/index.quill | 4 | 1 | 1 | 0 | 0 | 0 | 0 | 0 | 0 | 0 |
| stdlib/clock.quill | 1 | 0 | 0 | 0 | 0 | 0 | 0 | 0 | 0 | 0 |
| stdlib/concurrency.quill | 5 | 0 | 0 | 0 | 0 | 0 | 0 | 0 | 0 | 0 |
| stdlib/ordered_map.quill | 15 | 4 | 2 | 0 | 0 | 0 | 0 | 0 | 0 | 0 |
| stdlib/resource.quill | 1 | 1 | 0 | 0 | 0 | 0 | 0 | 0 | 0 | 0 |
| stdlib/resource_test.quill | 11 | 3 | 0 | 0 | 0 | 0 | 0 | 0 | 0 | 0 |
| stdlib/semaphore.quill | 6 | 3 | 1 | 0 | 0 | 0 | 0 | 0 | 0 | 0 |
| stdlib/semaphore_test.quill | 4 | 3 | 0 | 0 | 0 | 0 | 0 | 0 | 0 | 0 |
| stdlib/test_clock.quill | 7 | 4 | 1 | 0 | 0 | 0 | 0 | 0 | 0 | 0 |
| stdlib/test_clock_test.quill | 7 | 4 | 0 | 0 | 0 | 0 | 0 | 0 | 0 | 0 |
| **total** (62 files) | 880 | 9 | 8 | **46** | **14** | **6** | **3** | **0** | **1** | **0** |

Five deepest functions (by depth, then matchDepth, then path):

| function | depth | matchDepth |
| --- | ---: | ---: |
| `pUnifyRows` — program/compiler/types/pure_unifier.quill:388 | 9 | 8 |
| `pUnifyRows` — program/compiler/types/tree_unifier.quill:398 | 9 | 8 |
| `createShaderProgram` — examples/webgl/main.quill:50 | 9 | 5 |
| `main` — examples/webgl/main.quill:163 | 9 | 4 |
| `sameParams` — program/compiler/types/types.quill:342 | 7 | 7 |

Files with no function (type-only modules) are omitted from the table; 62 files and 880 functions in all.

### What the table shows

- The pattern is concentrated. `examples/webgl/main.quill` holds 13 of the 46 two-arm
  Option matches, and all 13 have a constant-exit None arm. One more constant exit is in
  `program/posts/posts.quill`. The other 32 Option matches do something with the None
  arm (a default, a different value, or `err(..)`: 6 of them fail).
- The Result shape is rare: 3 two-arm Ok/Err matches, none re-raising the error
  unchanged, 1 wrapping it in a new error. No match arm in the corpus is the Effect
  re-raise `rest -> err(rest)`.
- The deepest functions outside webgl (`pUnifyRows` at depth 9 in two files, `sameParams`
  at depth 7) nest matches on compiler data types such as `PDone` and `RowOk`. Those are
  multi-constructor dispatch, not Option or Result exits, so an early-exit form for
  missing values would not flatten them.
- The sample is small for this pattern: one program (webgl) supplies almost all of it.
  The corpus does not show how often real Quill code meets it.

## Part 2. Prior art

Each section gives the exact form, what the early exit returns, how it behaves when
the optional value sits inside an effect, and the cost its own community states. Where
a page states no cost, the section says so; no cost is supplied from memory. Every
sketch is Quill-like pseudocode for `createShaderProgram` in that language's style,
with the same steps as `examples/webgl/main.quill:50-79`: compile two shaders (each an
Effect of Option), create a program (an Effect of Option), attach, link, check the link
status (a bool), look up a uniform (an Option), and return `Some(Shader)`. A sketch is
this file's reading of a form, not code any compiler accepts.

### Today, for reference

```quill
createShaderProgram = (gl, vertexSource, fragmentSource) -> do {
  vertexOption <- compileShader(gl, vertexShaderType(gl), vertexSource),
  match vertexOption {
    None -> ok(None),
    Some { value: vertex } -> do {
      fragmentOption <- compileShader(gl, fragmentShaderType(gl), fragmentSource),
      match fragmentOption {
        None -> ok(None),
        Some { value: fragment } -> do { ... }   -- four more levels
      }
    }
  }
}
```

### Rust: `?` and `let ... else`

Sources: [the `?` operator in the Rust Reference](https://doc.rust-lang.org/reference/expressions/operator-expr.html#the-question-mark-operator);
[RFC 3137, let-else](https://rust-lang.github.io/rfcs/3137-let-else.html).

Forms.

- `expr?`. For `Option<T>`, `Some(val)` evaluates to `val`, and `None` returns `None`
  from the enclosing function. For `Result<T, E>`, `Ok(val)` evaluates to `val` and
  `Err(e)` returns `Err(From::from(e))`. The Reference says the operator is
  roughly `match Try::branch(expr)` returning `FromResidual::from_residual(residual)`,
  and that the `Try` trait is unstable and cannot be implemented for user types.
- `let PATTERN: TYPE = EXPRESSION else DIVERGING_BLOCK;` (RFC 3137). The `else` block
  must have type `!` (never): `return`, `break`, `continue`, a panic, or a call to a
  diverging function. Names bound by the pattern are in scope after the statement.

Exit value. `?` returns the residual of the operand's own type (`None`, or the converted
`Err`). `let-else` returns whatever its `else` block returns, so the programmer chooses
it.

Inside an effect. The fetched pages say nothing about `async`. The Reference's examples
show `?` in functions whose return type is `Option` or `Result`; the exit is the
function's return, so the exit type is the function's own type, not the operand's.

Costs stated by the source. RFC 3137, drawbacks: the divergence rule "might be difficult
to explain or lead to confusing errors for programmers new to this feature", and a
raw `if { } else { }` in the expression position followed by `else` "is likely to be
unclear if anyone writes it", so the RFC proposes parentheses there.

Sketch.

```quill
-- `?` on the step's result: None exits with ok(None)
createShaderProgram = (gl, vs, fs) -> do {
  vertex   <- compileShader(gl, vertexShaderType(gl), vs)?,
  fragment <- compileShader(gl, fragmentShaderType(gl), fs)?,
  program  <- sync(() -> createProgram(gl))?,
  ...,
  linked   <- sync(() -> getProgramParameter(gl, program, linkStatus(gl))),
  -- let-else form: the else block states the exit
  let Some { value: angle } = getUniformLocation(gl, program, "angle") else ok(None),
  ok(Some { value: Shader { program, angle } })
}
```

### Swift: `guard let`

Source: [The Swift Programming Language, Control Flow, Early Exit](https://github.com/swiftlang/swift-book/blob/main/TSPL.docc/LanguageGuide/ControlFlow.md)
(the rendered page, [docs.swift.org](https://docs.swift.org/swift-book/documentation/the-swift-programming-language/controlflow/#Early-Exit),
is script-built and returned no text to the fetch tool, so the Markdown source was read).

Form. `guard let name = optionalExpr else { ... }`, and in general
`guard condition else { ... }`. The source says: "a `guard` statement always has an
`else` clause", "That branch must transfer control to exit the code block in which the
`guard` statement appears" (`return`, `break`, `continue`, `throw`, or a call that never
returns), and the bound names "are available for the rest of the code block that the
`guard` statement appears in".

Exit value. Written in the `else` block, by the programmer.

Inside an effect. The fetched page does not cover `async`.

Costs stated by the source. None stated on that page.

Sketch.

```quill
createShaderProgram = (gl, vs, fs) -> do {
  vertexOption <- compileShader(gl, vertexShaderType(gl), vs),
  guard Some { value: vertex } = vertexOption else ok(None),
  fragmentOption <- compileShader(gl, fragmentShaderType(gl), fs),
  guard Some { value: fragment } = fragmentOption else ok(None),
  ...
}
```

### Kotlin: `?:` with `return`

Source: [Null safety, Elvis operator](https://kotlinlang.org/docs/null-safety.html#elvis-operator).

Form. `expression ?: fallback`. "If the expression to the left of `?:` is not `null`,
the Elvis operator returns it. Otherwise, the Elvis operator returns the expression to
the right." The page continues: "Since `throw` and `return` are expressions in Kotlin,
you can also use them on the right-hand side of the Elvis operator", with the example
`val parent = node.getParent() ?: return null`.

Exit value. Written on the right of `?:` by the programmer (`return null`, or `throw`).
The right side has type `Nothing`, so the whole expression has the left side's non-null
type.

Inside an effect. The page does not cover `suspend` functions.

Costs stated by the source. None stated on that page.

Sketch.

```quill
createShaderProgram = (gl, vs, fs) -> do {
  vertexOption <- compileShader(gl, vertexShaderType(gl), vs),
  vertex <- vertexOption ?: exit(ok(None)),   -- `exit` has type never; see Part 3
  ...
}
```

### Gleam: `use` with `result.try` and `option.then`

Sources: [Language tour, use](https://tour.gleam.run/advanced-features/use/);
[gleam/result](https://gleam-stdlib.hexdocs.pm/gleam/result.html);
[gleam/option](https://gleam-stdlib.hexdocs.pm/gleam/option.html);
[v0.27 release notes](https://gleam.run/news/v0.27-hello-panic-goodbye-try/).

Forms.

- `use a, b <- my_function(args)`: the names before `<-` become the parameters of an
  anonymous function that is the final argument of the call, and the rest of the block
  is its body. The tour's desugaring is `my_function(fn(a, b) { next(a) next(b) })`.
- `result.try(result: Result(a, e), apply fun: fn(a) -> Result(b, e)) -> Result(b, e)`:
  on `Error` the function is not called and the original error is returned.
- `option.then(option: Option(a), apply fun: fn(a) -> Option(b)) -> Option(b)`.
- `option.to_result(option, e)` turns `None` into `Error(e)`.

Exit value. Fixed by the function `use` calls: `result.try` returns the same error,
`option.then` returns `None`. The exit is whatever the callee does with a callback it
chooses not to call. No new control construct exists; `use` is sugar for a call.

Inside an effect. Gleam has no effect type. The fetched pages show no function that
composes `Option` inside another monad; such a function is ordinary library code
(`use v <- my_then_some(effect)`), because `use` accepts any function whose last
argument is a callback.

Costs stated by the source. The tour: the right-hand side "should preferably be a plain
function call"; "Overusing `use` can make code unclear, especially for beginners". The
v0.27 notes state one drawback, since removed: patterns could not be used, only bare
variables. The notes also say `use` replaced the `try` expression, being more general.

Sketch.

```quill
createShaderProgram = (gl, vs, fs) -> {
  use vertex   <- someThen(compileShader(gl, vertexShaderType(gl), vs)),
  use fragment <- someThen(compileShader(gl, fragmentShaderType(gl), fs)),
  use program  <- someThen(sync(() -> createProgram(gl))),
  ...
  ok(Some { value: Shader { program, angle } })
}
-- someThen : (Effect<r, e, Option<a>>, a -> Effect<r, e, Option<b>>) -> Effect<r, e, Option<b>>
-- is written by the program; it returns ok(None) when the option is None.
```

### Roc: `?` and `try`

Source: [Roc tutorial](https://www.roc-lang.org/tutorial).

Form. A postfix `?`: `first_str = strings.first()?`. The tutorial describes it as
"syntax sugar for 'if this is an `Ok`, evaluate to its value; otherwise, `return` the
`Err`'", desugared to a `match` whose branch is `Err(err) => return Err(err)`.

On `try`. The tutorial documents no `try` keyword; lowercase `try` appears only as a
parameter name. Whether an older Roc `try` exists was not checked, because the tutorial
is the only Roc source read.

Option. The tutorial says Roc "does not have `null`, `nil`, `undefined`, or anything
similar" and does not mention `Option`; absence is an `Err` tag. `List.first` returns
`Try`, whose parameters are the `Ok` type and the `Err` type.

Exit value. `Err(err)` with the same error, from the enclosing function.

Inside an effect. The tutorial's effectful functions carry a `!` suffix (for example
`read_str!`); it shows `?` with pure functions, and no example combining `?` with `!`
was read. Not established.

Costs stated by the source. None stated in the page.

Sketch. With absence as an error, the webgl case becomes an effect that fails:

```quill
createShaderProgram = (gl, vs, fs) -> do {
  vertex   <- compileShader(gl, vertexShaderType(gl), vs)?,   -- Effect<{}, (Missing | e), ShaderHandle>
  fragment <- compileShader(gl, fragmentShaderType(gl), fs)?,
  ...
}
```

### OCaml: binding operators (`let*`)

Source: [OCaml manual, Binding operators](https://ocaml.org/manual/5.3/bindingops.html).

Form. `let* x = e1 in e` desugars to `( let* ) e1 (fun x -> e)`. `let* x1 = e1 and* x2 = e2
in e` desugars to `( let* ) (( and* ) e1 e2) (fun (x1, x2) -> e)`. The programmer
defines the operators. The manual's option example:

```ocaml
let ( let* ) o f = match o with None -> None | Some x -> f x
```

Exit value. Whatever the programmer's `( let* )` does on the absent case. The operator
is chosen by name, so a module can define its own.

Inside an effect. A `( let* )` for the composed type is a different operator that
the program writes: it runs the effect, matches the option, and returns the effect's
`None` result. The manual's option monad is the plain `Option` type only.

Costs stated by the source. None stated on that page.

Sketch.

```quill
-- ( let* ) defined for Effect<r, e, Option<a>>:
--   run the step; on None return ok(None); on Some x continue with x.
createShaderProgram = (gl, vs, fs) ->
  let* vertex   = compileShader(gl, vertexShaderType(gl), vs) in
  let* fragment = compileShader(gl, fragmentShaderType(gl), fs) in
  let* program  = sync(() -> createProgram(gl)) in
  ...
```

### Haskell: `do` over `Maybe`, and `MaybeT`

Sources: [Haskell 2010 Report, section 3.14](https://www.haskell.org/onlinereport/haskell2010/haskellch3.html#x8-470003.14);
[`Control.Monad.Trans.Maybe`](https://hackage.haskell.org/package/transformers-0.6.3.0/docs/Control-Monad-Trans-Maybe.html).

Forms.

- Report 3.14: `do {p <- e; stmts} = let ok p = do {stmts}; ok _ = fail "..." in e >>= ok`.
  A failable pattern calls `fail`; `>>`, `>>=` and `fail` belong to the `Monad` class.
  With the `Maybe` instance, a `Nothing` result ends the whole block with `Nothing`.
  (The Report text fetched states the desugaring, not the `Maybe` instance of `Monad`;
  the instance was not fetched.)
- `newtype MaybeT m a = MaybeT { runMaybeT :: m (Maybe a) }`. The module's description:
  "The MaybeT monad transformer extends a monad with the ability to exit the computation
  without returning a value", and "If one exits, the rest of the sequence is skipped and
  the composite action exits." `hoistMaybe :: Applicative m => Maybe b -> MaybeT m b`
  lifts a plain `Maybe`; `maybeToExceptT` and `exceptToMaybeT` convert to and from
  `ExceptT`.

Exit value. `Nothing`, inside the outer monad: `m (Maybe a)` is exactly "an effect
whose success is an Option".

Inside an effect. This is the webgl case. `Effect<{}, never, Option<Shader>>` has the
shape of `MaybeT` over `Effect`. A `do` block in `MaybeT` runs effects with `lift` and
exits with `Nothing` on the first absent value.

Costs stated by the source. None stated on the module page. The cost visible in the
types is that a program must wrap (`MaybeT`, `hoistMaybe`, `lift`) and unwrap
(`runMaybeT`) at the boundary; this is a reading of the signatures, not a statement of
the Haskell community.

Sketch.

```quill
createShaderProgram = (gl, vs, fs) -> runMaybeT(do {
  vertex   <- MaybeT(compileShader(gl, vertexShaderType(gl), vs)),
  fragment <- MaybeT(compileShader(gl, fragmentShaderType(gl), fs)),
  program  <- MaybeT(sync(() -> createProgram(gl))),
  lift(sync(() -> attachShader(gl, program, vertex))),
  ...
  angle    <- hoistMaybe(getUniformLocation(gl, program, "angle")),
  pure(Shader { program, angle })
})
```

### F#: computation expressions

Sources: [Computation Expressions, Microsoft Learn](https://learn.microsoft.com/en-us/dotnet/fsharp/language-reference/computation-expressions);
[Computation expressions: wrapping up, F# for fun and profit](https://fsharpforfunandprofit.com/posts/computation-expressions-builder-part3/)
(the community source for the cost below).

Forms. `builder-expr { cexpr }` with `let! pattern = expr in cexpr`, which translates to
`builder.Bind(expr, fun pattern -> {{ cexpr }})`; `return expr` to `builder.Return(expr)`;
`match! expr with ...`, sugar for `let!` then a match. The Microsoft page lists `Bind`,
`Return`, `ReturnFrom`, `Zero`, `Combine`, `Delay`, `TryWith` and the others. It
describes a computation expression as a way to express "monads, monoids, monad
transformers, and applicative functors", "not tied to a single abstraction". The page
has no early-exit construct: `return` is `builder.Return`, a wrapper, not a jump.

Exit value. Chosen by the builder's `Bind`. A builder for option-valued steps writes
`Bind(None, f) = None` and `Bind(Some x, f) = f x`; the short-circuit lives in `Bind`.

Inside an effect. A builder for an effect carrying an option (`async` of `option`) is a
new builder whose `Bind` does both jobs; the page lists no such builder.

Costs stated by the source. F# for fun and profit: "`return` and `yield` do _not_
generate an early return from a computation expression"; the rest of the expression
still evaluates unless the builder's `Combine` and `Delay` stop it. Short-circuiting is
the builder's job, not the syntax's.

Sketch.

```quill
createShaderProgram = (gl, vs, fs) -> maybeEffect {
  let! vertex   = compileShader(gl, vertexShaderType(gl), vs)
  let! fragment = compileShader(gl, fragmentShaderType(gl), fs)
  let! program  = sync(() -> createProgram(gl))
  ...
  return Shader { program, angle }
}
```

### Zig: `orelse return`, `try`

Source: [Zig 0.14.0 language reference](https://ziglang.org/documentation/0.14.0/#orelse).

Forms.

- `a orelse b`: if `a` is `null`, the result is `b`; otherwise the unwrapped value. The
  operator table says "`b` may be a value of type `noreturn`". The reference's examples
  include `const ptr = malloc(1234) orelse return null;` and
  `const tmp_buf = allocateTmpBuffer() orelse return error.OutOfMemory;`.
- `a catch |err| b`, and `try`, which "returns from the current function with the same
  error" on failure. The page introduces `try` as the shortcut for `catch |err| return err`
  without using the word "shorthand" for that exact expression.

Exit value. Written after `orelse return` by the programmer, so `orelse return null` and
`orelse return error.X` are both legal. `try` fixes it as the same error.

Inside an effect. Zig has no effect type. The page does not cover the case.

Costs stated by the source. None stated in the parts read. The page is 487157
characters; characters 400000 onward were not read.

Sketch.

```quill
createShaderProgram = (gl, vs, fs) -> do {
  vertexOption <- compileShader(gl, vertexShaderType(gl), vs),
  vertex <- vertexOption orelse return ok(None),
  ...
}
```

### Effect-TS 4: `Effect.gen` with `yield*` on an Option; `fromNullishOr`

Sources (pinned to commit `3a1128c`, the `main` tip at the time of reading):
[`migration/yieldable.md`](https://github.com/Effect-TS/effect-smol/blob/3a1128c7684e04d34d9f541f77adaac38a513056/migration/yieldable.md);
[`Effect.ts`](https://github.com/Effect-TS/effect-smol/blob/3a1128c7684e04d34d9f541f77adaac38a513056/packages/effect/src/Effect.ts)
(`fromOption` at line 1818, `fromNullishOr` at 1886, `catchNoSuchElement` at 3402);
[`Option.ts`](https://github.com/Effect-TS/effect-smol/blob/3a1128c7684e04d34d9f541f77adaac38a513056/packages/effect/src/Option.ts).

Forms.

- `yield*` on an `Option` inside `Effect.gen`. `yieldable.md`: "`Option` — yields the
  value or fails with `NoSuchElementError`", and its example says
  `const value = yield* Option.some(42)` has type `Effect<number, NoSuchElementError>`.
  `Option` is `Yieldable`, no longer a subtype of `Effect`; `.asEffect()` converts it.
- `Effect.fromOption(option, onNone?)`: "`Option.none` becomes a failed effect. By
  default the failure is a `NoSuchElementError`, but you can provide an `onNone`
  callback to customize the error value."
- `Effect.fromNullishOr(value)`: `Effect<NonNullable<A>, NoSuchElementError>`. The name in
  version 4 is `fromNullishOr`; `fromNullable` was not found in `Effect.ts`.
- `Effect.catchNoSuchElement`: `Effect<A, E, R> -> Effect<Option<A>, Exclude<E, NoSuchElementError>, R>`.
  "Success values become `Option.some`, `NoSuchElementError` becomes" `Option.none`.

Exit value. A failure in the error channel `E`, not a `None` in the success channel. To
return to an Option-valued success, the generator's whole effect is piped through
`catchNoSuchElement`.

Inside an effect. In the webgl case, `const v = yield* compileShader(...)` gives an
`Option<ShaderHandle>`, and `yield* v` then fails with `NoSuchElementError` when absent.
The whole body then ends with `Effect.catchNoSuchElement` to produce `Option<Shader>`.
Reading of the source: `catchNoSuchElement` catches every `NoSuchElementError` the body
raises, from any source. `Effect.currentSpan` also fails with `NoSuchElementError`
(`Effect.ts` line 8066), so one handler cannot tell an absent shader from an absent
span. Quill's error rows face the same question when two raise sites share a tag
([design.md#e-scoped-labels](../design.md#e-scoped-labels): "one handler arm handles every raise site of the
tag").

Costs stated by the source. `yieldable.md` states the cost of the v3 design that v4
replaced: Option and similar types "were Effects", so they "could be silently passed to
Effect combinators when you intended to pass the value itself". It names a "class of
subtle bugs". The v4 design keeps `yield*` and drops assignability.

Sketch.

```quill
createShaderProgram = (gl, vs, fs) -> catchNoSuchElement(gen {
  vertex   <- yield compileShader(gl, vertexShaderType(gl), vs),   -- Option; yield* fails when None
  vertex2  <- yield vertex,
  ...
  angle    <- yield getUniformLocation(gl, program, "angle"),
  return Shader { program, angle }
})
-- absence is an error in E inside the block; catchNoSuchElement turns it back into None.
```

### Koka and Effekt: effect handlers that do not resume

Sources: [Effekt, Effect handlers](https://effekt-lang.org/docs/concepts/effect-handlers);
[Koka book](https://koka-lang.github.io/koka/doc/book.html).

Effekt. The page says a handler can abort by not resuming: "Exceptions transfer the
control-flow from the caller (e.g. `do fileNotFound(f)`) to the handler." In its example,
the `fileNotFound` handler prints an error and does not call `resume`, so execution
leaves `trySomeFile` at `do fileNotFound(f)` and the code after it is skipped. For its
search example the page says "we give up with the empty list as the result", without
resuming.

Koka. The book page is 834564 characters. The fetch tool returned text only for the first
part, and none of the sections on exceptions or handlers that do not resume (3.4.x) were
readable. Koka is not covered here.

Exit value. The handler's result, chosen where the handler is installed, not where the
step is written.

Inside an effect. The exit is itself an effect operation (`do absent()`), so it composes
with other effects through the effect system's own rows. An Option inside an effect is
not needed: the operation replaces it.

Costs stated by the source. None stated on the Effekt page read.

Sketch.

```quill
-- effect Absent { absent : () -> never }, handled at the call site:
createShaderProgram = (gl, vs, fs) -> handle Absent { absent() -> ok(None) } in do {
  vertex   <- orAbsent(compileShader(gl, vertexShaderType(gl), vs)),   -- raises absent() on None
  ...
  ok(Some { value: Shader { program, angle } })
}
```

## Part 3. What Quill already has

Sources in this repository: [grammar.md section 6](../grammar.md) (blocks, `do`),
[design.md#monad-blocks](../design.md#monad-blocks), design.md "Local bindings use let and
in", [design.md#catch-all-binder](../design.md#catch-all-binder), design.md "Composing E
merges a label", [design.md#exhaustiveness](../design.md#exhaustiveness),
[design.md#narrowing](../design.md#narrowing); the open task "do desugars through any
Monad" (ts-15b931).

- **`do` and `<-`.** A `do` block is comma-separated steps. A step is `name <- expr` or a
  bare Monad value, and the block ends in a final Monad value. The grammar states "There
  is no `return`: nothing else in the language returns explicitly, and a second way to
  end a block would be a second thing to check." Every `do` step must be a Monad value
  (S10). One block holds one kind: a step of another kind is refused with a message such
  as `a block cannot sequence Option<int> and Effect<…>` (design.md#monad-blocks).
- **Semicolon blocks and `let ... in`.** `let` binds a pure value (S10a). `let a = e in
  body` is a monomorphic local binding. Neither runs an effect or exits.
- **`do` over any Monad.** Per the task log, generic Monad sequencing through `flatMap` and
  `of` is implemented for semicolon blocks and covers Option, Result and Effect in a
  runtime test; ts-15b931 stays open for the legacy `do` integration and parent scope.
  design.md says the prelude supplies Monad for Option, Result and Effect, so "the first
  `None` or `Err` ends the block" for a block over an Option or a Result. That gives
  early exit for a plain Option today. It does not cover the webgl case, which is an
  Effect whose success is an Option: the block's kind is Effect, and the Option is a
  value the step returned.
- **Typed error rows and Effect match.** `err(e)` fails with a tagged error; E rows
  compose by merging labels, so two raise sites of one tag leave one member; a handler
  removes one occurrence, so a handler that re-raises its tag type-checks. An unguarded
  constructor arm of an Effect match handles a whole tag, and a binder arm holds the
  residual row (`rest -> err(rest)`); nested field tests and guards are invalid on an
  Effect match (design.md#exhaustiveness).
- **Facts and narrowing.** A `match` arm knows its pattern's fact and guard; a wildcard
  or variable arm knows `scrutinee != literal` for the unguarded literal arms above it
  (design.md#narrowing). `if ok` brings implied facts into the then-branch.
- **Tuples.** Tuple patterns of two or three elements match several pure values at once
  (design.md "Tuples hold two or three values by position"). They do not help when an
  effect runs between the values, as in webgl.
- **`Option` namespace.** `getOrElse`, `map` and `andThen` exist (design.md, the prelude
  section), so a pure Option chain can already be written with `andThen`.

### Candidate Quill forms

Each candidate is a form from Part 2, stated neutrally with what it needs from the
checker. "Refutability" means the checker knows the bind pattern can fail and knows the
set of values that fail it. "Facts" means what the checker may assume after the exit
or in the continuation. "E row" means how the error rows compose. None is ranked.

| # | Candidate (from) | Exit value | What exists | Pattern refutability | Facts | E row and R |
| --- | --- | --- | --- | --- | --- | --- |
| A | Refutable bind with an else exit: `Some { value: x } <- step else ok(None)` (let-else, `guard let`) | The else expression, written by the programmer | Constructor patterns, Maranget usefulness, join of branch types | The pattern must be refutable and its complement known; an irrefutable pattern is a diagnostic or a no-op | In the continuation: the scrutinee matches the pattern (existing arm fact). In the else branch: the scrutinee does not match, as in a wildcard arm | The step's E composes into the block; the else expression's E composes by `composeRows`; the block's result type is the join of the else value and the final value |
| B | Postfix `?` on a step result inside an Effect block (Rust `?`, Roc `?`) | Fixed by the operand: None gives `ok(None)`, Err gives `err(e)` | `Monad` for Option, Result, Effect; `ok`, `err` | The operand's type picks the case; no user pattern | Continuation knows `Some`; no else-branch facts to state | Needs a rule that turns a residual (`None`) into the block's own result type (`ok(None)`), as Rust's `FromResidual` does; the block's success type must be an Option for the exit to type; an Err operand would add its tag to E |
| C | `do` over a composed monad, an Option-in-Effect type (Haskell `MaybeT`, F# builder, OCaml `let*` for the composition) | `ok(None)` by the composed type's `flatMap` | The Monad protocol; ts-15b931 for open E and R | None beyond the Monad's own; patterns are the type's | None; the constructor wrapper hides the match | Needs a declared type constructor for the composed monad, an instance with E and R kept open, lifting of Effect and Option steps into it (design.md#monad-blocks refuses a step of another kind), and a wrap and unwrap at the boundary |
| D | An expression-level exit: `x orelse <never-typed expr>` (Kotlin `?: return`, Zig `orelse return`) | The right-hand expression, written by the programmer | Nothing for `never`-typed exits; the grammar has no `return` | The scrutinee must be an Option (or any type with a known absent case) | In the continuation: not-absent | Needs a never type and an exit expression that ends the enclosing block, which the grammar excludes today; the exit's type and E must join the block's |
| E | Callback sugar: `use x <- f(args)` (Gleam) | Chosen by `f`, which may not call the callback | Lambdas, calls, `Option.andThen` | None: the callee decides | None | No new checker feature: the rest of the block is a lambda body, an ordinary call; E and R compose through the call's own type. Needs trailing-lambda sugar and a written `someThen` for Effect-of-Option |
| F | Absence as a typed error: `fromOption(opt, Absent)` plus a handler at the boundary (Effect 4 `yield*` Option and `catchNoSuchElement`, Roc `Try`) | `err(Absent {})`, handled to `ok(None)` by an Effect match arm | Typed E rows, Effect match, `err` | None: the handler arm is a whole-tag arm | After the handler: the tag is removed from E | A new tag in E inside the block, removed by a handler. One handler arm handles every raise site of that tag, so two sources of the same tag cannot be told apart (design.md "Composing E merges a label"); the handled success joins with the handler's, so the block must wrap the success in `Some` |
| G | An effect operation that aborts: `absent()` handled without resume (Effekt, Koka) | The handler's result | Services and capabilities in R; no handlers with abort | None | None | Needs effect operations with a handler that does not resume. Quill has services in R and typed errors; design.md records no handler construct of this kind. Checked only by a search of design.md for "effect handler" and "resume" |
| H | No new form: today's nesting, or `Option.andThen` chains where no effect intervenes | Per arm | Everything | Existing | Existing | None |

Open facts for the coordinator, found while writing this file and not decided here:

- The grammar says nothing else in the language returns explicitly, so candidate D
  adds the thing that sentence forbids, and candidates A and B add an exit that is
  not a `return` but is also a second way to end a block. Whether either contradicts
  grammar.md section 6 is the coordinator's call. No rule was changed by this file.
- The corpus has one program (webgl) that shows the pattern at scale
  (Part 1). AGENTS.md "A feature needs a program that uses it" applies to any
  candidate: webgl is the program, and the measurement above is its baseline.
- Candidates A, B and D need the exit value to equal the block's result type. In webgl
  every exit is `ok(None)` and the block's result is `Effect<{}, never, Option<Shader>>`.
  A candidate that exits with a value of another type (an `err`) also adds to E.

## Sources not fetched or not read in full

- Koka book: only the first 300000 characters were returned to the fetch tool and none
  held the exception or handler sections; the Koka claim is "not covered".
- Zig reference: characters 400000 to the end (487157) were not read.
- Swift: the rendered docs page returned no text; the Markdown source on GitHub was read
  instead.
- Roc: the tutorial only. Roc's `try` was not found in it.
- Haskell: the Report's translation was read; the `Maybe` instance of `Monad` and
  `MonadFail` were not fetched. Monad transformers beyond `MaybeT` were not read.
- Gleam, OCaml, Kotlin, Rust, F#, Effect 4: read as cited. For Swift, Kotlin, OCaml,
  Zig, Roc, Haskell and Effekt, no stated cost was found in the page read.
