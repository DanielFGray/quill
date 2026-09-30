# The surface grammar of Quill

This document is the language a later slice writes a parser from. It is a
production list, not prose: every form is numbered, and nothing is left to taste.
A parser agent should be able to read this and write a recursive-descent parser
without asking a question.

**This grammar is not a JavaScript subset.** The type system is a subset; the
grammar is not. Call sites use parentheses, type application uses brackets, there
is no `if`, and there is one calling convention. Section 13 lists every departure
that matters.

Numbering used here: `P` is a syntactic production, `S` is a static rule the
checker applies, `F` is a form the compiler derives. Decisions `D1`-`D15` are the
epic's.

Production numbers are stable labels, not reading order. The lexical block is
P1-P10, declarations P11-P19, types P20-P29, expressions P30-P51. Types are
explained before the declarations that mention them, and expressions last.

---

## 1. Lexical

Names split on their first letter, so a parser can tell a constructor from a
value without a symbol table. A name that starts with a capital is a type or a
constructor; anything else is a value, a label, or a variable. A wrong-class name
is a lexical error, not a scope error.

```
P1   Comment        ::= "--" { any char up to but not including newline }
P2   UpperName      ::= UpperLetter { Letter | Digit }
P3   LowerName      ::= LowerLetter { Letter | Digit }
P4   IntLit         ::= Digit { Digit }
P5   FloatLit       ::= Digit { Digit } "." Digit { Digit }
P6   StringLit      ::= '"' { any char | Escape } '"'
P7   UnitLit        ::= "(" ")"
P8   Punct          ::= "(" | ")" | "{" | "}" | "[" | "]" | "," | "." | ":" | "|"
P9   Op             ::= "->" | "*" | "/" | "+" | "-" | "++" | "==" | "!=" | "<"
                      | "<=" | ">" | ">="
P10  Escape         ::= "\\" ( "n" | "t" | "r" | '"' | "\\" )
```

Reserved words. None may be rebound, and none may be used as a name in any
position. The only exception is `main` as the head of P17b `MainDecl`.
This exception does not permit `main` in an expression, a type, or a field.

```
do        match     true      false
type      error     foreign   main
Effect    never     int       string   bool   float   unit   bytes
```

Lexer rules a parser needs:

- The longest match wins, so `->`, `++`, `==`, `!=`, `<=`, `>=` are single tokens.
- `--` always starts a comment, wherever it appears. The rule is one line and
  keeps no state, which is worth the one expression it makes you parenthesise:
  `a - -b`.
- `-` is one token. Whether it prefixes or infixes is decided by position, not by
  the lexer (P38, P37).
- There is no `!` token, so `!=` can never be split.

## 2. Types

```
P20  Type        ::= LabelType | ArrowType | SimpleType
P21  LabelType   ::= LowerName ":" Type
P22  ArrowType   ::= SimpleType "->" Type
P23  SimpleType  ::= AppType | BracedType | UnionType | VarName | TypeName
P24  AppType     ::= TypeName "[" [ Type { "," Type } [ "," ] ] "]"
P25  BracedType  ::= "{" [ LabelType { "," LabelType } [ "," ]
                             [ "|" VarName ] ] "}"
P26  UnionType   ::= "(" Type { "|" Type } ")"
P27  VarName     ::= LowerName
P28  TypeName    ::= UpperName | ReservedType
P29  ReservedType::= "Effect" | "never" | "int" | "string" | "bool" | "float"
                    | "unit" | "bytes"
```

S13 requires a union's members to be named cases and at most one row variable.
P26 remains a parseable form when that rule is violated. The AST retains all
members, and the checker validates the rule before building the union row.

The cascade in P20 to P23 *is* the precedence. `LabelType` is tried first, so
`:` is the loosest operator in a type.

P20 keeps `ArrowType` reachable. P22 ends an arrow with a whole `Type`, which
permits a simple result and makes arrow chains associate to the right.

Type precedence, tightest first:

| rank | form | assoc |
|---|---|---|
| 1 | `Effect[...]`, `{...}`, `(...)` — P24, P25, P26 | atomic |
| 2 | `->` — P22 | right |
| 3 | `:` labelled type — P21 | right |

`->` binds tighter than `:`. So `readFile: string -> bytes` is a one-field
record whose field is a function, not a function from a record. The opposite
order is the reading a reader will guess, so it is stated here and again in
section 12.

A lowercase name is a variable (P27). Whether it is a type variable or a row
variable is decided by the checker from the slot it sits in, because only rows
appear in row slots: the tail in P25, and a lowercase element of P26. The parser
cannot know and does not need to.

### Rows by hand

A row is a braced set. The same production serves a record, a requirements row,
and a constructor payload, and the checker tells them apart by the slot it
expected. One syntax beats three.

```
{ io: Io, log: Log }                     -- closed
{ io: Io | r }                           -- open, tail r
{ width: float, height: float }          -- a record, or a constructor payload
(ParseError | NoSuchFile)                -- a closed error row
(ParseError | e)                         -- an open error row
never                                    -- the empty row
```

`Io` and `Log` above are placeholders (D13). Nothing else in the language is a
row, and there is no second spelling of one.

**An open row's tail carries a lacks-set (D17).** Every row variable has a set of
labels it must not contain, and in `{ io: Io | r }` that set is `{ io }`: the
labels to the left of the tail. The user never writes it. The parser builds it
while reading the row left to right, because under D16 the row it is building *is*
the type, so there is no later pass in which the constraint could be filled in.
The open-row form costs one `|` and no syntax for the constraint.

That set is also what makes a repeated label checkable rather than a matter of
taste. A row is a set of labelled entries, so `{ io: Io, io: Log }` is not a row,
it is a multiset, and it is not well formed (S12). The same goes for a repeated
tag in P26 and a repeated field in a record, because P25 and P26 both denote sets.
The reason the check cannot be left to the reader is the mechanism underneath it: a
row variable is bound to rows during unification, so binding one to a row that
already holds a label it lacks is exactly how a row ends up with two entries under
one name. Every row system with a typed error channel needs that check, which is
why D17 puts the lacks-set on the variable. A parser that reads a row left to
right can reject the repeat at the second `io`, because the labels to the left are
already known.

### Types are values, not syntax waiting to be converted (D16)

A `Type` in this grammar is a type value. `foreign readFile : string -> { io:
readFile: string -> bytes }` parses to a type, not to a syntax node that a later
pass turns into one. So the grammar has no separate category for a written type:
P20 is the only type nonterminal, and P13, P17, and P19 all hand a P20 to the same
consumer. An annotation is not a distinct syntactic thing that gets converted; it
is a type, written where a type goes.

Two consequences, and both shrink the grammar instead of growing it:

- **An unwritten type is a variable from the start, not a hole.** Inference fills
  in what is already a variable in the tree, so there is no "missing type" to
  represent and no syntax for one. A lambda parameter carries no annotation
  anywhere in this grammar (P32), so its type is a variable and there is nothing
  to parse.
- **The checker's type representation is the parser's output type.** One set of
  types serves the parser, the checker, the type-level interpreter (D4), and the
  printer. If a type that this grammar can write cannot be represented there, that
  is a wall to report, not a reason to add a second representation.

## 3. Declarations

```
P11  File          ::= { Decl }
P12  Decl          ::= ForeignDecl | TypeDecl | ErrorDecl | TypeSig | MainDecl | ValueDecl
P13  ForeignDecl   ::= "foreign" LowerName ":" Type
P14  TypeDecl      ::= "type" UpperName "=" "|" Constructor { "|" Constructor }
P15  Constructor   ::= UpperName [ BracedFields ]
P16  ErrorDecl     ::= "error" UpperName BracedFields
P17  ValueDecl     ::= LowerName [ ":" Type ] "=" Expr
P17a TypeSig       ::= LowerName ":" Type
P17b MainDecl      ::= "main" [ ":" Type ] "=" Expr
P18  BracedFields  ::= "{" [ Field { "," Field } [ "," ] ] "}"
P19  Field         ::= LowerName ":" Type
P19a PayloadField  ::= LowerName ":" Expr
```

A function is a value binding whose right side is a lambda (P17, P31). There is
no `def`, no `let`, and no separate function declaration, because a function has
no other property.

A type declaration is a type name plus a list of constructors, and an error
declaration is a name plus its fields. Both take named fields (P18, P19): a
constructor has named fields, never a positional payload. One payload syntax
serves ADTs, errors, records, and construction.

```
type Shape =
  | Circle { radius: float }
  | Square { side: float }
  | Rect { width: float, height: float }

error ParseError { message: string, line: int }
```

An `error` declaration declares one tag. The error row is the set of declared
error names, so a new error tag is a new declaration and no type is edited.

A type annotation is optional on a value binding and is a check, not a
requirement (D9). When it is absent the binding's type is a variable from the
start, so "optional" does not mean "filled in later" (D16). With `foreign` and
the fields of a constructor or an error, it is the only place a type is written
by hand.

A standalone `TypeSig` checks the associated binding, whose `ValueDecl` then
has no annotation. Writing both a standalone signature and an inline annotation
for the same binding is an error. A signature and its binding name one value,
not two declarations of different values.

`MainDecl` declares the program's entry point. Its annotation is optional and
checks the inferred type once. Without an annotation, the boundary rule S4 still
applies. The reserved word `main` cannot name an ordinary value or be referenced
as a value.

## 4. `foreign` declarations

```
foreign readFile : string -> { io: readFile: string -> bytes }
```

The row entry is inside the type, and that is the whole design (D5). The
declaration's type states which requirement it introduces, so the compiler reads
the row label and the field name out of the type and derives the runtime key from
them: `io.readFile`. Nothing else names the key. In Effect v4 the equivalent is a
string the author writes twice and the runtime looks up in a
`ReadonlyMap<string, any>` (Context.ts:68 `readonly key: string`, Context.ts:471),
so a mismatch between the two names is not a type error, it is a `Map.get` that
returns `undefined` at run time. Here there is no second name to get wrong: S9
requires the declaration's name to be a field of the row entry's type whose type
is the arrow's codomain, so `foreign readFile : string -> { io: other: string ->
bytes }` fails to compile instead of returning `undefined` later.

One declaration introduces one row entry, and the entry's label must be unique
across the program's `foreign` declarations. The reason is the settled unifier: a
row entry is a label with one type, and two entries with the same label must have
the same type, so one label carries one primitive. A service with several methods
today needs one label per method:

```
foreign readFile  : string -> { file: readFile: string -> bytes }
foreign sizeOf    : bytes -> { stat: sizeOf: bytes -> int }
```

Both live in one row, `file` and `stat` are different entries, and the row merges.
A service with several methods under one label is not expressible in this
grammar. It would need a row-valued entry type and a unifier that merges two rows
field-wise when their labels match, and the settled unifier rejects two entries
with the same label and different types instead. That is a change to the type
representation and the unifier, not to the grammar, so it is left as a limit
rather than designed around here.

## 5. Expressions

```
P30  Expr          ::= Lambda | Match | DoBlock | OpExpr
P31  Lambda        ::= Param "->" Expr
P32  Param         ::= LowerName
P33  Match         ::= "match" Expr "{" [ Arm { "," Arm } [ "," ] ] "}"
P34  Arm           ::= Pattern "->" Expr
P35  DoBlock       ::= "do" "{" [ Step { "," Step } [ "," ] ] "}"
P36  Step          ::= LowerName "<-" Expr | Expr
P37  OpExpr        ::= Unary { BinOp Unary }
P37a BinOp         ::= "*" | "/" | "+" | "-" | "++" | "==" | "!=" | "<" | "<=" | ">=" | ">"
P38  Unary         ::= "-" Unary | Postfix
P39  Postfix       ::= Atom { Suffix }
P40  Suffix        ::= Args | BracedPayload | FieldAccess
P41  Args          ::= "(" [ Expr { "," Expr } [ "," ] ] ")"
P42  BracedPayload ::= "{" [ PayloadField { "," PayloadField } [ "," ] ] "}"
P43  FieldAccess   ::= "." LowerName
P44  Atom          ::= LowerName | UpperName | IntLit | FloatLit | StringLit
                      | UnitLit | Paren
P45  Paren         ::= "(" Expr ")"
P46  Pattern       ::= CtorPattern
P47  CtorPattern   ::= PatternName [ BracedPattern ]
P48  PatternName   ::= UpperName | "true" | "false"
P49  BracedPattern ::= "{" [ FieldPattern { "," FieldPattern } [ "," ] ] "}"
P50  FieldPattern  ::= LowerName ":" LowerName
```

Expression precedence, tightest first:

| rank | form | assoc |
|---|---|---|
| 1 | suffix: `(...)`, `{...}`, `.f` — P40 | left |
| 2 | unary `-` — P38 | right |
| 3 | `*` `/` — P9 | left |
| 4 | `+` `-` `++` — P9 | left |
| 5 | `==` `!=` `<` `<=` `>` `>=` — P9 | left |
| 6 | `->` lambda — P31 | right |

P37 is a flat operator list on purpose: it is resolved by this table, and every
row says left or right. No form is left to a reader's guess. Comparison does not
chain: `a < b < c` parses as `(a < b) < c`, which is a type error unless the
middle is a `bool`.

A suffix chains left to right, so `f(a)(b).x` is `((f(a))(b)).x`. That is the
curried-canonical call, written by hand (D12).

P44 is a list of leaf tokens plus `Paren`, and `do` and `match` are not in it. So
a suffix applies to a name, a literal, or a parenthesised expression, and to
nothing else: a `lambda`, a `do` block, and a `match` all need parentheses before
a suffix. `f(match x { ... })` is fine, because P41 takes a whole `Expr`. So is
`(match x { ... }).y`, and `match x { ... }.y` is not. The same is why a `match`
cannot be an operand of a binary operator without parentheses, which is the price
of not having to decide what `1 + match x { ... }` means.

`f()` and `f(())` are the same call. There is no zero-argument function; a
`unit` argument may be left out, and `getName : unit -> string` is called
`getName()`.

## 6. `do` blocks

`do` replaces the generator form (D11). There is no generator object, no
iteration protocol, and no `yield` delegation operator.

```
title = do {
  name <- getName(),
  n <- countChars(name),
  describe(name, n)
}
```

A step is either a bind, `name <- expr`, or a bare `expr` run for its effect. The
value of the block is the value of its last step. There is no `return`: nothing
else in the language returns explicitly, and a second way to end a block would be
a second thing to check.

Every step's expression must be an Effect (S10). So the block is an Effect, its
value is well defined, and no step is secretly a pure binding. To finish with a
value that is already computed, wrap it: `succeed(n)`. The cost is one word, and
the alternative, letting a bare `int` be a step, makes "is this step an effect or
a value" a question about types instead of a question about the grammar.

## 7. `match`

`match` is the only control flow and the only pattern form (D7).

```
area = shape ->
  match shape {
    Circle { radius: r } -> 3.14159 * r * r,
    Square { side: s } -> s * s,
    Rect { width: w, height: h } -> w * h
  }
```

A match has two rules, and they differ because its scrutinee differs.

**On a value.** The scrutinee must have a closed ADT type, and the arms must
cover every constructor (S1). This is exhaustive by construction, not by a
convention: P46 has no wildcard and P48 has no default, so there is no arm a
programmer can write that defeats the check. Omit the `Rect` arm and the file
does not compile. Effect v4 needs a 2682-line module to fake this in userland,
because a `switch` on a TypeScript union is not exhaustive: its exhaustive
matcher reconstructs coverage from union narrowing with a `never` sentinel, and
the tag-keyed form does the same with a mapped type asserting the missing keys
are `never` (Match.ts, and the same trick in `catchTags` at Effect.ts:2843).
Here it is one production and one rule.

**On an Effect.** The scrutinee is an Effect, the arm bodies must be Effects, and
the result's error row is the union of the arms' error rows (S2). Handling one
tag of two is not an error, it is the point:

```
partial = match load("in.txt") {
  ParseError { message: m } -> succeed(m)
}
```

`partial : Effect[string, NoSuchFile, ...]`. The handled tag is gone from the row
and the other is still there, visible in the type, waiting to be handled further
up. This is the per-tag handler that Effect v4 calls `catchTag`, written as a
`match` instead of a call with a mapped-type argument list.

Both rules are one sentence: **the arms must cover the scrutinee's cases, and a
case is either a constructor or a failure tag.** A record and a primitive have no
cases, so neither is matchable (S3); field access is the tool there.

A field pattern binds a name (P50) and may bind any subset of a constructor's
fields; the rest are ignored (S6). Exhaustiveness is per constructor, so leaving
a field unbound cannot hide a case. There is no pattern that destructures a
nested constructor: a pattern binds names, and a nested shape wants its own
`match`.

## 8. Finalizing a program

A file that declares `main` is a program. A file that does not is a fragment, and
only a program is checked at the boundary.

```
-- excerpt; the full file is example (g)
main = do {
  raw <- readFile("in.txt"),
  line <- parse(raw),
  printLine(line.text)
}
```

That file does not compile. `main`'s error row is `(ParseError | NoSuchFile)` and
the rule is that a program's error row is empty (S4). One line of reason: the
`parse` step can fail, so the program would leave the typed world carrying a
typed error it never handled.

Handled, the same program compiles:

```
main = do {
  raw <- readFile("in.txt"),
  line <- match parse(raw) {
    ParseError { message: m } -> succeed(Line { number: 0, text: m }),
    NoSuchFile { path: p } -> succeed(Line { number: 0, text: p })
  },
  printLine(line.text)
}
```

Now `main : Effect[unit, never, { file: readFile: string -> bytes,
out: printLine: string -> unit }]`. The requirements row is not the host's
business; the host provides it. The error row is the programmer's, and in this
grammar there is exactly one way to empty it: handle every tag. A builtin that
moved a tag to the defect channel would also satisfy S4, and section 13 says why
this grammar does not have one.

What no program can do either way is hand an open `E` to something that returns a
bare value. That is the escape Effect v4 has at its boundary: its promise runner
is `<A, E>(effect: Effect<A, E>) => Promise<A>` (Effect.ts:9030), so `E` is
unconstrained at the exact point where it is about to be erased, and a failure
leaves the type system as a `Promise` rejection. S4 is the rule that says no such
function is written here.

## 9. Deriving the uncurried form

```
F1   For a call chain f(a)(b), the compiler emits one call of f with both
     arguments. The uncurried form is derived and is never written.
```

D12: the curried form is the one a hand writes, because the type is a chain of
arrows and a chain of arrows is what the reader is reading. One calling
convention means no runtime arity dispatch, no `isDataFirst` branch, and no
wrapper that exists only to look like the other calling convention. The
data-last adapter in Effect v4 (Function.ts:102) exists because TypeScript has
one calling convention and the library needs both, and it needs an
`isDataFirst: (args: IArguments) => boolean` predicate at run time to tell the
two apart (Function.ts:108). Here the compiler makes the second one, so the
predicate is not written.

F1 is a codegen rule, not syntax, which is why it is in the grammar document: the
surface has exactly one call form (P41) and a parser needs no second one.

## 10. Builtins

The initial environment holds the primitives below before any declaration is
read. It is the only name the grammar does not produce.

```
P51  InitialEnv ::= "succeed" | "fail" | the reserved type names
```

| name | type | note |
|---|---|---|
| `succeed` | `a -> Effect[a, never, never]` | lifts a value |
| `fail` | `e -> Effect[never, e, never]` | lifts a typed failure |
| `+` `-` `*` | `int -> int -> int` and `float -> float -> float` | |
| `/` | `float -> float -> float` | no integer division; `div` is not in this grammar |
| `++` | `string -> string -> string` | |
| `==` `!=` | `a -> a -> bool` | |
| `<` `<=` `>` `>=` | on `int` and `float` | |
| `bool` | `true` or `false` | an ADT with two nullary constructors, so it is matchable |

`bool` being a two-constructor ADT is why the language has no `if`: branching is
a `match` on `true` and `false`, and the exhaustiveness rule applies unchanged.

## 11. Static rules

```
S1   A match whose scrutinee is a value covers every constructor of the
     scrutinee's ADT type, or the file does not compile.
S2   A match whose scrutinee is an Effect produces the union of its arms' error
     rows. Unhandled tags remain in the result. Partial handling is not an error.
S3   The scrutinee of a match is a value of a closed ADT, or an Effect.
S4   If a file declares main, its type is an Effect whose error row is empty. Its
     requirements row is provided by the host.
S5   Every arm's pattern is an inhabitant of the scrutinee's type. An arm that
     can never match is an error.
S6   A field pattern may bind any subset of a constructor's fields. The rest are
     ignored.
S7   Types, constructors, and values share one flat namespace per file. A
     duplicate name is an error.
S8   Field access applies to a record value and to a single-constructor ADT
     value. Not to a multi-constructor ADT.
S9   A foreign declaration's type is an arrow whose codomain is a braced set with
     exactly one entry, and the declaration's name is a field of that entry's
     type whose type is the codomain.
S10  Every step expression in a do block is an Effect.
S11  The head of a type application is Effect. A user type constructor is not in
     this grammar.
S12  No label appears twice in one braced set or one parenthesised union, and no
     row tail is bound to a row holding a label it lacks. P25 and P26 denote sets,
     and a set has no repeated element. The second half is why the first half is
     a check: binding a row variable to a row that already holds one of its labels
     is how a row gets two entries under one name.
S13  A parenthesised union contains named cases and at most one row variable.
     The parser retains every member; the checker rejects a union that violates
     this rule before constructing its type value.
```

S4 is the load-bearing one. It is a check, not a convention, and nothing in the
language can satisfy it by erasing `E`.

## 12. Ambiguities, and how each is settled

| token | uses | how they are kept apart |
|---|---|---|
| `,` | separates elements of every braced list: P18, P25, P33, P35, P41, P49 | one separator everywhere, trailing comma allowed everywhere |
| `|` | constructor separator (P14), row tail (P25), union separator (P26) | the three never nest. P14 sits at declaration level, P25 inside braces, P26 inside parens |
| `->` | type arrow (P22), lambda (P31), match arm (P34) | by position: inside a type, after a parameter, after a pattern |
| `:` | labelled type (P21), annotation (P13, P17), field pattern (P50) | P21 is the only one inside a type, and a record entry *is* a P21 |
| `-` | binary (P37), unary (P38) | by position: at the start of an operand it prefixes |
| `()` | unit literal (P7), empty argument list (P41) | `f()` is one call of one `unit` argument; the bare `()` is a unit value |

Two of these are worth a second line. A record entry and a labelled type are the
same production (P21), which is why `{ io: readFile: string -> bytes }` needs no
separate record-entries rule. And `-` is decided by position, so the language has
no `-x` literal and no ambiguity about one.

## 13. Not in this grammar

Each of these was reachable and was left out on purpose. A later slice may add
one; a parser must not expect one.

- **No `if`.** Branching is `match`, and `bool` is an ADT, so `if` would be a
  second way to say the same thing.
- **No `&&`, `||`, `!`.** A short-circuiting operator over Effects is a
  control-flow construct, and the language has one control-flow construct. Putting
  it in the operator table would put semantics next to precedence.
- **No positional payloads.** A constructor has named fields (P18, P19). One
  payload syntax serves ADTs, errors, records, and construction.
- **No tuple types.** Two values travel as a record.
- **No pattern that destructures a nested constructor.** A pattern binds names.
  A nested shape gets its own `match`.
- **No local `let`.** A `do` bind is the only local binding.
- **No user type constructors.** A parametric type needs a constructor
  declaration, and the type level is quoted data interpreted at check time (D4).
  Which way a user declares one is an open question, not a hole to fill here.
- **No modules, imports, or build syntax.** Out of scope by the epic.
- **No moving a typed error to the defect channel.** Effect v4 has it, as
  `Effect<A, E, R> => Effect<A, never, R>` (Effect.ts:3688). It would satisfy S4
  rather than defeat it, because the result still has an empty error row, so it is
  not a hole in the boundary rule. It is a builtin and not syntax, so it is not
  this grammar's to add; a later slice that wants it adds one line to P51.
  Handling every tag in a `match` is not an escape from S4. It is S4.
