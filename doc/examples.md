# Worked examples

Each example is a file under `examples/`, and the source below is that file byte
for byte. The second half of each entry is what the checker infers, which is
where a grammar stops being a grammar and starts being a claim.

The grammar is `doc/grammar.md`. It is not a JavaScript subset, and the reserved
word list is in its section 1. Production numbers (`P`), static rules (`S`), and
derived forms (`F`) refer to that document. Names are placeholders and will move
(D13); the structure will not.

The coverage table at the end names the example that exercises every production,
and the last section says what the inference notes turned up.

---

## (a) A pure value and a curried call

`examples/a-pure-value-and-call.quill`

```
-- (a) a pure value and a curried call.
-- No main, so this file is a fragment, and no boundary check applies.

add : int -> int -> int
add = x -> y -> x + y

greeting : string
greeting = "quill"

shout : string -> string
shout = s -> s ++ "!"

shouted : string
shouted = shout(greeting)

total : int
total = add(1)(2)
```

**Inferred.** `add` is `int -> (int -> int)`, the annotation and the body agree.
`shout` is `string -> string`. `shouted : string`. `total : int = 3`.

`add(1)(2)` is two application steps of one function value (P39, P40, P41). The
type is read the same way the call is written: an arrow per application. Nothing
in the source says the call takes two arguments, and nothing needs to.

`greeting = "quill"` needs no type. `greeting : string` is a check that the
inferred `string` matches, not a request for it (D9).

## (b) A `do` block sequencing three effects

`examples/b-do-block.quill`

```
-- (b) a do block sequencing three effects.
-- The value of the block is the value of its last step.

foreign getName : unit -> { io: getName: unit -> string }
foreign countChars : string -> { count: countChars: string -> int }
foreign describe : string -> int -> { render: describe: string -> int -> string }

title = do {
  name <- getName(),
  n <- countChars(name),
  describe(name, n)
}
```

**Inferred.**

```
title : Effect[string, never,
                { count: countChars: string -> int,
                  io: getName: unit -> string,
                  render: describe: string -> int -> string }]
```

Three points the note has to make, because they are the whole value of the form:

- **The error row is `never`.** Each `foreign` states the row entry it introduces
  and nothing else, so no foreign can fail. A program that cannot fail is
  inferrable without writing `never`.
- **The requirements row is the union of the three steps' rows.** Each step
  contributes one entry with a different label, and the row is a set, so the
  union is three entries. Written sorted by label, as the printer writes a row.
- **The block's value is the last step's value.** `describe(name, n)` is a bare
  step, so the block is a `string`, not a `unit` and not an effect-of-an-effect.
  There is no `return` to add and nothing to unwrap (P35, P36, S10).

`getName()` is one call of one `unit` argument (P7, P41).

## (c) A `foreign` declaration, a call to it, and a row written two ways

`examples/c-foreign-call.quill`

```
-- (c) a foreign declaration, a call to it, and a row written closed and open.

foreign readFile : string -> { file: readFile: string -> bytes }
foreign sizeOf : bytes -> { stat: sizeOf: bytes -> int }

size : Effect[int, never, { file: readFile: string -> bytes, stat: sizeOf: bytes -> int }]
size = do {
  raw <- readFile("in.txt"),
  sizeOf(raw)
}

measure : string -> Effect[int, never, { file: readFile: string -> bytes, stat: sizeOf: bytes -> int | r }]
measure = path -> do {
  raw <- readFile(path),
  sizeOf(raw)
}
```

**Inferred.** Both bindings have the same body, so both infer the same closed
row, `file` plus `stat`. The difference is only in what is written down.

`size`'s annotation is a closed row and matches the body exactly. `measure`'s
annotation ends in `| r`, an open row. The body's row unifies with
`{file, stat | r}` by binding `r` to `never`, so the annotation is the more
general type and the body is the more specific one. That is sound because `R` is
contravariant: a function needing less can be used where more is available. It is
the first place honest variance (D3) is load bearing in real code rather than in
a paper.

The two rows are the only thing the user chooses between, and the difference is
one `|`. The tail `r` also carries a lacks-set (D17), the set of labels it must
not contain, and here that set is `{ file, stat }`: the labels to its left. The
user does not write it and the grammar has no syntax for it, because the parser is
already reading left to right and, under D16, the row it is reading *is* the type
(D17). So the open form costs one token and the constraint is free.

`readFile`'s row entry label is `file` and the field is `readFile` (P21 nested
inside P25). The row entry is the requirement; the field is the primitive inside
it. The runtime key is derived from both, so a declaration cannot name a
requirement it does not introduce (S9).

`{ io: Io, log: Log }`, `{ io: Io | r }` and `(ParseError | NoSuchFile)` are the
three row spellings; (c) uses the first two, (e) uses the third.

## (d) An ADT with three constructors, matched exhaustively

`examples/d-adt-match.quill`

```
-- (d) an ADT with three constructors, built and matched exhaustively.

type Shape =
  | Circle { radius: float }
  | Square { side: float }
  | Rect { width: float, height: float }

area : Shape -> float
area = shape ->
  match shape {
    Circle { radius: r } -> 3.14159 * r * r,
    Square { side: s } -> s * s,
    Rect { width: w, height: h } -> w * h
  }

total : float
total = area(Rect { width: 2.0, height: 3.0 })
```

**Inferred.** `area : Shape -> float`. Each arm's body is a `float`, so the match
is a `float`, and the three arms together are total, so the `match` type is
`float` with no default. `total : float = 6.0`.

`Rect { width: 2.0, height: 3.0 }` is construction: a name, then a braced
payload (P42). Field order does not matter, because the payload is a set of
labelled fields (P18) and not a tuple.

Three constructor declarations, three arms, no sentinel, no trailing default. The
check is S1 and it is one rule. Example (h) is this file with the `Rect` arm
deleted, and it does not compile.

## (e) An error row with two tags, one handled and one not

`examples/e-error-row-partial.quill`

```
-- (e) an error row with two tags. One tag is handled; the other stays in the row.

error ParseError { message: string, line: int }
error NoSuchFile { path: string }

foreign readFile : string -> { file: readFile: string -> (ParseError | NoSuchFile) }

load : string -> Effect[bytes, (ParseError | NoSuchFile), { file: readFile: string -> (ParseError | NoSuchFile) }]
load = path -> readFile(path)

partial = match load("in.txt") {
  ParseError { message: m } -> succeed(m)
}
```

**Inferred.**

```
partial : Effect[string, NoSuchFile,
                  { file: readFile: string -> (ParseError | NoSuchFile) }]
```

`load` has the error row `(ParseError | NoSuchFile)`, written by hand as a union
in parentheses (P26). The `match` is on an Effect, so its arms are Effects
(`succeed(m)` is one) and the result's error row is the union of the arms' error
rows (S2). One arm handles `ParseError`, so that tag leaves the row and
`NoSuchFile` stays in it.

`NoSuchFile` is not an error. It is the type. It is visible at `partial`, and it
has to be handled by whoever calls `partial`, or the file is a program and
`partial` is `main`. This is the per-tag handler, written as a `match` on an
Effect instead of a call with a mapped-type argument list that asserts the keys
you did not handle are `never` (Effect.ts:2843).

`ParseError { message: m }` binds one of two fields and ignores `line` (S6).
Exhaustiveness is per constructor, so ignoring a field cannot hide a case.

## (f) A program that finalizes

`examples/f-finalized.quill`

```
-- (f) a program that finalizes. main handles every typed error it can meet.

error ParseError { message: string, line: int }
error NoSuchFile { path: string }

type Text =
  | Line { number: int, text: string }

foreign readFile : string -> { file: readFile: string -> bytes }
foreign printLine : string -> { out: printLine: string -> unit }

parse : string -> Effect[Text, (ParseError | NoSuchFile), never]
parse = text -> succeed(Line { number: 1, text: text })

main = do {
  raw <- readFile("in.txt"),
  line <- match parse(raw) {
    ParseError { message: m } -> succeed(Line { number: 0, text: m }),
    NoSuchFile { path: p } -> succeed(Line { number: 0, text: p })
  },
  printLine(line.text)
}
```

**Inferred.**

```
main : Effect[unit, never,
               { file: readFile: string -> bytes,
                 out: printLine: string -> unit }]
```

The error row is empty, so the boundary check passes (S4). The requirements row
is not empty and that is fine: the host provides it, and the host is where a
program's capabilities come from.

Two places where the annotation is wider than the body, and both are variance
working for the program rather than against it:

- `parse`'s body is `succeed(...)`, so it infers `Effect[Text, never, never]`.
  The annotation widens the error row to two tags. That is sound because `E` is
  covariant: an effect that cannot fail can be used where one that might fail is
  expected.
- `parse`'s requirements row is `never` and stays `never`. `readFile` inside
  `main` brings its own requirement, and `main` is the one that needs it.

`line.text` is field access on a single-constructor ADT (S8). It would not type
on `Shape` from (d), which has three constructors and no single field to read.

## (g) REJECTED: `main` leaves a typed error unhandled

`examples/g-rejected.quill`

```
-- (g) REJECTED. main leaves a typed error unhandled.

error ParseError { message: string, line: int }
error NoSuchFile { path: string }

type Text =
  | Line { number: int, text: string }

foreign readFile : string -> { file: readFile: string -> bytes }
foreign printLine : string -> { out: printLine: string -> unit }

parse : string -> Effect[Text, (ParseError | NoSuchFile), never]
parse = text -> succeed(Line { number: 1, text: text })

main = do {
  raw <- readFile("in.txt"),
  line <- parse(raw),
  printLine(line.text)
}
```

**Inferred.**

```
main : Effect[unit, (ParseError | NoSuchFile),
               { file: readFile: string -> bytes,
                 out: printLine: string -> unit }]
```

**Rejected, and the reason is one line:** `main`'s error row is
`(ParseError | NoSuchFile)` and a program's error row must be empty (S4), so
this file does not compile.

It is worth being exact about why, because the tempting reading is "the program
crashes on bad input". It does not get that far. `parse` is annotated as an
effect that can fail, so the `do` step that calls it puts those two tags into
`main`'s error row, and there is no accepted form of this program until every tag
is handled. Adding a `match` step is the fix, and that is example (f). There is no
function that takes `Effect[A, E]` for an open `E` and returns a bare value, so
there is no other door. Effect v4 has that door at its boundary, and its promise
runner is `<A, E>(effect: Effect<A, E>) => Promise<A>` (Effect.ts:9030): `E` is
unconstrained at the exact point where it is about to be thrown away, and the
failure reappears as a rejected promise that no type mentioned.

Compare (f), which is this file with one `match` step added, and which compiles.

## (h) REJECTED: a `match` that is not exhaustive

`examples/h-non-exhaustive-match.quill`

```
-- (h) REJECTED. The match does not cover every constructor of Shape.
-- Compare examples/d-adt-match.quill, which is the same file with the Rect arm.

type Shape =
  | Circle { radius: float }
  | Square { side: float }
  | Rect { width: float, height: float }

area : Shape -> float
area = shape ->
  match shape {
    Circle { radius: r } -> 3.14159 * r * r,
    Square { side: s } -> s * s
  }
```

**Inferred.** The two arms agree on `float`, so the arms are fine. What is missing
is a case.

**Rejected, and the reason is one line:** `Rect` is a constructor of `Shape` and
no arm matches it, so the `match` is not total over its scrutinee and the file
does not compile (S1).

This is exhaustive by construction rather than by a trick, and the grammar is
where that shows. There is no wildcard pattern (P46) and no default name
(P48), so there is nothing a programmer can write to make an incomplete `match`
type check. Reconstructing this in a language that cannot do it is what the
exhaustiveness module in Effect v4 is: 2682 lines that rebuild coverage checking
from union narrowing with a `never` sentinel (Match.ts), plus a mapped type
asserting the unhandled keys are `never` in the tag-keyed form (Effect.ts:2843).
Here it is one production and one rule, checked in the checker the language
already has.

## (i) Every operator, and the type it infers

`examples/i-operators.quill`

```
-- (i) every operator in the grammar, and the type it infers.

pi : float
pi = 3.14159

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

**Inferred.** `pi : float`, `sum : int = 3`, `diff : int = -1`,
`area : float`, `ratio : float = 1.570795`, `neg : int = -5`,
`offset : int = 1`.

`eq`, `ne`, `lt`, `le`, `gt`, `ge` are all `bool`, and all take their left
operand from the tightest binding group, so `sum - 4` is grouped before `-` is
applied. `offset` is the precedence table's clearest test: `-(sum - 4)` needs
the parentheses because unary `-` binds tighter than binary `-`, and without them
it would parse as `-sum - 4`.

`/` is `float -> float -> float` and there is no integer division, so `pi / 2.0`
is a `float` and `sum / 2` does not compile. `++` is `string -> string -> string`,
and the `\n` is the only escape any example uses (P10).

`verdict` is the case that decides the whole control-flow question. `bool` is an
ADT with two nullary constructors, so a `match` on it is a `match` like any
other and the exhaustiveness rule applies unchanged (P48, S1). That is why the
grammar has no `if`, and why it has no `&&`, `||`, or `!`: a short-circuiting
operator over Effects is a control-flow construct, and this language has exactly
one. `verdict` is what `if gt then "positive" else "not positive"` would be,
with the two branches written as constructors instead.

---

## Production coverage

Every production in `doc/grammar.md`, and every example that exercises it. This
is the cross-check: every production is exercised by some example, and every
construct in an example comes from some production. The example lists were
derived by searching the `examples/*.quill` files for each production's
distinguishing form, not by reading the examples and guessing.

| production | form | exercised in |
|---|---|---|
| P1 | `Comment` | a b c d e f g h i |
| P2 | `UpperName` | d e f g h |
| P3 | `LowerName` | a b c d e f g h i |
| P4 | `IntLit` | a f g i |
| P5 | `FloatLit` | d h i |
| P6 | `StringLit` | a c e f g i |
| P7 | `UnitLit` | b |
| P8 | `Punct` | a b c d e f g h i |
| P9 | `Op` | a b c d e f g h i |
| P10 | `Escape` | i |
| P11 | `File` | a b c d e f g h i |
| P12 | `Decl` | a b c d e f g h i |
| P13 | `ForeignDecl` | b c e f g |
| P14 | `TypeDecl` | d f g h |
| P15 | `Constructor` | d f g h |
| P16 | `ErrorDecl` | e f g |
| P17 | `ValueDecl` | a b c d e f g h i |
| P18 | `BracedFields` | d e f g h |
| P19 | `Field` | d e f g h |
| P20 | `Type` | a b c d e f g h i |
| P21 | `LabelType` | b c e f g |
| P22 | `ArrowType` | a b c d e f g h |
| P23 | `SimpleType` | a b c d e f g h i |
| P24 | `AppType` | c e f g |
| P25 | `BracedType` | b c e f g |
| P26 | `UnionType` | e f g |
| P27 | `VarName` | c |
| P28 | `TypeName` | d e f g h |
| P29 | `ReservedType` | a b c d e f g h i |
| P30 | `Expr` | a b c d e f g h i |
| P31 | `Lambda` | a c d e f g h |
| P32 | `Param` | a c d e f g h |
| P33 | `Match` | d e f h i |
| P34 | `Arm` | d e f h i |
| P35 | `DoBlock` | b c f g |
| P36 | `Step` | b c f g |
| P37 | `OpExpr` | a d h i |
| P38 | `Unary` | i |
| P39 | `Postfix` | a b c d e f g h i |
| P40 | `Suffix` | a b c d e f g |
| P41 | `Args` | a b c d e f g |
| P42 | `BracedPayload` | d f g |
| P43 | `FieldAccess` | f g |
| P44 | `Atom` | a b c d e f g h i |
| P45 | `Paren` | i |
| P46 | `Pattern` | d e f h i |
| P47 | `CtorPattern` | d e f h i |
| P48 | `PatternName` | d e f h i |
| P49 | `BracedPattern` | d e f h |
| P50 | `FieldPattern` | d e f h |
| P51 | `InitialEnv` | e f g |

Three rows in that table are worth reading, because the obvious answer is the
wrong one.

- **P19 and P49 are not the same thing.** `radius: float` in a `type`
  declaration is P19, a declared field, and it is never read as a type. `radius: r`
  in a `match` arm is P50, a pattern that binds a name. Both spell `name: thing`
  and the two never occur in the same file, which is a happy accident of the
  examples, not something the grammar guarantees.
- **P18 and P25 are not the same thing either.** `{ radius: float }` in a
  declaration is P18 with P19 fields. `{ file: readFile: string -> bytes }` in a
  type is P25 with P21 labelled types. The braces look the same and the
  productions are different, which is the same point grammar section 2 makes
  about rows and records.
- **P45 is one example, not two.** The parentheses in `(ParseError | NoSuchFile)`
  belong to P26, not to P45, so (e) does not exercise `Paren`. The only
  `Paren` in the whole set is `-(sum - 4)` in (i).

Rules and derived forms, and the example that shows each biting:

| rule | what it forbids | example |
|---|---|---|
| S1 | a `match` on a value missing a constructor | h |
| S2 | a `match` on an Effect that handles no tag | e |
| S3 | a `match` on a record or a primitive | none needed; no example does it |
| S4 | a `main` with a non-empty error row | g |
| S5 | an arm that can never match | none needed; no example does it |
| S6 | nothing; it permits the field `line` to be ignored | e, f, g |
| S7 | a duplicate name | none needed; no example does it |
| S8 | field access on a multi-constructor ADT | f (`Text` has one, so it passes) |
| S9 | a `foreign` whose row entry names a different primitive | c (two declarations that pass) |
| S10 | a `do` step that is not an Effect | b, c, f, g |
| S11 | a type application headed by a user type name | c (`Effect` is the only head used) |
| S12 | a label twice in one row, union, or record | none needed; no example repeats a label |
| F1 | writing the uncurried form | a (`add(1)(2)` is the curried form) |

## What the inference notes turned up

Four things that only showed up once the examples were written down. Each is a
finding about the type system, not about the syntax.

**Inferring `never` is not a special case.** (b) infers an empty error row
without writing `never`, because a `foreign` introduces a requirement and
nothing else. That is a consequence of D5, not a feature added for it: the error
row is a union of failure tags, and a declaration with no failure tag in its type
has no tag to contribute.

**Variance is load bearing in ordinary code, not just in the thesis.** (c)'s open
row and (f)'s widened error row are both annotations that are more general than
their bodies. Both are sound only because `R` is contravariant and `E` is
covariant. If the representation marks them the other way round, these two
examples stop type checking, and they are the least contrived code in the set.

**`R` contravariance needs the host to be the provider.** (b), (c), (f) and (g)
all end with a non-empty requirements row, and S4 only constrains the error row.
The split is the point: a program declares what it needs and what it can fail
with, and those two are not the same question. A checker that treated them
alike would reject (f) for having a requirements row at all.

**The grammar's hardest requirement is the absence of syntax.** Exhaustiveness
(S1) holds because P46 has no wildcard and P48 has no default. The narrowing
behaviour of S2 holds because an Effect's error row is a set of declared names,
so "one tag" needs no syntax at all, while in a language where the error union is
written at each call site, partial handling needs a type-level assertion to be
expressible. Most of the weight of D7 and D8 sits in productions that are
missing on purpose, which is the part a grammar is worst at recording and the
part this document had to make explicit.

**D16 deletes syntax, and (a) is where it shows.** (a) writes three annotations
and the language has no syntax for an annotation as a separate thing: P20 is the
only type nonterminal, so a written type and a check are the same production. The
other half of D16 shows in what is *absent*: no example anywhere has a syntax for
"this type is not known yet", because an unwritten type is a variable in the tree
from the start. That is why there is no parameter annotation on P32, and why
`add = x -> y -> x + y` needs nothing to say what `x` and `y` are.

**D17 costs one token and buys a check.** (c) is the only example that writes a
row, and it writes one closed and one open. The open one differs by a single `|`,
and the tail's lacks-set — which the user never writes — is exactly the labels to
its left. D16 is what makes that free: the parser is reading the row left to
right and the row it is reading already *is* the type, so the constraint is
available at the moment the tail is read rather than in a pass that would have to
come back and re-derive it. S12, the ban on a repeated label, then costs no
syntax at all, because a row is a set and a parser reading left to right can
reject the second `io` with the labels to its left already in hand. It is worth
noticing that S12 is not an extra rule this grammar invented for tidiness. It is
the D17 mechanism showing through: a row variable bound to a row holding a label
it lacks is how a row ends up with two entries under one name, so every row system
with a typed error channel has to catch it somewhere.

**Three things the examples could not say, which a reader should know are open.**
None of these are holes I filled; each is a question this slice did not have the
answers to and did not invent an answer for.

- A service with several methods under one row label is not expressible. The
  entry's type would have to become a row, and the settled unifier rejects two
  entries with the same label and different types. That is a change to the type
  representation and the unifier, not to this grammar.
- There is no way to move a typed error to the defect channel. Effect v4 has one
  (Effect.ts:3688) and it would satisfy the boundary rule rather than defeat it,
  so its absence is a choice about the builtin set, not a consequence of D8.
- There is no user type constructor, so there is no way to name a type that takes
  an error row as an argument. Whether that matters is a question for the
  schema-validated spike, and a parametric type is the type level's business (D4)
  rather than the grammar's.
