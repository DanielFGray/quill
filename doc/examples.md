# Worked examples

These files show the source forms and the types the checker infers. Each one is
in `testdata/`, and the test suite compiles it. Examples g and h must be rejected.
The source blocks below are byte-identical to their files.

Production numbers refer to [the grammar](grammar.md). Value annotations are
optional checks ([rows are inferred](design.md#rows-are-inferred)). A service
declaration states a label and its surface; what the host passes is derived from
main's R, not written in the declaration. There is no Context type constructor: a
layer of services is an Effect, a layer of a module is a [Layer](design.md#layer-type),
and the services an effect needs are [a record](design.md#r-is-a-record).

## a. Pure values and calls

`testdata/a-pure-value-and-call.quill`

```quill
-- (a) a pure value and a call.
-- Accepted fragment. Annotations check inferred types; they are optional.
-- No main, so this file is a fragment, and no boundary check applies.

add : (int, int) -> int
add = (x, y) -> x + y

greeting : string
greeting = "quill"

shout : string -> string
shout = s -> s ++ "!"

shouted : string
shouted = shout(greeting)

total : int
total = add(1, 2)
```

`add` infers `(int, int) -> int`, and `shout` infers `string -> string`.
`shouted` is a string, and `total` is the integer 3. Each standalone signature
checks one binding through P17a.

A function type and a lambda use the same parameter list (P22, P22a, P31).
Parameter names in a type are optional. A written name is passed to the checker
so a missing argument is reported by name (P22a), and the names do not change the
type's identity. A call supplies every parameter in that list (P41), so
`add(1, 2)` supplies both arguments in one call. `f (x)` and `f(x)` are
the same call, and `f()` supplies one unit argument. A function that returns
another function uses right-associative arrows, `int -> int -> int`; its first
call returns a function, as in `make(2)(3)`.

## b. Successful sequencing

`testdata/b-do-block.quill`

```quill
-- (b) a do block sequencing three effects.
-- Accepted fragment. All three steps are total; compare j-do-failure.quill.
-- The value of the block is the value of its last step.

service io : { getName: unit -> string }
service count : { countChars: string -> int }
service render : { describe: (string, int) -> string }

title = do {
  name <- io.getName(()),
  n <- count.countChars(name),
  render.describe(name, n)
}
```

`title` infers `Effect<{ count: { countChars: (string -> int) }, io: { getName: (unit -> string) }, render: { describe: ((string, int) -> string) } }, never, string>`.
Each step contributes its requirement; none contributes a typed error.
The final step supplies the result, with no `return` or unwrapping operation.

`io.getName(())` contains a P7 unit literal inside P41 arguments. The shorter
`io.getName()` is the same call, but its empty argument list is P41, not a P7
literal. This distinction matters when checking production coverage.

## c. Service calls with annotations

`testdata/c-service-call.quill`

```quill
-- (c) a service declaration, a call to it, and a row written closed and open.
-- Accepted fragment. Compare c-service-call-inferred.quill without annotations.

service file : { readFile: string -> bytes }
service stat : { sizeOf: bytes -> int }

size : Effect<{ file: { readFile: string -> bytes }, stat: { sizeOf: bytes -> int } }, never, int>
size = do {
  raw <- file.readFile("in.txt"),
  stat.sizeOf(raw)
}

measure : string -> Effect<{ file: { readFile: string -> bytes }, stat: { sizeOf: bytes -> int } | r }, never, int>
measure = path -> do {
  raw <- file.readFile(path),
  stat.sizeOf(raw)
}
```

`size` infers an integer result, no typed errors, and the `file` and `stat`
requirements. `measure` infers a string parameter and the same Effect result.
The closed annotation checks that row. In the open annotation, unification binds
`r` to `never`; the body does not require an additional capability. This example
shows row syntax, not a proof of subtyping or generalization.

The tail's implicit lacks-set contains `file` and `stat` under design.md#r-lacks-set. Neither the
source nor the signature writes that set. The nested label `readFile` identifies
the method inside the `file` service requirement.

## c inferred. The same calls without value annotations

`testdata/c-service-call-inferred.quill`

```quill
-- (c inferred) the same service calls without value annotations.
-- Accepted fragment. design.md#rows-are-inferred infers A, E and R, so both handwritten Effect rows vanish.
-- The service declarations remain: they are the labels and the shapes.

service file : { readFile: string -> bytes }
service stat : { sizeOf: bytes -> int }

size = do {
  raw <- file.readFile("in.txt"),
  stat.sizeOf(raw)
}

measure = path -> do {
  raw <- file.readFile(path),
  stat.sizeOf(raw)
}
```

The declarations and bodies are unchanged. Only the two value signatures are
absent. `size` still infers `Effect<{ file: { readFile: (string -> bytes) }, stat: { sizeOf: (bytes -> int) } }, never, int>`. `measure` infers a string parameter followed by
that same closed Effect type.

This pair supports design.md#rows-are-inferred's promise at the source level: ordinary composition writes
no Effect parameters. Service declarations still write rows because a declaration
states a label's surface, and inference cannot produce a surface from nothing: the
host contract's methods come from the declaration, so removing it would remove
them rather than infer them.
The pair does not prove that an eventual checker implements inference correctly.

Excluding comments and blank lines, the annotated file is 441 bytes and the
inferred file is 242 bytes. Removing the two signatures reduces the source by
45 percent without changing either body.

## d. Exhaustive ADT matching

`testdata/d-adt-match.quill`

```quill
-- (d) an ADT with three constructors, built and matched exhaustively.
-- Accepted fragment. pi is named so the area formula states its meaning.

type Shape =
  | Circle { radius: float }
  | Square { side: float }
  | Rect { width: float, height: float }

area : Shape -> float
area = shape ->
  match shape {
    Circle { radius: r } -> pi * r * r,
    Square { side: s } -> s * s,
    Rect { width: w, height: h } -> w * h
  }

total : float
total = area(Rect { width: 2.0, height: 3.0 })

pi = 3.141592653589793
```

`area` infers `Shape -> float`. All arms produce floats and cover every
constructor. `total` is 6.0. The named `pi` separates the constant's value from
the circle formula.

Declared fields use P18/P19 and contain types. Construction uses P42/P19a and
contains expressions. Pattern fields use P49/P50 and bind names. The braces look
alike, but these positions do not share a member production.

## e. Partial typed-error handling

`testdata/e-error-row-partial.quill`

```quill
-- (e) an error row with two tags. One tag is handled; the other stays in the row.
-- Accepted fragment. No main, so the remaining tag is not a boundary error.

error ParseError { message: string, line: int }
error NoSuchFile { path: string }

service file : { readFile: string -> string }

load : string -> Effect<{ file: { readFile: string -> string } }, (ParseError | NoSuchFile), string>
load = path -> match path == "missing" {
  true -> err(NoSuchFile { path: path }),
  false -> match path == "" {
    true -> err(ParseError { message: "empty path", line: 0 }),
    false -> file.readFile(path)
  }
}

partial = match load("in.txt") {
  ParseError { message: m } -> ok(m)
}
```

`load` can succeed with a string or fail with either declared tag. Its signature
makes P26's union syntax visible and checks the inferred type. The service
returns text. It does not manufacture a typed failure merely by returning an
error-shaped value; `err` introduces the typed-error channel.

`partial` infers `Effect<{ file: { readFile: (string -> string) } }, NoSuchFile, string>`.
The success path and the recovery arm both produce strings. Handling `ParseError`
removes that tag; `NoSuchFile` remains under S2. Ignoring `line` is allowed by S6.
There is no `main`, so S4 does not reject this fragment.

## f. A program that handles every typed error

`testdata/f-finalized.quill`

```quill
-- (f) a program that finalizes. main handles every typed error it can meet.
-- Accepted by design.md#checked-error-boundary/design.md#main-error-row-empty: declaring main requires an inferred empty error row.

error ParseError { message: string, line: int }
error NoSuchFile { path: string }

type Text =
  | Line { number: int, text: string }

service file : { readFile: string -> string }
service out : { printLine: string -> unit }

parse = text -> match text == "" {
  true -> err(ParseError { message: "empty input", line: 1 }),
  false -> match text == "missing" {
    true -> err(NoSuchFile { path: "in.txt" }),
    false -> ok(Line { number: 1, text: text })
  }
}

main = do {
  raw <- file.readFile("in.txt"),
  line <- match parse(raw) {
    ParseError { message: m } -> ok(Line { number: 0, text: m }),
    NoSuchFile { path: p } -> ok(Line { number: 0, text: p })
  },
  out.printLine(line.text)
}
```

`parse` infers `string -> Effect<never, NoSuchFile | ParseError, Text>` from
its success and failure branches. No annotation adds imaginary failure tags.
The service returns a string, matching `parse`'s input.

`main` infers `Effect<{ file: { readFile: (string -> string) }, out: { printLine: (string -> unit) } }, never, unit>`. The two recovery arms produce `Text` and
name both tags. design.md#checked-error-boundary/design.md#main-error-row-empty makes S4 a static obligation of P17b `MainDecl`, not an
annotation on a value. The inferred empty error row satisfies it. The host still
supplies the requirements. Field access is permitted because `Text` has one
constructor, as S8 requires.

## g. Rejected at the program boundary

`testdata/g-rejected.quill`

```quill
-- (g) REJECTED. main leaves a typed error unhandled.
-- design.md#checked-error-boundary/design.md#main-error-row-empty checks main's inferred error row. Compare f's match naming both tags.

error ParseError { message: string, line: int }
error NoSuchFile { path: string }

type Text =
  | Line { number: int, text: string }

service file : { readFile: string -> string }
service out : { printLine: string -> unit }

parse = text -> match text == "" {
  true -> err(ParseError { message: "empty input", line: 1 }),
  false -> match text == "missing" {
    true -> err(NoSuchFile { path: "in.txt" }),
    false -> ok(Line { number: 1, text: text })
  }
}

main = do {
  raw <- file.readFile("in.txt"),
  line <- parse(raw),
  out.printLine(line.text)
}
```

`main` infers `Effect<{ file: { readFile: (string -> string) }, out: { printLine: (string -> unit) } }, NoSuchFile | ParseError, unit>`.
That non-empty error row violates S4. The file is rejected before execution,
even when a particular host result might select `parse`'s successful branch.

The pair's common declarations are identical. The difference in executable
source is f's match naming both error tags. Neither file hand-writes an Effect
row or an entry-point annotation. Removing `main` would make a fragment, not
an alternative way to finalize this program.

## h. Rejected for an incomplete value match

`testdata/h-non-exhaustive-match.quill`

```quill
-- (h) REJECTED. The match does not cover every constructor of Shape.
-- Compare testdata/d-adt-match.quill, whose match also covers Rect.

type Shape =
  | Circle { radius: float }
  | Square { side: float }
  | Rect { width: float, height: float }

area : Shape -> float
area = shape ->
  match shape {
    Circle { radius: r } -> pi * r * r,
    Square { side: s } -> s * s
  }

pi = 3.141592653589793
```

Both arms return floats, but `Rect` has no arm. S1 rejects the match. P46/P48
provide no wildcard or default case that could hide the omitted constructor.
The definition of `pi` agrees with d; the rejection does not depend on a missing
constant or a mistyped expression.

## i. Operators and precedence

`testdata/i-operators.quill`

```quill
-- (i) every operator in the grammar, and the type it infers.
-- Accepted fragment. The annotations check the operator results.

pi = 3.141592653589793

sum : int
sum = 1 + 2

diff : int
diff = sum - 4

area : float
area = pi * 2.0 * 2.0

ratio : float
ratio = pi / 2.0

neg : int
neg = -5

offset : int
offset = -(sum - 4)

eq : bool
eq = sum == 3

ne : bool
ne = sum != 4

lt : bool
lt = sum < 10

le : bool
le = sum <= 3

gt : bool
gt = sum > 0

ge : bool
ge = sum >= 3

name : string
name = "quill\n" ++ "lang"

verdict : string
verdict = match gt {
  true -> "positive",
  false -> "not positive"
}
```

`sum` is 3, `diff` is -1, `neg` is -5, and `offset` is 1. `area` and `ratio`
are floats. All six comparisons produce booleans. `name` and `verdict` are
strings. `/` accepts floats, not integers.

The parentheses in `-(sum - 4)` are P45 expression parentheses. The parentheses
in e's error union are P26, not P45. Boolean branches use P48's literal pattern
names, with no separate conditional construct.

## j. A failed step prevents later output

`testdata/j-do-failure.quill`

```quill
-- (j) a typed failure stops sequencing and reaches the handler outside the block.
-- Accepted program. Output is "before", then "stopped: middle step", never "after".
-- A defect is not a typed error and this match cannot catch it (design.md#no-catch-for-defects).
-- P51 has no defect-producing builtin, so a defect contrast cannot be written here.

main = match work {
  Stop { message: m } -> out.printLine("stopped: " ++ m)
}

work = do {
  out.printLine("before"),
  err(Stop { message: "middle step" }),
  out.printLine("after")
}

error Stop { message: string }

service out : { printLine: string -> unit }
```

`work` infers `Effect<{ out: { printLine: (string -> unit) } }, Stop, unit>`.
The failure bypasses its remaining continuation, so the final `printLine` is
not evaluated. The handler is outside the block and receives the `Stop` value,
including its message. It removes the only tag, leaving
`main : Effect<{ out: { printLine: (string -> unit) } }, never, unit>`.

The output trace specified by these operations is:

1. `before`
2. `stopped: middle step`

The distinct `after` operation makes non-execution observable when an eventual
runner executes the file. This is a semantic derivation, not an execution result.
P51 has no defect-producing builtin, and design.md#no-catch-for-defects prohibits defect-catching
combinators. No new syntax or host behavior is invented to simulate a defect.

## Production coverage

The table contains one search-derived witness for every production. It is not a
list of every file that contains each form. The IDs a through j refer to the
sections above; ci is c inferred. Each witness gives a source line from a search
of `testdata/*.quill`. Comments were excluded except for P1. Composite witnesses
were then derived through their enclosing productions, as described below.

| Production | Form | Witness |
|---|---|---|
| P1 | Comment | a:1, `--` |
| P2 | UpperName | d:4, `Shape` |
| P3 | LowerName | a:5, `add` |
| P4 | IntLit | a:18, `1` in `add(1, 2)` |
| P5 | FloatLit | d:18, `2.0` |
| P6 | StringLit | c:9, `"in.txt"` |
| P7 | UnitLit | b:10, `()` inside `io.getName(())` |
| P8 | Punct | c:7, brackets in `Effect<...>` |
| P9 | Op | i:7, `+` |
| P10 | Escape | i:43, `\n` |
| P11 | File | a:6, value declaration |
| P12 | Decl | b:5, service declaration |
| P13 | ServiceDecl | c:4, `service file` |
| P14 | TypeDecl | d:4, `type Shape` |
| P15 | Constructor | d:5, `Circle` declaration |
| P16 | ErrorDecl | e:4, `error ParseError` |
| P17 | ValueDecl | ci:8, `size = do` |
| P17a | TypeSig | c:7, `size : Effect<...>` |
| P17b | MainDecl | f:21, `main = do` |
| P18 | BracedFields | d:5, declared `radius: float` |
| P19 | Field | d:7, declared `width: float` |
| P19a | PayloadField | d:18, constructed `width: 2.0` |
| P20 | Type | a:5, `(int, int) -> int` |
| P21 | LabelType | c:4, `file: { readFile: string -> bytes }` |
| P22 | ArrowType | a:5, `(int, int) -> int` |
| P22a | Param | a:6, `(x, y) ->` |
| P23 | SimpleType | a:8, `string` |
| P24 | AppType | c:7, `Effect<...>` |
| P25 | BracedType | c:4, `{ file: ... }` |
| P26 | UnionType | e:9, `(ParseError \| NoSuchFile)` |
| P27 | VarName | c:13, open-row tail `r` |
| P28 | TypeName | d:9, `Shape` in a signature |
| P29 | ReservedType | a:8, `string` in a signature |
| P30 | Expr | ci:8, `do` expression |
| P31 | Lambda | a:6, `(x, y) -> x + y` |
| P33 | Match | e:18, `match load(...)` |
| P34 | Arm | e:19, `ParseError ... -> ok(m)` |
| P35 | DoBlock | j:10, `work = do` |
| P36 | Step | c:9, `raw <- file.readFile(...)` |
| P37 | OpExpr | i:7, `1 + 2` |
| P38 | Unary | i:19, `-5` |
| P39 | Postfix | a:18, `add(1, 2)` |
| P40 | Suffix | f:27, call and field access |
| P41 | Args | a:18, `(1, 2)` |
| P42 | BracedPayload | d:18, `Rect { width: 2.0, height: 3.0 }` |
| P43 | FieldAccess | f:27, `.text` |
| P44 | Atom | a:9, `"quill"` |
| P45 | Paren | i:22, `(sum - 4)` |
| P46 | Pattern | d:12, `Circle { radius: r }` |
| P47 | CtorPattern | d:13, `Square { side: s }` |
| P48 | PatternName | i:47, `true` |
| P49 | BracedPattern | e:19, `{ message: m }` |
| P50 | FieldPattern | d:14, `width: w` |
| P51 | InitialEnv | j:12, `err` |

For example, `rg -n '^main =' testdata/*.quill` locates P17b declarations,
`rg -n '^size :' testdata/*.quill` locates the P17a signature, and
`rg -n 'width: 2\.0' testdata/*.quill` locates a P19a expression field.
The full 54-witness search output is retained in the task's verification log.
Finding a spelling alone is not a derivation; declaration, type, expression,
and pattern contexts must still agree with the productions.

## Reverse derivation and static checks

Every source construct belongs to the following production paths. The two
rejected files are syntactically derivable; rejection is a static-rule result.

| Files | Declarations and expression derivations |
|---|---|
| a | P11/P12 select P17a signatures and P17 bindings. Lambdas use P30/P31; calls use P37/P38/P39/P40/P41; strings, integers, and names use P44. Types use P20/P22/P22a. |
| b | P13 signatures use P20/P22/P25/P21. P17's body selects P35; binds and the final bare step use P36. `io.getName(())` derives a P7 atom inside P41. |
| c, ci | Service declarations use P13. c alone has P17a, whose Effect application is P24 and whose requirements are P25; the tail `r` is P27. Both bodies use P31/P35/P36/P41. |
| d, h | P14/P15 declare constructors through P18/P19. Signatures use P17a and P22. Matching uses P33/P34 with P46/P47/P48/P49/P50. Multiplication uses P37. d's construction uses P39/P40/P42/P19a; its floats use P44/P5. |
| e | Errors use P16/P18/P19. The signature uses P17a/P24/P26/P25. Lambdas and nested matches use P31/P33/P34. Boolean pattern names use P48. `err` and `ok` are P51 names called through P41. Error payloads use P42/P19a. |
| f, g | Errors, the ADT, services, lambdas, matches, and payloads use the same paths as d/e. P17b declares `main`. Its block uses P35/P36; `.text` uses P43. f's recovery is a P33 expression inside a step. |
| i | P17a/P17 generate signatures and bindings. P37 contains every binary operator. P38 generates unary minus; P45 generates the grouped subtraction. P6/P10 generate the escaped string. The boolean match uses P33/P34/P48. |
| j | P17b's body selects P33 and P17's body selects P35. Bare calls are P36 steps. The error uses P16/P18/P19; construction uses P42/P19a. The handler uses P49/P50 and concatenation uses P37. |

Type derivations terminate through P23's simple forms. In c, for example,
`readFile: string -> bytes` is P21 with a right Type selecting P22; its domain
and final result are P23/P28/P29. P20 keeps P22 reachable. Arrow chains select
P22 again on the right, so they associate to the right. A parenthesised parameter
list selects P22's Param form (P22a), and a simple type or a union in parentheses
selects P23/P26. Labels select P21 first and receive the whole right-hand Type.

design.md#main-is-reserved's entry point derives through P11/P12/P17b. An inline annotated entry point
uses P17b's optional P20 Type before its expression. `x = main` cannot derive:
P17 would require a P44 atom for the body, and the reserved `main` token is not
a permitted LowerName there. The exception applies only to P17b's literal head.

design.md#grammar-rules-found-by-derivation's payload derivations were checked before the amendment:

- `Rect { width: 2.0, height: 3.0 }` uses a P44 UpperName followed by
  P40/P42. Each P19a field selects P30/P37/P38/P39/P44/P5 for its float.
- `Line { number: 1, text: text }` follows the same path, selecting P4 for
  the integer and P3 for the expression name.
- `| Line { number: int, text: string }` remains a P15 constructor declaration
  with P18/P19 fields, whose types end through P23/P28/P29.
- `Point { origin: Point { x: 1, y: 2 } }` nests P19a's Expr, which selects
  P39 with a P44 UpperName and another P40/P42 suffix. Its inner fields use
  P19a and P44 integers. This is a syntax derivation; it assumes suitable
  constructor declarations for static checking.

Static review also checks the intended outcomes:

- g violates S4; h violates S1. The other files contain no unhandled program
  error, incomplete value match, duplicate declaration, or duplicate row label.
- e is deliberately partial under S2. Its remaining tag is not a boundary
  violation because it is a fragment. f and j remove all their program tags.
- Recovery arms preserve their scrutinee's success type: strings in e, `Text`
  in f, and unit in j. All do steps are Effects under S10.
- Service labels are unique per file, and each entry names its declared
  primitive under S9. Value annotations are checks, not required input to
  inference. Only Effect heads a written type application under S11.

The review corrected e's confusion between returned error values and typed
failures, and f/g's bytes-to-string mismatch. The earlier coverage table also
mistook an empty call argument list for a unit literal. These were incorrect
claims, not merely stale wording. No new defect builtin, catch-all handler,
Layer constructor, or Context constructor was introduced.

The [grammar](grammar.md) defines each production. The generated
[feature table](features.md) maps regression files to the rules they exercise.
