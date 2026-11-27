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
checker applies, `F` is a form the compiler derives. A `D` number is a decision in
the design record, `doc/design.md`.

A quoted word followed by `~` is a contextual word: the grammar reads it as a
keyword where it stands, and it is also a LowerName everywhere a LowerName is
allowed. Each such word carries the mark where the grammar uses it. The mark is for the test
harness, which must not treat a valid name as an invalid input.

Production numbers are stable labels, not reading order. The lexical block is
P1-P10, declarations P11-P19, types P20-P29, expressions P30-P45, and match
patterns P46-P58. P51 names the fixed core module. Types are
explained before the declarations that mention them, and expressions last.

---

## 1. Lexical

Names split on their first letter, so a parser can tell a constructor from a
value without a symbol table. In expressions, a name that starts with a capital
is a type or a constructor; anything else is a value, a label, or a variable.
P19h also allows a capitalized foreign value member to declare a namespace, and
P19p binds a capital name as the namespace of an imported module. Its qualified
members (P2a) are values, a namespace alone as a value reads its module (S15), and
`Ns.layer` is the module's default layer (S37). A wrong-class name is a lexical
error, not a scope error.

```
P1   Comment        ::= "--" { any char up to but not including newline }
P2   UpperName      ::= UpperLetter { Letter | Digit }
P2a  QualifiedName  ::= UpperName "." UpperName
P3   LowerName      ::= LowerLetter { Letter | Digit }
P4   IntLit         ::= Digit { Digit }
P5   FloatLit       ::= Digit { Digit } "." Digit { Digit }
P6   StringLit      ::= '"' { any char | Escape } '"'
P7   UnitLit        ::= "(" ")"
P8   Punct          ::= "(" | ")" | "{" | "}" | "[" | "]" | "," | "." | ":" | "|" | ";"
P9   Op             ::= "->" | "*" | "/" | "+" | "-" | "++" | "==" | "!=" | "<"
                      | "<=" | ">" | ">=" | "|>"
P10  Escape         ::= "\\" ( "n" | "t" | "r" | '"' | "\\" )
```

Names are camelCase: a name holds letters and digits only. `to_rna` is refused
with its camelCase spelling, `toRna`; a lone `_` is the wildcard.

Reserved words cannot name value bindings or be rebound. `main` is the head
of P17b `MainDecl`, not a value that an expression can reference. Lower-case
reserved words can name fields through P19k; a field label does not bind a value.
Reserved type words retain their type meanings.

```
do        provide   match     true      false
type      alias     error     service   default  main
let       rec       bounded   import    pub       where    and      or       not
stacksafe
Effect    never     int       string   bool   float   unit   bytes
```

Field labels use P19k, which also accepts lower-case reserved words. Labels
name properties, not bindings. A keyword label requires an explicit value or
pattern after `:`; a pun still requires a LowerName. Declarations, lambda
parameters and local bindings keep their existing name rules.

`where` is a reserved word and the refinement operator (P23a). `and`, `or` and
`not` are reserved words and the boolean operators (P37a, P38). `bounded` is a
reserved word whose binding marker is read by P17d, the way `rec` marks P17c.
`stacksafe` is a reserved word whose binding marker is read by P17g, the same way.
All three may also name fields through P19k.

`foreign`, `js`, `global`, `method`, `property` and `as` are NOT
reserved words. Each is a LowerName token that one production reads by its
spelling, and each of them stands where nothing else in the grammar can stand:
`foreign` follows `import` and nothing else, the host name follows `foreign`,
`global` follows the host, a P19i marker is followed by the member's own name, and
`as` is followed by a string. So a program may still name a value `global`, and
that name is read as a name wherever a name is expected. The cost of not reserving
them is that a member whose Quill name is one of them needs a different name and an
`as` that carries the other side's name.

Lexer rules a parser needs:

- The longest match wins, so `->`, `++`, `==`, `!=`, `<=`, `>=`, `|>` are single tokens.
- `--` always starts a comment, wherever it appears. The rule is one line and
  keeps no state, which is worth the one expression it makes you parenthesise:
  `a - -b`.
- `-` is one token. Whether it prefixes or infixes is decided by position, not by
  the lexer (P38, P37).
- There is no `!` token, so `!=` can never be split.
- There is no shift operator, so `>>` is never a token: `Effect<never, never, Ref<int>>`
  closes its two angles as two `>` tokens with no space between them.
- `>=` is one token, and a type's closing `>` may be its first character. `type T<a>= | Empty`
  and `x: Ref<int>= Ref.new(1)` read the `>` as the angle and the `=` as the declaration's.
  Only P14a and P24 split it; in an expression `a >= b` is always the comparison.

## 2. Types

```
P20  Type        ::= LabelType | ArrowType | SimpleType
P21  LabelType   ::= ( FieldName | UpperName ) ":" Type
P22  ArrowType   ::= ( "(" Param { "," Param } [ "," ] ")" | SimpleType ) "->" Type [ "requires" Expr ]
P22a Param       ::= Type | LowerName ":" Type
P23  SimpleType  ::= AppType | BracedType | UnionType | TupleType | VarName | TypeName
P23a RefinedDecl  ::= SimpleType "where" LowerName "->" Expr
P23b TupleType    ::= "(" Type "," Type [ "," Type ] ")"
P24  AppType     ::= (TypeName | VarName) "<" [ TypeArg { "," TypeArg } [ "," ] ] ">"
P24a TypeArg     ::= Type | SimpleType "|" SimpleType { "|" SimpleType }
P25  BracedType  ::= "{" [ Entry { "," Entry } [ "," ] ]
                             [ "|" VarName ] "}"
P25a Entry       ::= LabelType | FieldName | UpperName
P26  UnionType   ::= "(" Type { "|" Type } ")"
P27  VarName     ::= LowerName
P28  TypeName    ::= QualifiedName | UpperName | ReservedType
P29  ReservedType ::= "Effect" | "never" | "int" | "string" | "bool" | "float"
                    | "unit" | "bytes" | "Ref" | "Map"
```

A refined type is declared as the right side of a named type declaration (P14,
P23a): `type Port = int where p -> p >= 0 and p < 65536`, or over a record
`type Range = { start: int, end: int } where r -> r.start < r.end`. The base
`T` is a simple type (including a BracedType), `x` is a binder, and the
predicate `e` is an ordinary pure expression (`and`, `or`, `not`, comparisons,
calls, field reads) over `x`. Predicate terms include all expression literals,
constructor and record values, and array literals (design.md#predicate-terms).
The binder `x` is in scope inside `e` and nowhere else, and it does not reach
the base `T`. A function or union base is parenthesised, because the base is
one simple type: `type F = (int -> int) where f -> f(0) > 0`. After `=`, a
braced field list followed by `where` is RefinedDecl, not a nominal record
declaration. The checker binds the name `Port` to the refinement and gives the
name a `check` value (design.md#no-silent-casts).

`where` also stands in a type position for an inline refinement, a structural
predicate-qualified type: `int where result -> result >= 0` states a predicate
about a value of that type. For `bool where b -> b => c`, a true value implies
the check `c` (design.md#result-facts). The base is a simple type, the binder is
in scope in the predicate and nowhere else, and the predicate may use the
implication atom `=>`, which binds loosest. An inline
refinement is distinct from a named refined type: it has no name and no `check`
value, its identity is its predicate, and it is checked by implication, never
unified (design.md#refined-types-are-nominal).

An inline refinement sits in a type argument exactly as any other type does:
`Effect<r, e, int where p -> p > 0>` is the `int` argument refined by `p > 0`.
The parser tells the argument's closing `>` from a comparison `>` inside the
predicate by what follows it: a comparison is followed by an operand (a literal,
a bracket, a constructor, a unary minus, or a name that is not a declaration
head), while a closing angle is followed by a token that continues or ends the
type (`,` `>` `->` `)` `|` `}` `=` `:` or the end of the file) or by the next
declaration's head. So `p > 0` reads the `>` as the comparison, and the
unmatched `>` closes the argument.

An application head may be a type variable (`f<a>`). At unification, matching
`f<a>` with a declared constructor application binds `f` to that constructor
applied to its leading arguments and matches `a` against the remaining trailing
arguments. This is the first-order trailing-parameter rule described by Mark P.
Jones, “A system of constructor classes” (1995); it does not solve arbitrary
higher-order unification problems.

S13 requires a union's members to be named cases and at most one row variable.
P26 remains a parseable form when that rule is violated. The AST retains all
members, and the checker validates the rule before building the union row. In a
`*` slot a multi-member union is a value union (design.md#value-unions): its cases
may also be primitives, `Array` and declared types, each must have a run-time test
that tells it from the others, and a plain type variable is not a case.
When P26 has one member and occurs where a type is expected, its parentheses
group that type. Where a row is expected, it remains a one-member union, so
`(Stop)` in the error-row argument of `Effect` denotes the `Stop` row
(design.md#singleton-error-row-syntax). P24a is the same union without parentheses, and a bare tag in a row slot is the same one-member union, so `Stop` there denotes the `Stop` row too. P24a is only a type argument: `,` and `>` end it, and a `->` or `where` next to its `|` is an error that asks for parentheses.

The cascade in P20 to P23 *is* the precedence. `LabelType` is tried first, so
`:` is the loosest operator in a type.

P20 keeps `ArrowType` reachable. P22 ends an arrow with a whole `Type`, which
permits a simple result and makes arrow chains associate to the right. The
optional `requires` clause follows the full chain and applies to that function
type. A guarantee on the result is a refinement of the result type:
`-> int where result -> result >= 0`.

Type precedence, tightest first:

| rank | form | assoc |
|---|---|---|
| 1 | `Effect<...>`, `{...}`, `(...)` — P24, P25, P26 | atomic |
| 1a | `A \| B` — P24a, only inside a P24 argument | joins simple types; never mixes with `->` |
| 2 | `->` (P22) | right |
| 3 | `requires` (P22) | suffix |
| 4 | `:` labelled type (P21) | right |

`->` binds tighter than `:`. So `readFile: string -> bytes` is a one-field
record whose field is a function, not a function from a record. The opposite
order is the reading a reader will guess, so it is stated here and again in
section 12.

A lowercase name is a variable (P27). Whether it is a type variable or a row
variable is decided by the checker from the slot it sits in, because only rows
appear in row slots: the tail in P25, and a lowercase element of P26. The parser
cannot know and does not need to.

A lowercase name in a P14a parameter list is a third thing, and the distinction
matters to a reader writing a checker: it is a DECLARED and RIGID variable, bound
by the declaration that writes it and not by inference. An ordinary type variable
in a field type is inferred and may be solved; a declared parameter may not,
because it stands for whatever the caller instantiates. Both are `VarName`, so the
grammar says nothing about the difference - which is the point: the syntax is
shared and the binding is the checker's.

### Rows by hand

Braces in a type always denote a record type (design.md#braces-are-records). Its fields form a row; the
tail after `|` has row kind. Effect's first parameter is the same record type
as a record value, so the capability requirements describe the record supplied
by `provide`.

```
{ io: Io, log: Log }                     -- closed
{ io: Io | r }                           -- open, tail r
r                                        -- in Effect's R slot, the open record { | r }
Clock | Console | r                      -- in Effect's R slot, two modules and a tail
{ width: float, height: float }          -- a record, or a constructor payload
(ParseError | NoSuchFile)                -- a closed error row
(ParseError)                             -- a one-tag error row in Effect's E slot
ParseError | NoSuchFile                  -- the same closed row, as a type argument
ParseError                               -- the same one-tag row, bare in a row slot
(ParseError | e)                         -- an open error row
never                                    -- the empty row
```

`Io` and `Log` above are placeholders (design.md#names-change). A union is a row. A type
argument may omit the union's parentheses (P24a), and a bare tag in a row-kinded slot is the
one-tag row, so `Effect<never, A | B, int>` and `Effect<never, A, int>` are `Effect<never, (A | B), int>`
and `Effect<never, (A), int>`. Both spellings give the same type. Everywhere else the parentheses
stay: after `type T =`, inside braces, a refinement base and a function type. A bare `|` joins
simple types only; a `->` or `where` beside it is a parse error that asks for parentheses, because
the two have no precedence between them.

A bare variable in a record-kinded slot is the open record over that variable: `Effect<r, e, a>`
is `Effect<{ | r }, e, a>`. Effect's R is the one record-kinded slot. The slot's claim chooses the
reading, as a row slot chooses it for a bare tag (design.md#r-is-a-record).

In that slot a P24a union of namespaces (P19p) is the record of those modules, with a
VarName last as its tail: `Effect<Clock | r, e, a>` needs the module the file imports
`as Clock`. `never` there is the empty record, and `{}` is refused. A service label is
written in braces, as the whole R, and a union holds no brace part
(design.md#r-is-written-as-a-union). An UpperName key in a record type (P21, P25a) or a
record literal (P44b) is a module, keyed by its identity: in the brace form of R it is
the module's label, and in a provide it names the label its layer supplies. A field name
is lower case, so the parser reads every UpperName in these places as a module; that a
namespace of the file names it is a check (S15). `Layer<R, E, A>` is a core type with
Effect's parameters, and it does not unify with Effect (design.md#layer-type). A
namespace name alone in a type outside R, as in `Layer<never, never, Clock>` or
`fake : Clock`, stands for the module's members, unless a type of that name is in scope
(design.md#namespace-shares-type-name); that it names a resource module is a check
(S11).

**An open row's tail carries a lacks-set (design.md#r-lacks-set).** Every row variable has a set of
labels it must not contain, and in `{ io: Io | r }` that set is `{ io }`: the
labels to the left of the tail. The user never writes it. The parser builds it
while reading the row left to right, because under design.md#parser-produces-types the row it is building *is*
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
why design.md#r-lacks-set puts the lacks-set on the variable. A parser that reads a row left to
right can reject the repeat at the second `io`, because the labels to the left are
already known.

### Types are values, not syntax waiting to be converted

A `Type` in this grammar is a type value. `service fileOps : { readFile:
string -> bytes }` parses to a type, not to a syntax node that a later pass
turns into one. So the grammar has no separate category for a written type:
P20 is the only type nonterminal, and P13, P17, P17c and P19 all hand a P20 to
the same consumer. An annotation is not a distinct syntactic thing that gets
converted; it is a type, written where a type goes.

Two consequences, and both shrink the grammar instead of growing it:

- **An unwritten type is a variable from the start, not a hole.** Inference fills
  in what is already a variable in the tree, so there is no "missing type" to
  represent and no syntax for one. A lambda parameter carries no annotation
  in the lambda's parameter list, so its type is a variable and there is nothing
  to parse.
- **The checker's type representation is the parser's output type.** One set of
  types serves the parser, the checker, the type-level interpreter (design.md#type-level-interpreter), and the
  printer. If a type that this grammar can write cannot be represented there, that
  is a wall to report, not a reason to add a second representation.

## 3. Declarations

```
P11  File          ::= { Decl }
P12  Decl          ::= ImportDecl | ForeignDecl | ServiceDecl | TypeDecl | AliasDecl | ErrorDecl
                    | TypeSig | ProtocolDecl | ImplementDecl | MainDecl | ValueDecl
                    | FactDecl | RecDecl | BoundedDecl | StackSafeDecl | TestDecl
                    | RejectsDecl | BuildStepDecl
P13  ServiceDecl   ::= [ "pub" ] "service" LowerName ":" Type [ "default" LowerName ]
P13a Annotation   ::= ":" [ ConstraintPrefix ] Type
P14  TypeDecl      ::= [ "pub" ] [ "opaque"~ ] "type" UpperName [ TypeParams ] "="
                    ( ( BracedFields | "|" Constructor { "|" Constructor }
                    | Constructor { "|" Constructor } ) [ DeriveClause ]
                    | RefinedDecl )
P14a TypeParams    ::= "<" [ VarName { "," VarName } [ "," ] ] ">"
P14j DeriveClause  ::= "derive"~ "(" UpperName { "," UpperName } [ "," ] ")"
P14b ProtocolDecl  ::= [ "pub" ] "protocol" UpperName TypeParams
                    [ Fundeps ]
                    [ "requires" ProtocolConstraint { "," ProtocolConstraint } ] ProtocolMethods
P14k Fundeps       ::= "|" Fundep { "|" Fundep }
P14l Fundep        ::= VarName { "," VarName } "->" VarName { "," VarName }
P14c ImplementDecl ::= "implement" [ ProtocolConstraint { "," ProtocolConstraint } "=>" ]
                    ProtocolConstraint "{" [ ( ImplementFact | ImplementMethod )
                    { "," ( ImplementFact | ImplementMethod ) } [ "," ] ] "}"
P14d ProtocolConstraint ::= ( UpperName | QualifiedName ) "<" [ Type { "," Type } [ "," ] ] ">"
P14e ConstraintPrefix ::= ProtocolConstraint "=>"
                        | "(" ProtocolConstraint { "," ProtocolConstraint } ")" "=>"
P14f ImplementMethod ::= LowerName "=" Expr
P14g ProtocolMethods ::= "{" [ ( ProtocolFact | ProtocolMethod ) { "," ( ProtocolFact | ProtocolMethod ) } [ "," ] ] "}"
P14h ProtocolMethod ::= LowerName Annotation
P14n ProtocolFact  ::= "fact"~ LowerName "(" [ LowerName ":" Type { "," LowerName ":" Type } [ "," ] ] ")"
P14o ImplementFact ::= "fact"~ LowerName "(" [ LowerName { "," LowerName } [ "," ] ] ")" "=" Expr
P14i AliasDecl     ::= [ "pub" ] "alias" UpperName [ AliasParams ] "=" Type
P14p AliasParams   ::= "<" [ AliasParam { "," AliasParam } [ "," ] ] ">"
P14q AliasParam    ::= VarName [ ":" Type ]
P14m FactDecl      ::= [ "pub" ] "fact"~ LowerName "(" [ LowerName { "," LowerName } [ "," ] ] ")"
                    [ "=" Expr ]
P15  Constructor   ::= UpperName [ BracedFields ]
P16  ErrorDecl     ::= [ "pub" ] "error" UpperName BracedFields
P17  ValueDecl     ::= [ "pub" ] LowerName [ Annotation ] "=" Expr
P17a TypeSig       ::= [ "pub" ] LowerName Annotation
P17b MainDecl      ::= "main" [ Annotation ] "=" Expr
P17c RecDecl       ::= [ "pub" ] "let" "rec" LowerName [ Annotation ] "=" Expr
P17d BoundedDecl   ::= [ "pub" ] "let" "bounded" LowerName [ Annotation ] "=" Expr
P17g StackSafeDecl ::= [ "pub" ] "let" "stacksafe" LowerName [ Annotation ] "=" Expr
P17h AssumedSignature ::= [ "pub" ] "assume"~ LowerName Annotation
P17e TestDecl      ::= "test"~ StringLit "=" Expr
P17f RejectsDecl   ::= "rejects"~ StringLit "{" Expr "}"
P17i BuildStepDecl ::= LowerName "<-" Expr
P18  BracedFields  ::= "{" [ Field { "," Field } [ "," ] ] "}"
P19  Field         ::= FieldName ":" Type
P19a PayloadField  ::= FieldName ":" Expr | LowerName
P19k FieldName     ::= LowerName | "service" | "default" | "type" | "alias"
                    | "error" | "main" | "let" | "rec" | "bounded" | "stacksafe"
                    | "in" | "if" | "then" | "else" | "import" | "pub" | "protocol"
                    | "implement" | "requires" | "do" | "provide" | "match"
                    | "where" | "and" | "or" | "not" | "true" | "false"
                    | "never" | "int" | "string" | "bool" | "float" | "unit" | "bytes"
P19b ImportDecl    ::= "import" StringLit [ Namespace | ImportNames ]
P19o ImportNames   ::= "{" [ ImportName { "," ImportName } [ "," ] ] "}"
P19p Namespace     ::= "as"~ UpperName
P19c ImportName    ::= LowerName | UpperName
P19d ForeignDecl   ::= [ "pub" ] "import" "foreign" ForeignHost ForeignTarget
                    "{" [ ForeignMember { "," ForeignMember } [ "," ] ] "}"
P19e ForeignHost   ::= LowerName
P19f ForeignTarget ::= StringLit | "global"
P19g ForeignMember ::= "type" UpperName [ TypeParams ] | ForeignValueMember | AssumedMember
                    | PureMember
P19l AssumedMember ::= "assume"~ ForeignValueMember
P19q PureMember    ::= "pure"~ ( ForeignValueMember | AssumedMember )
P19h ForeignValueMember ::= [ ForeignKind ] ( LowerName | UpperName ) ":" Type [ ForeignAlias ]
P19i ForeignKind   ::= "method" | "property" | "default"
P19j ForeignAlias  ::= "as" StringLit
P19m RuntimeDecl   ::= [ "pub" ] "import" "runtime"
                    "{" [ RuntimeMember { "," RuntimeMember } [ "," ] ] "}"
P19n RuntimeMember ::= "type" UpperName [ TypeParams ]
                    | [ "pure"~ ] ( LowerName | UpperName ) ":" Type [ ForeignAlias ]
P19s Self          ::= "Self"
```

**`Self`** (P19s) is the UpperName a module writes itself by, and it is written only in
a type and as a provide key. In a type it is this module: in R its label, as
`Effect<{ Self }, never, int>`, and as another type argument its members, as
`pub testLayer : Array<Var> -> Layer<never, never, Self>`. As a provide key (P44b),
`provide { Self: Self.layer } in body`, it names the module's label. One value names it:
`Self.layer` is the module's own default layer, as `Ns.layer` is an imported module's,
and only a test writes it (S38). It is reserved, so the parser refuses it in every other
place: with type arguments, as a value alone or with another field, a pattern, a
declared name, a namespace (P19p) or an imported name (P19c) (design.md#self). That the
module has members is a check (S15).

A function is a value binding whose right side is a lambda (P17, P31). There is
no `def` and no separate function declaration, because a function has no other
property.

**`opaque type`** (P14) is a modifier only before `type`, so a value may still be
named `opaque`. It takes a record or a constructor list, not a refined type. `pub
opaque type Viewer = { … }` exports the type; another module that imports `Viewer`
names the type and passes its values, and the checker refuses a constructor use, a
field access and a pattern of the type there (design.md#opaque-types). A type that is
not `pub` is private to its module, opaque or not.

**`fact`** (P14m) names a predicate over value parameters. `fact canSee(who, post) = P`
has a body: any module that imports it proves it by ordinary checking, and the checker
expands it as it expands a predicate alias. `fact isOwnerOf(who, org)` has no body: it is
an uninterpreted predicate that only its declaring module introduces. Both are checker
names and emit nothing, `fact` is a word only before a name and `(`, and `pub fact`
exports it (design.md#module-facts-two-kinds).

**`assume`** (P17h, P19l) is a word before a signature, `assume postgresStores : T`, or
before a foreign member, and the value follows as an ordinary declaration. It states the
result facts of `T` that the body does not prove, in the module that owns each fact
(design.md#assume). It is a LowerName elsewhere: a name and a `:` after it make it the
modifier, so a value may still be named `assume`. `assume(value, P)` is an ordinary call
whose callee the checker reads when no declaration named `assume` is in scope.

**`pure`** (P19q, P19n) is a word before a foreign member, before `assume` on one, or
before a runtime member: `pure floor : float -> float as "Math.floor"`. It says that the
member reaches no host and no state outside the call, so a function that calls it is
not a member of its module's service on that account (design.md#foreign-is-authority).
Only the compiler's own modules may write it (S30). It is a LowerName elsewhere: a `:`
after it makes it a member named `pure`, and a name, a marker word or `assume` after it
makes it the modifier, as for `assume`.

### Modules: import brings names, and brings a row

A file is a module. Its identity is its path (see path resolution under the
static rules). There is no separate module-name declaration.

```
import "lib.quill" { load, Point }
import "quill/time" as Time
```

P19b is the import form, and the string is the module path. With a brace list
(P19o), the listed names are brought into scope. With `as` and a capital name
(P19p), every public name of the module is bound under that namespace: `Time.inZone`,
`Time.Zone`, `Time.IsoDate.check` (design.md#namespace-imports). `as` names a
namespace only on the path's line, so a declaration named `as` on the next line is
unaffected. Without either, the import brings every public name of the module bare
(S15). A name the importing file declares itself, or that a braced import lists,
takes precedence over a name an import without braces brings. Two imports without
braces that bring one name leave it unbound, and a use of that name is an error
(S15). One module may be imported both braced and under a namespace, and a
namespace may share its name with a type the file uses bare, as
`import "quill/stream" as Stream` beside `{ Stream }` does (S7).

A qualified name `Ns.Upper` (P2a) is a type, a constructor, a pattern name or the
protocol of a constraint (P14d).
`Ns.lower` parses as a name followed by field access (P44, P43); when the file
imports a namespace `Ns`, the parser reads it as one qualified name instead. A core
member such as `String.length` stays field access on a core value
(design.md#core-namespaces). A service label is never
qualified: a namespace import binds a module's service under its label (S9).

`pub` marks the public surface of a module. Only a `pub` declaration may appear
in another file's import list (S15). A declaration without `pub` is private to
its file: its name cannot be imported, and any capability it uses that does not
also appear on a `pub` binding's type stays out of the module's public
requirements row.

The module's requirements row is INFERRED from its `pub` bindings after checking
(see the epic's MODULES ARE ROWS). Importing a module adds that public row to the
importer's requirements, whether or not the importer mentions those capabilities
in its own signatures. That is row addition, not mere name binding.

`main` is never `pub`: it is the program boundary (P17b), not an export.

### Foreign declarations: a name from another host, with a type

```
import foreign js "date-fns" {
  type Date,
  format : Date -> string -> string as "formatISO",
  method stamp : Date -> Date,
  property epochMillis : Date -> int,
  default parse : string -> Date
}
import foreign js global { cosh : float -> float as "Math.cosh" }
```

P19b imports names from another Quill module, and its path is a file this
compiler resolves. P19d imports names from another HOST, and its target is not a
file: a StringLit names a package on that host, and `global` says the global
object. So P19d takes no part in the module graph, imports nothing from it, and
adds no requirements row of its own. Marked `pub`, it exports its members and
foreign types through an ordinary import of the declaring module
(design.md#foreign-export); without `pub` the block stays private. P19b still
cannot be marked `pub`.

**The host is named, and `js` is the only host (S21).** The name is what makes a
second target a spelling rather than a migration: Gleam's
`@external(javascript, module, name)` and `@external(erlang, ...)` put one
declaration per target on the same declaration. `js` is the only host today, and
the member forms below are JavaScript-shaped, so a second host would define its
own. The parser reads any host name and the checker requires `js`, because which
hosts exist is a fact about the world and not about the shape of a declaration. This
is the foreign host, the language a declaration talks to; whether the program runs in
a browser or on a server is the build host (S29).

**A member is a promise, and the compiler cannot check it.** Nothing here knows
what `date-fns` returns, so each member's type is the author's claim about a value
the compiler will never see, exactly as a `.d.ts` file is a claim. What the
checker does check is everything the claim must be consistent with: the host must
be one this compiler knows (S21), the types it names must exist (S11), the type
must hold no Effect (F1), a `method` or a `property` must have a receiver to read
through (S20), and a call must stand in the entry form its result needs (F2, F3).

**What the compiler does with the promise, once it has read it.** A declaration is
read where the call is, and the call is emitted from what the declaration says. A
member is DIRECT wherever the JavaScript shape and the Quill representation already
agree - numbers, strings, booleans, arrays, records and functions of an arity the
declaration gives all cross unchanged (design.md#import-javascript) - and CONVERTED only where the declared
type determines a conversion. There is one:

- a declared `Option<a>` RESULT converts a host answer that is null or undefined
  into `None`, because Quill's Option is a tagged node and JavaScript's is a
  nullable value (design.md#nullable-option). The conversion applies at the member's
  own result, and at the value of a `Promise` result once it settles. Any other shape
  crosses as it stands, and S23 refuses a declaration that would need a conversion
  this one is not.

A host call enters Effect only through `sync`, `trySync`, `promise` or
`tryPromise` (design.md#effect-members). The form picks the channel: `sync` and
`promise` make a throw or a rejection a defect, and `trySync` and `tryPromise` make
it a typed JsError (design.md#js-error).

A USE of a member applies its whole declared parameter list. The call or read and
the conversion follow that declaration. A call supplies every parameter; a bare name
is a function value. A method takes its receiver as its first parameter.

**A member with NO declared parameter is a READ, whatever its kind.** `pi : float as
"Math.PI"` is the constant `Math.PI`, and calling it would throw. A member declared
`unit -> a` has one parameter, so it is a call; it stands in the thunk of `sync` when
it changes host state.

| member form | what it binds |
|---|---|
| `type Name [ TypeParams ]` | an opaque type of that host. No constructor, so a program cannot build a value of it; the parameters are the type's arity and nothing more |
| `name : Type` | a value or a function, called directly. A member with NO parameter is a READ of the JavaScript value: `Math.PI` is a number and `Math.PI()` throws |
| `method name : Recv -> ...` | called receiver first: `stamp(d)` emits `d.stamp()`. The receiver is the first parameter, so the declaration names no package for it (design.md#foreign-methods) |
| `property name : Recv -> T` | read through the receiver: `length(xs)` reads `xs.length`. A read, so it takes nothing but its receiver |
| `default name : Type` | the module's default export |
| `... as "js.name"` | the name on the other side, which is what overloads, reserved words, string names and paths need. For a `method` or a `property` it names the member; for a `default` member it names the local its import binds, since a default export has no name to overload |

A module member is imported once by its JavaScript export's name and reached
through the local that import binds; a `global` member names no package, so its
dotted path is written where it lies and imports nothing. A name that is not a
JavaScript identifier is a STRING name (ES2022), so `as "data-tag"` binds it and the
import spells it as one, and a global path is quoted per segment because each segment
is a property of the object before it. Only a member a program uses is imported.

A marker is always followed by the member's own name, so `method : int` is a
marker with nothing after it rather than a member named `method`. A member whose
Quill name is one of the marker words needs a different name and an `as` that
carries the other side's.

**A member signature is GENERALISED, and its open rows stay open.** One member
signature is one scope for type variables, so two members may each write `a` and
mean unrelated types. Each member's free type variables are generalised as a top
level declaration's are. A runtime member's open row in an Effect's R or E stays open
at every use, which is what lets one declaration of `forkIn` (in `quill/resource`)
be used at two different requirements rows and two different error rows:

```
import "quill/resource" { newScope, forkIn }
main = do { scope <- newScope(()), n <- forkIn(left, scope), m <- forkIn(right, scope), ok(m) }
```

**The error boundary is the entry form (design.md#js-error).** JavaScript has one
failure channel for both an expected failure and a bug, and only the author knows
which one a function means. Core's `JsError` carries the name, message, stack and
original value, and it is an error TAG, so it can sit in an E row: `trySync` and
`tryPromise` fail in a typed way that main must handle, and `sync` and `promise`
turn the same throw into a defect. There is no fixed rule that can be right for
both, so there is none.

`let rec` is one keyword a binding carries (P17c), and it carries exactly
one fact: the name is bound inside its own body. Everything else about P17c is
P17, so the two forms differ in scope and in nothing else. Decoding a nested
structure is a recursive descent, so without P17c the first real program cannot
be written at all (design.md#let-rec).

`let bounded` (P17d) is the same declaration with a second promise on it: the
name is bound inside its own body, and every call from a member of the binding's
recursive group to another member is a saturated tail call, so the group runs in
constant stack (design.md#stack-safe-recursion). The promise is opt-in because
speed and size come first: the driver loop costs +5.9% gzip on the target program
where it runs, and nothing outside the fragment pays for it. P17d is a distinct
production and not a flag on P17c because the two words promise different facts,
and a declaration that carries two optional words invites a reader to wonder
which one is in force.

`let stacksafe` (P17g) is the same declaration with a third kind of promise: the name
is bound inside its own body, and the host stack does not overflow for the binding's
group, because the emitter gives each member a depth argument and a generator copy
(design.md#stacksafe). It keeps the in-body scope of P17c and carries a promise different
from `bounded`: `bounded` promises constant stack and rejects post-work, and `stacksafe`
accepts post-work and pays for it in heap and code size. One word cannot state both facts,
so P17g is a distinct production and not a mode of P17d. The author writes the marker on
each member. The checker rejects a group or call path with an unmarked member and lists
the names (design.md#stacksafe-rules); the grammar encodes none of that.

A type declaration is a type name plus a list of constructors, and an error
declaration is a name plus its fields. Both take named fields (P18, P19): a
constructor has named fields, never a positional payload. One payload syntax
serves ADTs, errors, records, and construction.

The first constructor may omit its leading `|`, whether it is fieldless or has
named fields. Later constructors still need `|` separators. The explicit leading
`|` remains valid and means the same thing. Positional payloads remain
unsupported. An `UpperName` followed by `where` or `<` is a refined type's
nominal base, not a constructor: `type W = Box<a> where ...` refines `Box<a>`,
while `type T = A | B` declares a fieldless constructor `A`. The parser tells the
forms apart with one token of lookahead. Empty named fields are accepted in
either form, as in `type X = A {}` and `type X = | A {}`.

```
type Shape =
  | Circle { radius: float }
  | Square { side: float }
  | Rect { width: float, height: float }

error ParseError { message: string, line: int }
```

An `error` declaration declares one tag. The error row is the set of declared
error names, so a new error tag is a new declaration and no type is edited.

`type V4 = { x: float, y: float, z: float, w: float }` is a distinct type with
one constructor, `V4`. Build it with `V4 { ... }` and read its fields with a dot.
The constructor and type share one name, and `import { V4 }` imports both names.
S7 permits this one pair. The checker rejects every other duplicate name. A
one-constructor `type` emits as a plain JavaScript object with no `_tag`, whether
it uses this shorthand or names its constructor in P14. An `error` declaration
always keeps `_tag` because error rows and `catchTag` use it.

`alias Name<a> = Type` names a type expression. The checker expands each use of
the alias before type inference. An alias may take type parameters. An alias must
not refer to itself, directly or through another alias, and an alias cannot be
the target of an implementation. Diagnostics at a use site retain the alias
name that the source uses. An alias does not declare a new type.

`alias mayRead(user, path) = P` is the other form of `alias`: a name for a
predicate over value parameters (design.md#predicate-aliases). The parameters are
the names P reads, so an application substitutes the predicate's arguments for
them. The checker expands the alias where a demand or a fact names it, compared
by name first and expanded after (design.md#implication). Both forms are names for
the checker only and emit nothing.

### A named record type is distinct

```quill
type Point = { x: int, y: int }

origin : Point
origin = Point { x: 1, y: 2 }
```

`type Point = { ... }` declares a new type, and `Point { ... }` builds a value of it.
A record literal with the same fields, such as `{ x: 1, y: 2 }` assigned to a `Point`,
is refused: the checker says `Point` is a named record type. `alias Pair = { x: int, y: int }`
declares a structural record instead, and `{ x: 1, y: 2 }` is a `Pair`
(design.md#distinct-record-types, design.md#type-aliases).

### A type declaration may take type parameters

```
type Chain<a> = Empty | Link { head: a, tail: Chain<a> }
type Pair<a, b> = Both { left: a, right: b }
```

`type Chain<a> = ...` IS THE FORM. Before this, a type declaration named a bare
`UpperName`, so nothing a user declared could be applied to an argument and the
language had no reusable container at all - a fixed structure could be written
with one hand-written ADT per level, but nothing could be written "over any
list".

A parameter is written with existing syntax: P14a holds `VarName`s, so it is P27
all the way down, and `head: a` is P19 with an ordinary type variable as its
value. Nothing new is needed to write a parameter's USE, only to write its
DECLARATION.

**A type parameter is DECLARED and RIGID.** The checker binds each one and treats
it as a rigid variable in every constructor field type, universally quantified at
the type level. This is a different mechanism from let-polymorphism, which is
INFERRED, and the two do not substitute for each other: a declared parameter is
not generalised, and an inferred one is not declared.

**Every parameter is INVARIANT, because the programmer wrote no variance.** There
is no annotation for it here, so the grammar claims nothing and the conservative
reading stands. If a program needs `Chain<int>` to widen to a chain of a supertype,
the answer is a variance annotation on P14a, which is a separate amendment and
not this one. Nothing in the target program needs it: every sequence in it is used at
one concrete element type.

**Every parameter is a PLAIN TYPE, and the grammar does not check that.** There is
no syntax for declaring a row parameter, and a kind system is deliberately not
inferred - see the epic's "A CAPABILITY CANNOT BE ABSTRACTED OVER" for why, which
is a decision about non-duplication and not about error messages. So a user who
writes `Chain<{ io: Io }>` gets no early kind error. The mistake surfaces when the
two types are unified, as "argument kind does not match the constructor's row
declaration". That cost is named in advance and accepted rather than papered over.

**An applied type constructor carries its DECLARED parameters, not a bare name.**
This is the part of design.md#type-parameters that is not a new production, and it is load-bearing.
`Chain<int>` is P24 and P24 always was, but a parser that reads an applied name
without consulting the declarations builds a constructor of ZERO arguments and
applies it to one, which the unifier rejects:

    unify Chain<int> with Chain<string>  ->  "Chain expects 0 arguments, found 1"

So a type application is resolved against the file's type declarations as the
token stream is read, before the first declaration is parsed. P11 puts no order
on declarations, so a use may precede its declaration and the resolution must not
depend on which comes first.

**NO PRODUCTION CHANGED FOR THE APPLICATION.** P24 already reads
`TypeName "<" ... ">"` and already builds an application. What changed is which
constructor it builds. The arity and the row-versus-plain claim come from the
declaration, so the checker receives a constructor that agrees with its own
arguments. That is forced by two settled decisions rather than chosen: design.md#parser-produces-types leaves
no elaborator to repair it afterwards, and design.md#type-parameters's claim that the representation
already works is true only when the constructor is the declared one.

A type annotation is optional on a value binding and is a check, not a
requirement (design.md#rows-are-inferred). When it is absent the binding's type is a variable from the
start, so "optional" does not mean "filled in later" (design.md#parser-produces-types). With `service` and
the fields of a constructor or an error, it is the only place a type is written
by hand.

A standalone `TypeSig` checks the associated binding, whose `ValueDecl` then
has no annotation. Writing both a standalone signature and an inline annotation
for the same binding is an error. A signature and its binding name one value,
not two declarations of different values.

`MainDecl` declares the program's entry point. Its annotation is optional and
checks the inferred type once. Without an annotation, the boundary rule S4 still
applies. The reserved word `main` cannot name an ordinary value or be referenced
as a value, and P17c will not take it either: the reserved-word exception is
granted to the head of P17b and to nothing else, so `let rec main` has no
derivation.

### `let rec` has one type inside its body

```
let rec go = xs -> match xs {
  [] -> 0,
  [h, ...t] -> h + go(t)
}
```

Infer the body's type with `go : t` assumed, then unify that with the type of
the whole binding. The binding's own type is fixed while its body is inferred,
which needs no signature and so composes with design.md#rows-are-inferred. After that, the binding
generalises as any binding does. design.md#let-rec gives the reason.

The alternative forms were rejected for
reasons that belong here rather than in the epic. A dedicated `rec f x = e`
costs more productions and says again what the lambda already says. A
fix-point combinator needs no grammar change at all, but a user who writes
`let rec` is a user this language is for.

Two things the grammar does NOT settle, stated so a later agent does not have to
guess. First, `let rec` is a declaration (P17c), cannot appear inside an
expression, and cannot nest; local non-recursive bindings are P30a. Second,
whether a plain binding that names itself resolves is a checker question, not a
grammar one - section 14 records the derivation that settled it.

## 4. Services and layers

A service declaration names a label and its record surface. An optional `default
name` suffix names a Quill layer that supplies the service when nothing around it
does. The declaration itself says nothing about the host: what the host must pass
is derived from main's R, not written here. For example:

```
service file : { readFile: string -> bytes, sizeOf: bytes -> int }
service logger : { writeLog: string -> unit } default consoleLogger
```

The declaration name is the service label; the record type contains only the
surface, so the label is not written twice. A surface method is read through its
service label, such as `file.readFile(path)`, and the read puts `file` in Effect
R. P43 already parses this as a field selection. During checking, a local value
shadows a service label as it shadows any top-level name; otherwise a declared
service label identifies a service read. This gives service reads an explicit
qualifier without adding a second selection grammar.

A Quill default is an Effect whose R record lists its dependencies and whose A
record provides one or more services. Supply is decided in this order: an enclosing
`provide` first, then the declaration's default, then the host. A builder builds
each default its R holds before its body starts, in dependency order, once per run,
and releases each in reverse order when the body ends: `main` and each `test` do the
same (design.md#memoized-defaults). A default is built also when only an untaken
branch reads its label. Its dependencies can come from host services or other
defaults, built before it the same way. A
`provide` layer of services is an Effect, `Effect<Needs, e, { Provides }>`, and a layer
of a module is a `Layer<Needs, e, Members>` (design.md#layer-type); neither is a
function. The checker wires layer requirements to matching output labels,
orders those layers, and leaves other requirements in R. Explicitly provided
services take precedence over declaration defaults.

What is left in main's R after every `provide` and every default is the HOST
CONTRACT (design.md#host-contract): the labels the embedding program passes when it runs main, each
with the surface its service declaration states. The contract is derived, never
declared, because a declaration cannot know which program it ends up in: a
library's `db` is host-supplied in one application and provided in Quill in
another. The emitter adapts every method of every contract label, and the emitted
`$run` checks before main runs that the host passed them all; a label the host
missed is the embedder's mistake, so the check throws naming every missing label
rather than failing the program in the typed channel (design.md#emitted-compiler-names).
A label nothing supplies and no declaration names is rejected (S18): it has no
surface for the host to pass.

A default layer must have an empty error row. Handle its errors inside the layer
before it becomes a default; otherwise S18 reports the service, layer and error
row and asks that the default handle its errors or the service be supplied with
`provide`. Service method types stay the same whether the service uses a default
or is supplied explicitly.

Inside a scoped `provide` or program `main`, `acquireRelease(acquire, release)`
registers `release(resource, exit)` with the current Scope. A layer can use it while
building its output; the release runs when the enclosing scope ends, in reverse
registration order. The release callback accepts both the resource and the runtime Exit.
`acquireRelease` is an ordinary function and may be passed as a value.

The `default` keyword separates the layer name from the service record, and
omission means no declared default.

## 5. Expressions

```
P30  Expr          ::= Lambda | Let | If | Provide | Block | OpExpr
P30a Let           ::= "let" LocalBinding { "," LocalBinding } "in" Expr
P30b LocalBinding  ::= LowerName "=" Expr
P30c If            ::= "if" Expr "then" Expr "else" Expr
P30d Provide       ::= "provide" Expr "in" Expr
P31  Lambda        ::= ( "(" LowerName { "," LowerName } [ "," ] ")" | "(" ")" | LowerName ) "->" Expr
P33  Match         ::= "match" Expr "{" [ Arm { "," Arm } [ "," ] ] "}"
P34  Arm           ::= Pattern [ "if" Expr ] "->" Expr
P35  DoBlock       ::= "do" "{" [ Step { "," Step } [ "," ] ] "}"
P36  Step          ::= LowerName "<-" Expr | Expr
P35a Block         ::= "{" BlockStep ";" { BlockStep ";" } Expr "}"
P35b BlockStep     ::= "let" LowerName "=" Expr | LowerName "<-" Expr | Expr
P37  OpExpr        ::= PipeExpr
P37i PipeExpr       ::= OrExpr { "|>" Callable Args }
P37j Callable       ::= Atom { FieldAccess }
P37e OrExpr         ::= AndExpr { "or" AndExpr }
P37a AndExpr        ::= NotExpr { "and" NotExpr }
P37b NotExpr        ::= "not" NotExpr | RangeExpr
P37h RangeExpr      ::= CmpExpr [ ".." CmpExpr ]
P37c CmpExpr        ::= AddExpr { CmpOp AddExpr }
P37d CmpOp          ::= "==" | "!=" | "<" | "<=" | ">" | ">="
P37f AddExpr        ::= MulExpr { ("+" | "-" | "++") MulExpr }
P37g MulExpr        ::= Unary { ("*" | "/" | "%") Unary }
P38  Unary          ::= "-" NotExpr | Postfix
P39  Postfix       ::= Atom { Suffix } | DoBlock | Match
P40  Suffix        ::= Args | BracedPayload | FieldAccess
P41  Args          ::= "(" [ Arg { "," Arg } [ "," ] ] ")"
P41a Arg           ::= Expr | "_"
P42  BracedPayload ::= "{" [ PayloadField { "," PayloadField } [ "," ] ] "}"
P43  FieldAccess   ::= "." FieldName
P44  Atom          ::= QualifiedName | LowerName | UpperName | IntLit | FloatLit | StringLit | BoolLit
                      | UnitLit | Paren | Tuple | Record | Block | Array
P45  Paren         ::= "(" Expr ")"
P45a Tuple         ::= "(" Expr "," Expr [ "," Expr ] ")"
P44a Record        ::= "{" ( [ RecordField { "," RecordField } [ "," ] ]
                             | "..." Expr "," RecordField { "," RecordField } [ "," ] ) "}"
P44b RecordField   ::= ( FieldName | UpperName ) ":" Expr | LowerName
P44c BoolLit       ::= "true" | "false"
P52  Array         ::= "[" [ Element { "," Element } [ "," ] ] "]"
P52a Element       ::= Expr | "..." Expr
P46  Pattern       ::= OrPattern
P47  OrPattern     ::= PatternAtom { "|" PatternAtom }
P48  PatternAtom   ::= CtorPattern | LiteralPattern | TypedPattern | "_" | LowerName | ArrayPattern | TuplePattern
P49  CtorPattern   ::= PatternName [ BracedPattern ]
P50  PatternName   ::= QualifiedName | UpperName | "true" | "false"
P53  ArrayPattern  ::= "[" [ ElementPattern { "," ElementPattern } [ "," ] ] "]"
P54  ElementPattern ::= Pattern | RestPattern
P55  RestPattern   ::= "..." ( LowerName | "_" )
P56  BracedPattern ::= "{" [ FieldPattern { "," FieldPattern } [ "," ] ] "}"
P57  FieldPattern  ::= FieldName ":" Pattern | LowerName
P58  LiteralPattern ::= IntLit | FloatLit | StringLit | "-" IntLit | "-" FloatLit
P59  TuplePattern  ::= "(" Pattern "," Pattern [ "," Pattern ] ")"
P60  TypedPattern  ::= ( LowerName | "_" ) ":" SimpleType
```

Expression precedence, tightest first:

| rank | form | assoc |
|---|---|---|
| 1 | suffix: `(...)`, `{...}`, `.f` — P40 | left |
| 2 | unary `-` — P38 | right |
| 3 | `*` `/` `%` — P37g | left |
| 4 | `+` `-` `++` — P37f | left |
| 5 | `==` `!=` `<` `<=` `>` `>=` — P37c | left |
| 6 | `..` range — P37h | — |
| 7 | `not` — P37b | right |
| 8 | `and` — P37a | left |
| 9 | `or` — P37e | left |
| 10 | `|>` pipe — P37i | left |
| 11 | `->` lambda — P31 | right |

The cascade in P37 to P38 *is* the precedence: each level reads its operands
from the level above it, so no row is left to a reader's guess. Comparison does
not chain: `a < b < c` parses as `(a < b) < c`, which is a type error unless the
middle is a `bool`.

`and`, `or` and `not` are the boolean operators (design.md#fact-atoms). `or` binds loosest,
`and` tighter, and `not` tighter still but looser than comparison: `not a == b`
is `not (a == b)`, while `not a and b` is `(not a) and b`. They take `bool`
operands and produce a `bool`. A `-` applies to a `not` expression, so
`- not x` reads as `-(not x)`. They exist for refinement predicates but are
ordinary operators anywhere an expression is written.

`..` is the closed range operator (P37h): `0..n` is a lazy sequence of ints
`0` to `n-1`, a value of the sequence type, whose only consumer is `Seq.fold`
(design.md#range-folds). It binds looser than comparison and tighter than
`not`, so `0..n+1` is `0..(n+1)` and `1+2..n` is `(1+2)..n`. The sequence is
half-open: the upper bound is excluded, which is the shape an array index
range wants. A second `..` does not chain.

The pipe `x |> f(a)` is `f(x, a)` (P37i): it puts the expression on its left as
the first argument of the call on its right, and `x |> f(a, _)` puts it where the
`_` is (design.md#pipe). The pipe binds looser than every binary operator, so
`a + b |> f(c)` is `f(a + b, c)`, and tighter than a lambda, so
`x -> x |> f(a)` is `x -> (x |> f(a))`. Its right side is one call `f(args)`
where `f` is a name or a field access (P37j); a bare name such as `x |> f` is a
syntax error. The parser rewrites the pipe to a plain call, so it costs nothing.

A do block (P35) and a match (P33) end in a brace, so each is a Postfix (P39) and an
operand of `|>` and of every binary operator: `do { ... } |> f()`, `do { ... } == x`,
`match x { ... } |> f()` and `match x { ... } + 1` need no parentheses. Neither takes a
suffix, so `do { ... }(x)` needs `(do { ... })(x)`. An `if` is not an operand: its
`else` branch reads to the end of the expression, so `if c then a else b |> f()` is
`if c then a else (b |> f())`.

A call supplies every parameter in one suffix: `f(a, b)`. A space before `(` does
not change the call, so `f (x)` is `f(x)`. A space before `{` does not change a
braced payload either, so `C { x: 1 }` is the payload `C{x: 1}`; the parser
accepts the spaced form and the checker refuses a payload on a non-constructor.
A suffix chains left to right, so
`f(a)(b).x` is `((f(a))(b)).x`; this calls a function returned by the first call.
Parenthesise a lambda, match or do argument: `f(x -> y)`, `f(match x { ... })`,
`f(do { ... })`. A function with no parameters takes one unit argument and uses
`f()`.

A `_` as a call argument is a capture (P41a): `f(a, _)` is the lambda
`y -> f(a, y)` (design.md#capture). A capture holds one `_`, written directly in
the argument list; a second `_` in one call is a syntax error, and a `_` anywhere
else in an expression is a syntax error. `f(g(_))` captures `g`, giving
`f(y -> g(y))`. In a pipe the `_` is the pipe's left side, so `x |> f(a, _)` is
`f(a, x)` and no lambda is built.

Prior art: [Haskell 2010, section 3.3](https://www.haskell.org/onlinereport/haskell2010/haskellch3.html)
describes the negative-argument trap. Quill retains its tighter unary precedence
relative to multiplication. [Section 2.7](https://www.haskell.org/onlinereport/haskell2010/haskellch2.html#sect2.7)
supplies the offside model used for error recovery; Quill uses indentation
only to find a later declaration head during recovery, without inserting
layout braces and semicolons. Declaration recovery uses declaration-head lookahead.
[GHC BlockArguments](https://ghc.gitlab.haskell.org/ghc/doc/users_guide/exts/block_arguments.html)
documents the extension that permits bare block arguments; Quill follows the
base grammar's parenthesis requirement.

`let a = e, b = f(a) in body` evaluates bindings in order, so `b` sees `a`.
Local bindings are monomorphic: uses share the one inferred type. The choice
follows Vytiniotis, Peyton Jones and Schrijvers, ["Let should not be generalised"](https://doi.org/10.1145/1708016.1708023)
(TLDI 2010); it keeps local inference predictable and avoids introducing
polymorphic schemes for every expression scope. A local value does not carry a
protocol constraint (design.md#bare-method-binding), just as a top-level value binding does not.

`if condition then yes else no` requires a bool condition and both branches;
the branches of one type give that type, and branches of different types give
their union (design.md#union-joins). It is always an expression. Pure conditions emit
as JavaScript ternaries, and effectful conditions select between effect values.
The `in`, `if`, `then`, and `else` tokens are reserved words. A call's arguments
end before these tokens, so `let x = f(a) in g(x)` and `if p(x) then f(a) else g(b)`
parse without parentheses around calls.

P44 includes record literals and semicolon blocks, and otherwise consists of
leaf tokens plus `Paren`; `do` and `match` are not in it. So a suffix applies to
a name, a literal, a block, or a parenthesised expression: a `lambda`, a `do`
block, and a `match` need parentheses before a suffix. `f(match x { ... })` is fine, because P41 takes a whole `Expr`. So is
`(match x { ... }).y`, and `match x { ... }.y` is not. A match is still an
operand of a binary operator (P39): `1 + match x { ... }` is `1 + (match x { ... })`.

Records are structural values: `{ x: 1, y }` is a plain object and `{}` is the
empty record. Braces in type position always denote a record type of value kind,
with its shape as a row. Only the tail after `|` has row kind. Effect's first
parameter is this same record type: the requirements are the record supplied
by `provide` (design.md#braces-are-records).
Field expressions run in source order. Their object keys emit in sorted label
order. An update `{ ...base, x: "new" }` requires every updated label to exist;
it may change that field's type and leaves the row tail intact. Closed updates
emit an explicit literal in sorted order, reading preserved fields from `base`;
an open row emits `{ ...base, ...updates }` because its full field set is not
known at the call site.

An array literal (P52) is a plain JavaScript array: `[1, 2, 3]` is `[1, 2, 3]` and
`[]` is `[]`. Every element has one type, so a string beside an int has no
element type the literal could build and the file does not compile. The type is
`Array<a>`, an ordinary applied type, so `xs : Array<int> = [1, 2]` states it and
an empty literal takes the element type from its annotation.

A tuple (P45a) holds two or three values by position: `(1, "one")` is a value,
`(int, string)` its type (P23b), and `(p, q)` a match pattern (P59). A tuple of
four or more is refused with a message that says to use a record (design.md#tuples). A
tuple emits as a JavaScript array and compares structurally. The comma is what
sets a tuple apart from the forms its parentheses already held: `(x)` stays a
parenthesised expression and `()` stays unit, and `(x, y) -> e` is a lambda of
two parameters because the parser reads past the closing parenthesis for the
`->`. The same lookahead holds in a type: `(int, string) -> T` is a function of
two parameters, `((int, string)) -> T` a function of one tuple parameter, and
`(int, string)` alone a tuple type.

Array literals are expressions in argument lists: `f([1, 2])`. `xs[0]` is not
an application and not an index (design.md#no-index-syntax).

`f()` and `f(())` are the same call. There is no zero-argument function; a
`unit` argument may be left out, and `io.getName : unit -> string` is called
`io.getName()`.

## 6. Sequential blocks

Braces with a semicolon at their own brace level form a block expression. A
block has one or more steps and a final result expression:

```
describe = n -> {
  let doubled = n * 2;
  doubled + 1
}
```

A step can bind a pure value with `let`, bind a Monad value with `<-`, or
evaluate an expression and discard its value. The final expression gives the
block's result. A pure block has the final expression's type. If a block
sequences a Monad value, it has that Monad's type constructor applied to the
result type. A final value of that Monad is returned directly; a pure result is
lifted with `Monad.of`. Effect blocks keep their composed requirement and error
rows. Braces without a top-level semicolon remain records, including `{}` and
`{ answer: 42 }`.

`Block` is an expression, so it can appear in a call argument, a branch, or a
record field. A semicolon inside a nested brace group does not select the outer
brace as a block.

### `do` blocks

`do` remains a comma-separated form for programs that use it. Its steps now
sequence any Monad, with no generator object, iteration protocol, or `yield`
delegation operator.

```
title = do {
  name <- io.getName(),
  n <- count.countChars(name),
  render.describe(name, n)
}
```

A step is either a bind, `name <- expr`, or a bare Monad-valued expression whose
result is discarded. The block returns the final Monad value. There is no
`return`: nothing
else in the language returns explicitly, and a second way to end a block would be
a second thing to check.

Every `do` step must be a Monad value (S10). A pure step belongs in a
semicolon block. A `do` block returns the final Monad value.

## 7. `match`

`match` is the only control flow and the only pattern form (design.md#exhaustiveness).

```
area = shape ->
  match shape {
    Circle { radius: r } -> 3.14159 * r * r,
    Square { side: s } -> s * s,
    Rect { width: w, height: h } -> w * h
  }
```

A match has two rules, and they differ because its scrutinee differs.

**On a value.** The scrutinee may have a closed ADT type, a boolean, an integer,
a float, a string, an Array, a tuple, or a value union (S3). Its arms must cover every value of the
scrutinee (S1). A constructor pattern covers its constructor, and nested field
patterns constrain that constructor's fields. An array pattern covers the
lengths and element patterns it states. A literal pattern uses equality with
that literal. A binding name and `_` match any value. Integer and string domains
are open, as is the float domain; these matches need a binding or wildcard arm
unless their type is a closed ADT or boolean.

```quill
area = shape -> match shape {
  Circle { radius: r } -> 3.14159 * r * r,
  Square { side: s } -> s * s,
  Rect { bounds: Box { width: w, height: h } } -> w * h,
  _ -> 0.0
}

classify = value -> match value {
  0 -> "zero",
  1 | 2 if value > 0 -> "small positive",
  _ -> "other"
}
```

An or-pattern binds the same names, with the same types, in every alternative.
A guard must have type `bool` and must be pure. The compiler checks a guard
after its pattern matches. If the guard is false, the next arm runs. Guards do
not contribute to exhaustiveness, because a guard can fail for any value that
reaches it. A float literal uses IEEE equality, the same rule as float `==`:
positive and negative zero match the same literal, and no literal matches NaN.
A float match therefore needs a binding or wildcard arm to cover NaN.

A nullary ADT such as `Stage` uses constructor patterns such as `Load`. A quoted
string pattern matches a `string` scrutinee. It does not replace the constructor
pattern for a nullary ADT.

**On a value union.** A scrutinee of a union type such as `(int | string)` is a value
of one of its cases (design.md#union-narrowing). A constructor, literal or array
pattern matches its own case. A typed pattern (P60), `n : int`, matches the whole case
of its type and binds the value at that type; `_ : int` binds nothing. A typed pattern
is valid only where the scrutinee is a union. Its type must be a case with a run-time
test, and it names no type variable.

```quill
format : (int | string) -> string = v -> match v {
  n : int -> "a number",
  s : string -> s
}
```

The arms cover a union when they cover each of its cases. A union with a closed row
has a finite set of cases. A union whose tail is a declared type variable can hold
more, so the match needs a binding or `_` arm. A union whose tail is still open to
inference is closed by a match with no binding or `_` arm: the match fixes the cases.

P60 reads a SimpleType (P23), not a Type, after `:`. A SimpleType has no arrow, no
bare union and no `where`, so each token that can follow a pattern ends it: in
`n : int -> e` the arrow is the arm's, in `n : int | m : float` the bar separates
alternatives, in `n : int if g -> e` the guard begins, and in `[n : int, ...r]` or
`(n : int, s)` the comma ends the element. In a field pattern `{ value: n : int }`
the first colon is the field's (P57), and the pattern after it is the typed pattern.
A union in a typed pattern is written in parentheses, as a SimpleType writes it.

**On an Effect.** The scrutinee is an Effect, the arm bodies must be Effects, and
the result's error row is the union of the arms' error rows (S2). Handling one
tag of two is not an error, it is the point:

```
partial = match load("in.txt") {
  ParseError { message: m } -> ok(m)
}
```

`partial : Effect<..., NoSuchFile, string>`. The handled tag is gone from the row
and the other is still there, visible in the type, waiting to be handled further
up. An Effect match handles whole error tags. A guard, literal test, or nested
field test cannot remove only some values of an error type from its row, so those
patterns are invalid on an Effect. A binding name or `_` handles every remaining
error tag. An or-pattern may combine whole error tags.

An Effect match may handle only complete error tags. A value match may also
handle primitive literal values and array shapes. A record remains unmatchable;
use field access for it (S3).

A field pattern (P57) may bind a name, contain another pattern, or stand as a bare
name that binds the field under its own name, and may name
any subset of a constructor's fields; the rest are ignored (S6). Exhaustiveness
is per constructor, so leaving a field unbound cannot hide a case.

### Array patterns

An array pattern (P53) states a shape of the scrutinee by its length. `[]` is
length zero, `[x]` is length one, and `[x, y]` is length two: each is a length
check and an index, so it costs the same whatever the array holds. A rest element
(P55) states its own length and everything above it, so `[x, ...rest]` matches
every array of one element or more. `rest` is a copy of the elements from its own
index on, and `..._` states the shape without binding anything. The copy is made
where the arm reads `rest` and nowhere else: a binding no arm reads is a copy of
an array for nothing.

```
label = xs -> match xs {
  [] -> "empty",
  [x] -> "one",
  [x, y, ...rest] -> "two or more"
}
```

An element pattern (P54) is any pattern or a rest pattern. A nested array
pattern matches an array element: `[[a, b], ...rest]` reads the first pair and
leaves the rest. Literal and constructor patterns also match at any element
position.

An element pattern that is a constructor does not cover its whole length, so S1
decides length and element together. A name element covers its own element and
nothing else, so `[a, true]` leaves every pair whose second element holds false:
`non-exhaustive match: missing [_, false]`, where `_` is the element the name
leaves open.

```
pick = xs -> match xs {
  [] -> 0,
  [None] -> 1,
  [Some { value: v }] -> v,
  [x, y, ...rest] -> 2
}
```

Every array is one of these four: empty, one holding a None, one holding a Some,
or two or more. Drop the `[None]` arm and the match is refused, and the witness
names the value that is left over: `non-exhaustive match: missing [None]`. A rest
pattern covers every length above its own count. A later arm that adds no value
is unreachable. A nested array pattern constrains the element's own length: to
cover an array of arrays, the inner array needs its own rest, or a one-element
outer array holding an inner array of three matches nothing.

A match with more than one gap names one of them, and it names a gap in a case an
arm already states before a gap in a case no arm states. So `[]`, `[a]`,
`[true, true]`, `[false, b]` and a rest arm are reported as `missing [true,
false]`: the pair is the nearest miss in a column the match already talks about,
where a length nothing states would send the reader further afield.

S1 applies Maranget's usefulness algorithm to nested patterns, literals, arrays,
guards, and or-patterns. It reports one missing witness for a non-exhaustive
match. It ignores guarded arms when it decides coverage, and it rejects an arm
when every alternative is covered by earlier unguarded arms. See
[the exhaustiveness decision](design.md#exhaustiveness) for the float and
Effect-match rules.

## 8. Finalizing a program

A file that declares `main` is a program. A file that does not is a fragment, and
only a program is checked at the boundary.

```
-- excerpt; the full file is example (g)
main = do {
  raw <- file.readFile("in.txt"),
  line <- parse(raw),
  out.printLine(line.text)
}
```

That file does not compile. `main`'s error row is `(NoSuchFile | ParseError)` and
the rule is that a program's error row is empty (S4). One line of reason: the
`parse` step can fail, so the program would leave the typed world carrying a
typed error it never handled.

Handled, the same program compiles:

```
main = do {
  raw <- file.readFile("in.txt"),
  line <- match parse(raw) {
    ParseError { message: m } -> ok(Line { number: 0, text: m }),
    NoSuchFile { path: p } -> ok(Line { number: 0, text: p })
  },
  out.printLine(line.text)
}
```

Now `main : Effect<{ file: { readFile: (string -> string) }, out: { printLine: (string -> unit) } }, never, unit>`. Each requirement is supplied
by an enclosing provide, by the service's own default, or by the host contract. The error row is the
programmer's, and in this grammar there is exactly one way to empty it: handle every tag. A builtin that
moved a tag to the defect channel would also satisfy S4, and section 13 says why
this grammar does not have one.

What no program can do either way is hand an open `E` to something that returns a
bare value. That is the escape Effect v4 has at its boundary: its promise runner
is `<A, E>(effect: Effect<A, E>) => Promise<A>` (Effect.ts:9030), so `E` is
unconstrained at the exact point where it is about to be erased, and a failure
leaves the type system as a `Promise` rejection. S4 is the rule that says no such
function is written here.

## 10. Builtins

The compiler reads the fixed, embedded core module from `internal/syntax/core.quill`
before it reads a program's declarations. The checker resolves core names to that
module's declaration identities.

P51 is the compiler's fixed, embedded core module, `internal/syntax/core.quill`.

`Option` and `Result` are not builtins. The prelude declares them, and a file gets them
with `import "quill/prelude"`:

```quill
import "quill/prelude"

first : (Array<int>) -> Option<int>
first = xs -> Array.get(xs, 0)
```

Without the import, the checker reports `S11: type Option is undeclared`. The import
also brings the `Option` functions (`getOrElse`, `orFail`, `map`, `andThen`, `isSome`, `isNone`),
the `Result` type with its Functor and Monad instances, and the members whose type
names `Option`: `Array.get`, `Array.head`, `String.head`, `Int.parse`, `Int.fromFloat`
and `Float.parse`.

| name | type | note |
|---|---|---|
| `core.quill` | the fixed core declarations | embedded by the compiler; names resolve by declaration identity |
| `ok` | `a -> Effect<never, never, a>` | lifts a value |
| `err` | no first-class type | a direct call infers the typed failure from its argument |
| `expect` | no first-class type | `expect(c)` with `c: bool` has type `Effect<never, ExpectFailed, unit>`; see S25 |
| `Option.orFail` | `(Option<a>, e) -> Effect<never, e, a>` | Some gives `ok(value)`, None gives `err(failure)`; the failure is a value union, so its tag joins the error row |
| `+` `-` `*` | `(int, int) -> int` and `(float, float) -> float` | |
| `/` `%` | `(int, int) -> int` and `(float, float) -> float` | int demands `b != 0` (design.md#int-division) |
| `++` | `(string, string) -> string` | |
| `==` `!=` | `(a, a) -> bool` | structural data equality; Ref cells compare by identity |
| `<` `<=` `>` `>=` | on `int`, `float` and `string` | through the `Ord` protocol (design.md#ord); strings compare by UTF-16 code unit |
| `String.length` | `string -> int` | |
| `String.contains` | `(s: string, part: string) -> bool` | |
| `String.startsWith` | `(s: string, prefix: string) -> bool` | |
| `String.take` | `(s: string, n: int) -> string requires n >= 0` | |
| `String.drop` | `(s: string, n: int) -> string requires n >= 0` | |
| `String.dropEnd` | `(s: string, n: int) -> string requires n >= 0` | |
| `String.chars` | `string -> Array<string>` | counts UTF-16 code units (design.md#string-operations) |
| `String.lines` | `string -> Array<string>` | the newline that ends the last line is dropped |
| `String.words` | `string -> Array<string>` | cuts at runs of whitespace and drops empty words |
| `String.split` | `(s: string, separator: string) -> Array<string>` | |
| `String.join` | `(parts: Array<string>, separator: string) -> string` | |
| `String.repeat` | `(s: string, n: int) -> string requires n >= 0` | |
| `String.padStart` | `(s: string, n: int, fill: string) -> string requires n >= 0` | pads and never cuts |
| `String.padEnd` | `(s: string, n: int, fill: string) -> string requires n >= 0` | pads and never cuts |
| `String.trim` | `string -> string` | |
| `String.toUpper` | `string -> string` | |
| `String.replace` | `(s: string, from: string, to: string) -> string` | replaces every occurrence |
| `Int.max` | `(a: int, b: int) -> int` | |
| `Int.min` | `(a: int, b: int) -> int` | |
| `Int.isNumeral` | `string -> bool` | an optional minus, then decimal digits, within the safe-integer range (design.md#int-parse) |
| `Int.fromNumeral` | `(s: string) -> int requires Int.isNumeral(s)` | the checker proves the precondition, e.g. by a `match` on `Int.isNumeral(s)` |
| `Int.toFloat` | `int -> float` | exact (design.md#float-int-conversion) |
| `Int.toString` | `int -> string` | the decimal numeral, with a minus when negative; the inverse of `Int.fromNumeral` |
| `bool` | `true` or `false` | an ADT with two nullary constructors, so it is matchable |

`bool` being a two-constructor ADT is why the language has no `if`: branching is
a `match` on `true` and `false`, and the exhaustiveness rule applies unchanged.

### Data maps

`Map<k,v>` is a mutable table with a typed key and value. `Map` uses the same
reserved-upper-name parsing as `Ref`. It adds no expression production.

| Operation | Type |
|---|---|
| `Map.new` | `unit -> Map<k,v>` |
| `Map.has` | `(Map<k,v>, k) -> bool` |
| `Map.get` | `(Map<k,v>, k, v) -> v` |
| `Map.set` | `(Map<k,v>, k, v) -> unit` |
| `Map.keys` | `Map<k,v> -> Array<k>` |
| `Map.entries` | `Map<k,v> -> Array<(k, v)>` |

`Map.keys` and `Map.entries` list in the order the keys were first inserted, as `Map.values`
does: `Map.set` on an existing key keeps its place, a removed key leaves, and a key set
again after a remove goes last. Each returns a new array, so a later `Map.set` does not
change it.

The last argument of `Map.get` is the fallback for an absent key. A stored zero,
false, or unit value is present. `Map.set` replaces an equal key's value.
Calls use one parameter list. Operations can be passed as values. A `Ref<Map<k,v>>`
can hold a map.

```quill
table : Map<int,string> = Map.new(())
write = Map.set(table, 7, "found")
answer = Map.get(table, 7, "absent")
```

Keys are data values, not quoted language types or printed text. Constructor
tags and immutable fields compare structurally. Field order does not matter.
Ref cells compare by identity, including when their contents contain a cycle.
Mutation of a cell does not change its hash or its key equality. `==` and `!=`
use this same data rule. Compiler type equality in `internal/types.Equal` is a
separate operation and does not change.

Hashing walks the key iteratively and stops at Ref cells. The table uses hash
buckets and checks equality within a collision bucket. For a bounded-size key,
lookup takes expected constant time as the table grows. Hashing costs time
proportional to the key's data size, plus sorting record fields. Collisions can
increase lookup cost; this is not a worst-case constant-time guarantee.

The runtime snapshots immutable fields on insertion and retains Ref identities.
It never calls a printer. Numbers use the JavaScript numeric model. Negative zero
equals zero; NaN equals NaN for data equality and map keys. Functions, effects,
maps used as keys, and data cycles without Ref cells are outside the key domain.
The current type checker enforces the key and value types, but does not yet
express this data-domain constraint on polymorphic types. The runtime rejects
unsupported keys rather than assign them an unstable identity. Host code must
supply plain data, with Ref cells created by the runtime.

Inferred bindings use a value restriction (decision: checker). After inference,
the checker resolves a binding's type and scans it recursively through function
arguments and results, constructor arguments, and row members. If it contains an
application of the reserved `Ref` or `Map` constructor, every global use shares
the binding's type variables instead of receiving fresh ones. The rule is based
on the inferred type, not the syntax of the expression, so aliases and functions
whose types contain `Ref` or `Map` are covered as well. An unannotated
`table = Map.new(())` therefore cannot be written with integer values and read
with string values. An inferred Ref has the same stability. Ordinary pure
bindings retain the existing per-use instantiation. Users pay by losing
multi-type reuse for a binding whose type contains a mutable value; separate
bindings can hold values at separate types. An unresolved forward reference keeps its placeholder shared until the binding
is inferred, so a use before the declaration constrains the eventual mutable
value too. Imported bindings use the same resolved-type rule. The checker
regression tests pin both mutable constructors, a mutable type inside a function
type, the forward-reference case, and the pure case.

This map does not add iteration. The sequence type is `Array<a>`, and its
builtin fold and map are the iteration (design.md#arrays, design.md#range-folds).

### Pure recursion and the effect trampoline

Pure Quill calls are lowered through the runtime's existing FlatMap/Succeed
trampoline (the same step/park path host calls already use). There is no source
annotation and no second runtime: every fully applied pure call is one fiber
step, including non-tail calls with work pending after the recursive return.
Call-free trees (literals, names, operators, constructs) stay in one Succeed so
the cost is a step per call, not a step per operator.

Measured under that emit: non-tail pure recursion at depth 5000 completes;
`deepType(20000)` builds in about 41ms; the unifier oracle's shared-subterms
(depth 500) and deep-chain (depth 2000) cases pass at full size. The
pathological oracle case (depth 20000 plus 2000 bindings) no longer stack-
overflows, but exceeds the harness's 60-second Node deadline under per-call
trampoline cost when occurs-check walks repeat on the deep type. Effect order
around trampolined pure calls is preserved (interleave test in `internal/emit`).

### `Array`

`Array<a>` is the sequence type: a JavaScript array, immutable from Quill (design.md#arrays).
It is in scope in every module, so a file that declares `Array` reports S7. It has
no constructor, because its values are built by the array literal (P52) and by the
four functions below; a constructor would claim a shape no value has.

An array literal element is an expression or `...` followed by an expression.
The spread expression must have type `Array<a>` for the literal's element type
`a`. `[...xs]` copies `xs`, `[x, ...xs]` prepends, `[...xs, x]` appends, and
`[...a, ...b]` concatenates. JavaScript array spread copies in O(n).

| Operation | Type | note |
|---|---|---|
| `Array.fold` | `(Array<a>, b, (b, a) -> b) -> b` | the left fold; compiles to a JavaScript loop, so its stack use does not grow with the array |
| `Array.map` | `(Array<a>, a -> b) -> Array<b>` | a new array; nothing is changed in place |
| `Array.sort` | `(Array<a>, (a, a) -> int) -> Array<a>` | a new array; the comparator's sign orders (negative puts the first argument first, positive the second), and zero keeps input order because the sort is stable |
| `Array.zip` | `(Array<a>, Array<b>) -> Array<(a, b)>` | pairs element i with element i, up to the shorter length |
| `Array.length` | `Array<a> -> int` | |
| `Array.at` | `(xs: Array<a>, i: int) -> a requires 0 <= i and i < Array.length(xs)` | the checker proves the bound, so no `Option` and no run-time test |
| `Array.flatMap` | `(Array<a>, (a, int) -> Array<b>) -> Array<b>` | the callback also receives the index |
| `Array.get` | `(Array<a>, int) -> Option<a>` | `None` for an index below zero or at the length; from `quill/prelude` |
| `Array.head` | `Array<a> -> Option<a>` | `None` for an empty array; from `quill/prelude` |

They take the data first. There is no index syntax (design.md#no-index-syntax): reading an
element is a match over `Array.get`, or one of the two pattern forms above, which
reads an element without a bounds check.

### `Unknown` and `JsError`

Two more names are in scope in every module, and both belong to the FFI rather than
to a module's own declarations.

`Unknown` stands for any value from the host: what `JSON.parse` returns, what an
untyped import hands over, and what a foreign member's declared `Unknown` accepts.
It is declared the way it is used, as an opaque host type with no constructor:

```
import foreign js global { type Unknown }
```

So it goes in scope through P19d, a file that declares `Unknown` reports S7, and a
program cannot build a value of it - which is the point, because only the host can
produce one.

`JsError` is core's error tag for the host's one failure channel:

```
error JsError { name: string, message: string, stack: string, original: Unknown }
```

It is a tag rather than a plain record because it has to sit in an E row: that is
what makes a foreign throw a typed failure the program can handle instead of a
defect it cannot (see the foreign declarations section). Its four fields are the
ones the JavaScript runtime already builds, so a captured throw crosses as data.

## 11. Static rules

```
S1   A match whose scrutinee is a value covers every value of its type, or the
     file does not compile. An arm that matches no value the arms above it leave
     is refused as unreachable, because it cannot change what the match computes.
     Both are one question - is there a value of the scrutinee's type that the
     arms above do not match? - asked once per arm and once with no arm in hand.
     Maranget's usefulness algorithm decides the value patterns. Guarded arms
     do not add coverage. Float literals use numeric equality, so no literal
     covers NaN. A non-exhaustive match reports one witness as a pattern.
S2   A match whose scrutinee is an Effect produces the union of its arms' error
     rows. Unhandled tags remain in the result. Partial handling is not an error.
S3   A value match scrutinee has a closed ADT type, bool, int, float, string, Array,
     tuple or value union type. An Effect match scrutinee has an Effect type. A record is not
     matchable.
S4   If a file declares main, its type is an Effect whose error row is empty. Each
     requirement is supplied by a surrounding provide, by the module's own
     default, or by the host contract. A default's build error is in this E
     (design.md#build-failure).
S5   Every pattern is an inhabitant of the scrutinee's type. An Effect arm must
     handle whole error tags. A binding name or `_` handles every remaining tag;
     nested field tests, literals, and guards are invalid.
S6   A field pattern may contain another pattern and may match any subset of a
     constructor's fields. The rest are ignored. Every or-pattern alternative
     binds the same names at the same types.
S7   Types, constructors, values, and service names share one flat namespace per
     file. A type and a constructor of its own may share a name; no other pair
     may. A duplicate name is an error; local values shadow top-level names.
     A namespace (P19p) may share a name with a type, an alias, a constructor
     or an error, which have no members. One named like a protocol or a value
     of record type, which have members (`Sized.size`,
     `String.length`, `Option.map`, `Port.check`), is an error, and so is one
     namespace for two modules or two namespaces for one module. Its
     qualified names (P2a) are keys of their own and shadow nothing.
S8   Field access applies to a record value and to a single-constructor ADT
     value. Not to a multi-constructor ADT.
S9   A service declaration's type is a closed record of function methods. Its
     declaration name is the service label; service labels are unique.
S10  Every step expression in a do block is a Monad value.
S10a In a semicolon block, `let` binds a pure value, `<-` binds a Monad value, and a
     bare step discards either a pure value or a Monad value. The final
     expression supplies the result value. When the block sequences a Monad,
     a pure result is lifted with Monad.of and a result of the same Monad is
     returned directly. Effect blocks retain composed requirement and error rows.
S11  The head of a type application is a declared name: a reserved type, a type
     declared by P14 or P14i, a tag declared by P16, or a type declared by a P19g foreign
     member. An undeclared name is an error.
     An application supplies exactly as many arguments as the head declares, and
     each argument has the row-or-plain kind that head declares. A parameter of a
     P14 declaration is a plain type, so a row where one is expected is the
     mistake this rule cannot catch early. A foreign signature is checked like any
     other written type, so a type name a program never declared is refused there
     too.
S12  No label appears twice in one braced set or one parenthesised union, no
     name appears twice in one P14a parameter list, no name is bound twice by
     one pattern, and no row tail is bound to a row holding a label it lacks.
     P25, P26 and P14a each denote a scope of
     distinct names, and a set has no repeated element. One name stands for one
     value, so a pattern that binds it twice states two values under one name.
     The row-tail half is why
     the rest is a check: binding a row variable to a row that already holds one
     of its labels is how a row gets two entries under one name. The parser
     retains every member of all three; the checker rejects the repetition.
S13  A parenthesised union contains named cases and at most one row variable.
     In a `*` slot its cases are admissible value-union cases and none is a plain
     type variable (design.md#value-unions).     The parser retains every member; the checker rejects a union that violates
     this rule before constructing its type value.
S14  The module import graph is a DAG. An import cycle is rejected.
S15  Every name in a braced ImportDecl refers to a `pub` declaration of the target
     module. A name that is missing or not `pub` is rejected. An ImportDecl
     without braces brings only the target's `pub` names. A name that two such
     imports bring at different identities is unbound, and a use of it is
     rejected. A qualified name `Ns.name` refers to a `pub` declaration of the
     module imported as `Ns`; a member that is missing or not `pub` is rejected,
     and the report quotes the import's path. A module written in R, in a record
     type key or in a record literal key (P24a, P21, P25a, P44b) is a namespace of
     the file whose module has members; any other is rejected, and the report
     quotes the import's path when the namespace names a module with no members
     (design.md#module-label). A namespace alone as a type outside R
     is its resource module's members (design.md#layer-type); for a module with no
     members it is rejected (S11). A namespace alone as a value of a resource module reads the
     provided module: its type is an Effect whose R is the label and whose value
     is the surface (design.md#build-captures). `Ns.layer` is the module's default
     layer, and it is rejected for a module that has no default (S11); any other
     namespace alone as a value is rejected (S11). `Self` (P19s) in those keys is this file's own module, and
     it is accepted only when the module has members. A member whose value reads a
     value whose signature writes `Self`, or a value over the label (S36), is
     rejected, because the surface it reads would hold it.
S16  An import path is a StringLit resolved relative to the directory of the
     importing file's path. The module's identity is that resolved path. There
     is no declared module name distinct from the path.
S17  A strict value-initialization cycle is rejected.
S18  `provide` requires a closed record of layers. A lower-case key's layer is an
     Effect with a closed R record of service dependencies and a closed, non-empty
     A record of provided services. A capital key's layer is a `Layer<R, E, A>`
     whose A is the members it gives (design.md#layer-type). Dependencies on services in the layer record create
     graph edges; the graph must be acyclic and layers build in dependency order.
     Matching services are removed from the provided Effect's R after types
     unify. Other R requirements remain, and what remains in main's R and needs
     the host is the host contract (section 4). A lower-case key names a layer of
     services, which supplies each label its A record holds; a module there is
     rejected, with the capital key to write. A capital key (P44b) names the module
     label it supplies, and its value is a Layer, such as `Ns.layer`, the default
     layer of the module `Ns`, or one that `succeed` or `effect` from `quill/layer`
     makes. A namespace alone is a read of the provided module, an Effect, so it
     does not unify with a Layer, also as the argument of `fresh` or `lazy`, and the
     message names `Ns.layer`. The Layer's A has every member of the label's
     surface, each at least as general, and may have more. Keys whose
     values are one layer value, such as one `Ns.layer` or one named layer, build it
     once in each run of the provide and supply each of their labels with it. Two
     layer values are two builds, also when they give one module, as two calls of a
     layer function are. `fresh(l)` from `quill/layer` is a layer that is never
     shared, so each key it is under has a build of its own. `lazy(l)` from
     `quill/layer` accepts only a layer whose E is `never`; it builds `l` at the first
     read of its label, in the provide's scope, and a body that never reads the label
     builds nothing for it (design.md#build-strategies). A build that can fail adds
     its error to the provide's E. A provide builds each layer with its other keys
     in force. A key whose labels neither the body's R nor another key's layer
     names is rejected, and the report names where the label was read instead: in
     the build of a module that the body reads and the provide does not name, or in
     this module's own build (design.md#unread-key). The tail of the body's R
     names no label.
F1   A host member's type holds no Effect, at any position: a result, a parameter, a
     callback, a record field, a returned function, the value of a Promise, or a named
     type's fields. A host member describes a JavaScript value, and Effect is a Quill
     runtime value. A member's final result is never a bare type variable, because a
     caller could instantiate it as a Promise or an Effect; declare the concrete type.
     The members of an `import runtime` block and of the core are the compiler's own
     and are exempt (design.md#runtime-block). A call enters Effect at its use
     (design.md#effect-members).
F2   A host member whose final result is `Promise<a>` stands only in the thunk of
     `promise` or `tryPromise`, by name: binding it, passing it, or applying it in
     part leaves the thunk. The thunk is a position: a lambda nested inside it runs when
     someone calls it, so it is outside.
F3   A host member whose final result is `unit` stands only in the thunk of `sync` or
     `trySync`, on the same terms as F2. A member that changes host state and returns
     a value is not seen by F3; the author wraps its call in `sync`.
S20  A `method` or a `property` member's type is a function, and its domain is
     the receiver it is read through. A type with no arrow names no receiver.
S28  `import runtime` (P19m) binds the compiler's runtime, so only the core and the
     embedded `quill/<name>` modules may write it; a disk copy of a standard library
     file is an ordinary module and is refused. A foreign block cannot name
     `quill/runtime` either. Its members take no marker other than `pure` and no
     `assume`, nothing converts, and a callback is passed unchanged
     (design.md#runtime-block).
S21  A foreign declaration's host is `js`. A host the compiler does not know is
     refused, whatever its members say: the compiler has to know which world a
     declaration is talking about before it can read anything the declaration
     promises. The parser reads any host name, because which hosts exist is a
     fact about the world and not about the shape of a declaration. This host is
     the foreign language; where the program runs is the build host, S29.
S23  An Option in a foreign member's signature is allowed only as the member's own
     RESULT, or as the value of a Promise result. Those are the two positions the
     boundary converts, because those are the two where a host answer is the value
     Quill receives: a declared Option promises that answer may be absent, and the
     boundary reads a host null or undefined as None (design.md#nullable-option). A
     Promise's value converts after it settles. Everywhere else an
     Option crosses as a tagged node where JavaScript has no such shape, or a host
     null arrives where Quill expects a node, and no conversion exists for either.
     A NESTED `Option<Option<a>>` is refused by the same rule, because a host
     answer cannot distinguish "absent" from "a value that is itself absent". That
     is the reason design.md#nullable-option keeps Option tagged rather than a nullable value.
S24  A test declaration's body is an Effect whose value is unit. Its error row E is
     any row, and holds the errors of the builds the test makes. The test is a
     builder: it builds a fresh default for each label in its R whose default
     reaches no host. `quill test` runs each test with no host and grants no
     module, so a label that needs the host and that no `provide` supplies is
     refused at the test, not left to fail when it runs (design.md#test-is-an-effect).
     A test reads its own module as an importer does, so the module's label is one
     more label in its R under the same rule (S38).
S25  `expect(c)` takes one argument, a bool. Its type is Effect<never, ExpectFailed,
     unit>, where ExpectFailed is a core error with one field, `message: string`.
     The message is the source text of c, written `expect(<text>) failed`, so a
     failing test names the claim that broke. `expect` is a call only: a bare
     `expect` with no call is refused. A local binding named `expect` shadows
     the builtin, as it does for `ok` and `err`.
S26  A `rejects "diagnostic" { e }` declaration passes when the checker reports at
     least one diagnostic for the braced code whose message contains the string
     `diagnostic`. A diagnostic counts for the form when the module alone does not
     report it, so a diagnostic at another declaration's span still counts. Otherwise
     it fails, with the message "the code was accepted" when the checker reports
     nothing for the braces, or "got" followed by the messages it did report. The
     braced Expr is checked alone, as a value of the module's scope, and is never
     emitted.
S27  A value-match arm is unreachable when all its alternatives are covered by
     earlier unguarded arms. An alternative already covered by an earlier
     alternative in the same or-pattern is unreachable. Guards do not establish
     coverage for later arms.
S29  A browser build refuses a module that needs a server host (node or bun). A
     module needs one when it declares a foreign import of a `node:` module, or
     when it imports a module that needs one. The diagnostic stands at that
     import, in each module the author wrote, and names the imported module and
     the host. An embedded `quill/<name>` module is not reported itself; the
     import of it is. A server build, the default, accepts every module
     (design.md#server-host).
S30  `pure` (P19q, P19n) may be written only in the core and the embedded
     `quill/<name>` modules, on the same terms as S28: a disk copy of a standard
     library file is an ordinary module and is refused. Every foreign member a user
     module declares is authority, and a function that touches one is a member of
     its module's service (S31, design.md#foreign-is-authority).
S31  An export that touches a foreign member not marked `pure`, or a value of its
     module that does, is a member of its module's service, and a member returns
     an Effect: its type is an Effect, or a function whose final result is one. A
     member of another type is refused at its declaration. A pure export is not
     read (design.md#module-members). A resource module has one label, keyed by its
     identity (S16) and written by the namespace name its file imports it under
     (P19p), so two files that import one module under two names write one label
     (design.md#module-label).
S32  A signature with no value after it is a `pub` member with no default
     (design.md#bodiless-member). A private signature with no value is refused at
     the signature, since nothing could supply it, and it gives no type to an
     imported or core name of the same spelling.
S33  A module's own `main` builds the module's default before its body
     (design.md#memoized-defaults). A module with a `pub` signature and no value has
     no default, so its own `main` may not reach that member, directly or through a
     value of the module. A test reads the label instead, so a `provide` supplies the
     member there (S24).
S35  A top-level value that is not a function, and whose evaluation uses a Ref or a
     Map, calls a foreign member not marked `pure`, or reads a build step (P17i), is
     refused, exported or not (design.md#build-steps). Only a build step makes
     module state, and members reach it: `cell <- ok(Ref.new(0))` and
     `sum <- sync(() -> add(2, 3))`. A top-level do block of type Effect runs none
     of its steps when it is bound, so it is a constant. `pub name <- e` is
     refused by the parser (P17i).
S36  A value that is not a member and reaches a `pub` member of its own module,
     directly or through another such value, is a value over the label: it reads
     those members through the module's own label, so `Self` is in its R
     (design.md#over-label). A build step that reads a value over the label is
     refused, because the build makes that label; a build step calls the members
     directly. A member reads the labels of its calls when it runs, so they are in
     the R of a value over the label too (design.md#build-captures). The module's
     own `main` supplies the label from its build, with the members as they are, so
     the label is not in main's R. A test keeps it (S38).
S37  No module exports a value named `layer`, because `Ns.layer` names a
     module's default layer (design.md#namespace-imports). A module with no member
     is refused too, so `Ns.layer` has one meaning in every module, and a module
     that gains a member does not change what its importers' `Ns.layer` names.
S38  A test reads its own module as an importer does (design.md#test-is-an-effect).
     A call of a `pub` member reads the module's label, as in a value over the
     label (S36), so `Self` is in the test's R, and S24 builds the module's default
     or asks for a `provide`. A test that names a build step (P17i) or a member that
     is not `pub` is refused, because the label holds the `pub` members alone; a
     pure private value is not a member and stays a direct call. `Self.layer`
     (P19s) is the module's default layer, as `Ns.layer` is an imported module's;
     a value outside a test that names it is refused, because the module's values
     are that layer and `main` builds it.
```

S4 is the load-bearing one. It is a check, not a convention, and nothing in the
language can satisfy it by erasing `E`.

## 12. Ambiguities, and how each is settled

| token | uses | how they are kept apart |
|---|---|---|
| `,` | separates elements of every braced list: P18, P25, P33, P35, P41, P56, P19o | one separator everywhere, trailing comma allowed everywhere |
| `;` | separates steps and result in P35a | only a semicolon at the current brace level selects a block; nested groups retain their own delimiters |
| `|` | constructor separator (P14), row tail (P25), union separator (P26, P24a) | P14 sits at declaration level, P25 inside braces, P26 inside parens, P24a only as a type argument, where `,` and `>` delimit it. A `|` beside a `->` in one argument is an error that asks for parentheses |
| `->` | type arrow (P22), lambda (P31), match arm (P34) | by position: inside a type, after a parameter, after a pattern |
| `:` | labelled type (P21), annotation (P13, P17, P17b, P17c), field pattern (P57) | P21 is the only one inside a type, and a record entry *is* a P21 |
| `-` | binary (P37), unary (P38) | by position: at the start of an operand it prefixes |
| `()` | unit literal (P7), empty argument list (P41) | `f()` is one call of one `unit` argument; the bare `()` is a unit value |
| `{` | BracedFields (P18), BracedType (P25), match/do bodies, semicolon Block (P35a), BracedPayload (P42), BracedPattern (P56), import names (P19o), foreign members (P19d) | a semicolon at the current brace level selects Block; otherwise the expression braces form a record. Other braces are selected by the token that opened their declaration or expression |
| `.` | FieldAccess (P43), QualifiedName (P2a), FloatLit (P5) | an UpperName after the dot makes a qualified name; a LowerName after it is field access, which the parser reads as a qualified name when the name before the dot is a namespace the file imports (P19p) |
| `=>` | ConstraintPrefix (P14e) | it is distinct from `->`; parenthesised constraints are recognized only when `)` is followed by `=>`. A one-member parenthesised type without that token remains grouping (design.md#grammar-rules-found-by-derivation/design.md#grammar-rules-found-by-derivation). The prefix belongs to an Annotation or ProtocolMethod signature, not to `Type` itself. |
| `>` | comparison (P37c), type-argument closer (P24) | a comparison is followed by an operand; a closer is followed by a token that continues or ends the type, or by the next declaration's head. Section 2 states the rule for an inline refinement in a type argument. |
| `<-` | bind step (P36, P35b), build step (P17i) | by position: P36 and P35b sit inside a block's braces, P17i at declaration level, where a LowerName followed by `<-` starts the declaration as a LowerName followed by `=` or `:` does |

Two of these are worth a second line. A record entry and a labelled type are the
same production (P21), which is why `{ file: { readFile: string -> bytes } }`
needs no separate record-entries rule. And `-` is decided by position, so the
language has no `-x` literal and no ambiguity about one.

## 13. Not in this grammar

Each of these was reachable and was left out on purpose. A later slice may add
one; a parser must not expect one.

- **No `&&`, `||`, `!`.** A short-circuiting operator over Effects is a
  control-flow construct, and the language has one control-flow construct. Putting
  it in the operator table would put semantics next to precedence. The word
  operators `and`, `or` and `not` (P37a, P38) are pure boolean operators, not
  short-circuiting: they evaluate both sides and take `bool` operands only.
- **No positional payloads.** A constructor has named fields (P18, P19). One
  payload syntax serves ADTs, errors, records, and construction.
- **No type constructors beyond a plain parameterised one.** A `type` declaration
  takes a list of type parameters and its constructors take named fields, and that
  is the whole of what a user can declare about a type. There is no user
  declaration of a type CONSTRUCTOR - no alias, no new arity, no way to write
  `* -> *` - because higher-kinded types exist to abstract over a constructor's
  shape and a capability cannot be abstracted over that way: it is an effect, and
  effects do not duplicate. Two instantiations of one shape-generic function over
  a capability would put two handles on one world, and every row naming it could
  unify with only one. Ordinary parameters are unaffected; see the epic's "A
  CAPABILITY CANNOT BE ABSTRACTED OVER".
- **No variance annotation on a parameter.** Every parameter is invariant. If a
  program needs a container to widen, that is an amendment to P14a and a separate
  decision, not a hole filled here.
- **No module-name declaration distinct from the path.** A module's identity is
  its resolved path (S16). Import syntax names that path; there is no `module Foo`
  form.
- **No alias for one imported name.** P19o binds each listed name as the module
  declares it, and P19p qualifies the whole module (section 23). An alias for one
  name, as in `{ inZone as zoned }`, would be a separate amendment.
- **No moving a typed error to the defect channel.** Effect v4 has it, as
  `Effect<R, E, A> => Effect<R, never, A>` (Effect.ts:3688). It would satisfy S4
  rather than defeat it, because the result still has an empty error row, so it is
  not a hole in the boundary rule. It is a builtin and not syntax, so it is not
  this grammar's to add; a later slice that wants it adds one line to P51.
  Handling every tag in a `match` is not an escape from S4. It is S4.

## 14. Derivation record: capability records, `let rec` and type parameters

Six defects were found in this grammar before a parser existed, and every one was
found by DERIVING an example rather than by reading a production. One was
introduced by the fix for another. A seventh was found later by designing a
program, which is the only method that finds the ones a small fragment cannot.
So each of these was written down first and checked against the grammar as it
stood, before its amendment was applied.

One claim failed, and it was not a claim of any amendment. It was a claim the
amendments were going to be TESTED with, and it is the reason this section
exists.

### Services expose a record surface

**The new shape already derives.** Checked against the shipped parser with no
amendment applied:

    service fileOps : { readFile: string -> bytes, sizeOf: bytes -> int }

parses directly to a record of methods. `fileOps` is the service label supplied
by this declaration; it is not repeated as a record key. This follows design.md#capability-record-surface's
record surface while avoiding the duplicate key in the Effect API that design.md#capability-record-surface
removed.

**Reachability survives the nesting.** `{ file: { a: int } | r }` keeps `r` as the
OUTER row's tail. P21 takes a whole `Type` as a label's value, so the nested
record is consumed before the outer entry list ends and the pipe belongs to the
outer P25. Fixing one property did not break the other here, which is the check
that has broken it twice before.

**Every constraint on a row entry's value was found by SEARCHING for one, not by
reading the production list.** Five places constrained or illustrated the old
one-function entry: S9, the "not expressible in this grammar" limit in section 4,
the worked `main` row in section 8, the design.md#parser-produces-types example in section 2 and the header
example in section 4. No PRODUCTION constrained the value at all, which is why
the search returned five prose sites and zero grammar sites. Reading P21 would
have found none of them, because there is nothing there to find.

**No production change is required, so none was made.** P25 already nests and
P21 already takes any type. Making a new production here would have been the
second dialect the amendment was supposed to avoid.

### `let rec`

**`let rec` introduces no ambiguity.** P12's alternatives are separated by their
first token, and `let rec` is the declaration form. In P30 expression position,
`let` begins the distinct local binding form P30a.

**Reserving the words changes four programs, which is the cost and is worth
naming.** `let` and `rec` were ordinary lowercase names, so all four of these
derived before the amendment and none of them derives now:

    let = 1        value let=int(1)
    x = let        value x=name(let)
    rec = 1        value rec=int(1)
    x = rec        value x=name(rec)

No example file used either word as a name, so nothing in `examples/` moves.

**`let rec main` has no derivation, and did not before either - for the wrong
reason.** Before, `let` lexed as a lowercase name, so P17 ran and then wanted `=`
where `rec` stood: rejected, but by P17's arrow rule rather than by P17c's name
rule. After, P17c requires a `LowerName` and the reserved `main` is not one. Both
reject; only the second rejects for the reason the grammar gives.

**`let rec` cannot nest, so there is no nesting case to extend the termination
corpus with.** P17c's body is a whole P30 expression, not another declaration,
and P11's repetition is read by a loop rather than by recursion, so no number
of `let rec` declarations can reach the depth guard. Local lets are expressions
and may nest in expression position.

### `let bounded`

**P17d introduces no ambiguity, for the reason P17c does.** `let` is already
reserved and already read by exactly two declarations, so P17d is a third reading
of a token the grammar owns. A file cannot say `let bounded` and mean something
else: `bounded` was an ordinary lowercase name, so these two derived before the
amendment and neither derives now:

    bounded = 1        value bounded=int(1)
    x = bounded        value x=name(bounded)

No example file used the word as a name, so nothing in `examples/` moves.

**A bounded binding is a recursive binding and nothing more at the grammar
level.** The checker gives it the same in-body scope as P17c, then checks the
promise; the grammar does not encode "every call inside the group is a saturated
tail call", because that is a fact about a call graph and not about the shape of
one expression. Section 14 records the derivation for `let rec`, and this entry
is the same argument applied to the second word.

### `let stacksafe`

**P17g introduces no ambiguity, for the reason P17d does.** `let` is reserved and
already read by three declarations, so P17g is a fourth reading of a token the grammar
owns. `stacksafe` was an ordinary lowercase name, so these two derived before the
amendment and neither derives now:

    stacksafe = 1        value stacksafe=int(1)
    x = stacksafe        value x=name(stacksafe)

A search of the repository for the word `stacksafe` (`rg -w`, every file outside the
design record and this grammar) found no hit, so nothing in `examples/`, `program/` or
`regress/` moves. The label list of P19k gains `"stacksafe"`, so a record field named
`stacksafe` still parses (`{ stacksafe: true }`), as `{ bounded: true }` does.

**A stacksafe binding is a recursive binding and nothing more at the grammar level.**
The checker gives it the in-body scope of P17c and then checks the marking rules. The
grammar does not encode that every member of a group, or every function on a call path
between marked functions, carries the marker: those are facts about a call graph and not
about the shape of one expression.

### The claim that failed

**A plain binding that names itself IS derivable, and the parser is right to
accept it.** All three of these parsed before the amendment and still do:

    f = x -> f(x)   value f=lambda(x,call(name(f),name(x)))
    f = f           value f=name(f)
    f = g           value f=name(g)

The grammar has no scoping rule. P17 binds a name and P30 derives a body that may
name anything, so a self-reference is not a syntax error and there is no
production that fails to derive it. Reachability and scoping are different
properties, and this grammar has reachability only.

So a test asserting that a `let` which is not `let rec` and references itself is
REJECTED cannot be written, and a parser that rejected it would be enforcing a
semantic rule, which this grammar forbids: a file with a semantic error still
parses. What P17 and P17c distinguish is the FORM, and that is the fact a checker
needs in order to give a recursive body one type (design.md#let-rec) for one binding and not the other.
The two nodes say so, and the checker decides what a self-reference means.

### Type parameters

**The blocker is confirmed, and it fails at one token.** Checked against the
shipped parser before the amendment: `type Box<a> = Box { value: a }` was
rejected at the parameter bracket. The same rejection applied to two parameters,
an empty parameter list, a trailing comma, an UpperName in the parameter list,
and a parameter used in a field. That is what a missing optional production looks
like from the outside.

**P24 was already broken, and design.md#type-parameters made it visible.** `x: Box<int>` parsed before
the amendment because P24 reads `TypeName "<" ... ">"`. But it produced
`Con{Name:"Box", Params:[]} Args:1`: a constructor with zero arguments applied
to one. Unification rejected `Box<int>` with `Box<string>`, and the two
applications did not compare equal.

So adding P14a alone would have produced a language where `Box<int>` did not
typecheck. The fix was to resolve type applications against declarations in the
token stream before parsing the first declaration. P11 puts no order on
declarations, so a use may precede its declaration.

The fix is forced rather than chosen, by two settled decisions: design.md#parser-produces-types leaves no
elaborator to repair it afterwards, and design.md#type-parameters's claim that the representation
already works is true only when the constructor is the declared one. So a type
application carries its declaration's parameters, resolved from the token stream
before the first declaration is parsed.

**Resolution over tokens is safe from the two things that imitate a declaration.**
Checked by lexing: `-- type Ghost<a> = Empty` produces NO tokens, and
`x: "type Ghost<b> = Empty"` produces `LowerName Colon StringLit`. Neither can be
a `type` keyword to a pass over tokens. P11 imposes no order on declarations, so
the resolution must not depend on which declaration comes first, and a use before
its declaration parses.

**P14a cannot be confused with a type application.** P27 is `LowerName`, so
`<a>` derives and `<A>` does not - rejected as "P27 VarName: use LowerName here".
P14a sits immediately after the UpperName of a type declaration and the `=` that
follows separates it from P24's bracket. One token of context decides, which is
the rule P12 and P20 already use.

**What P14a costs nothing on, and where the nesting actually is.** A parameter
list holds names, not types, so it cannot nest and no arity reaches the depth
guard: 2000 declared parameters parse and the last one reaches the application. A
type APPLICATION does nest, through P24 into P20, and 5000 levels parse while
10000 give one `P20 Type` diagnostic. So the nesting case this amendment adds is
the nested application, not the parameter list.

**A repeated parameter name is retained, not rejected.** `type Pair<x,x>` parses.
The same reasoning as a repeated row label applies: P14a denotes a scope of
distinct names, S12 says so, and a parser that enforced it would be a parser
enforcing a static rule.

**A bug this amendment introduced, caught by two tests written for something
else.** Giving an undeclared name one invented parameter per argument also
overwrote `Effect` with a bare `NewCon("Effect")` of three unnamed parameters,
because `Effect` was not in the declaration table either. Two existing tests went
red at once - the one asserting constructor metadata and the one asserting an
annotated `main` - and the fix was to treat a reserved type as a real
constructor, which it is. Recorded because the second bug is the kind that only
appears when a new code path writes a value another component already owns.

## 15. Derivation record: modules (import and pub)

Checked before relying on the amendment, against the grammar as it stood (no
`import`, no `pub`, section 13 still said modules were out of scope).

### Import syntax chosen

```
import "lib.quill" { load, Point }
```

Rejected alternatives, and why:

- `from "lib.quill" import load` — needs a second reserved word `from`, and
  puts the path in the middle; P12's first-token dispatch prefers a keyword that
  opens the declaration.
- `import lib/path.{load}` — Gleam paths without a string need a new lexical
  form for `/` inside names; a StringLit already exists (P6) and needs no lexer
  change.
- ES `import { load } from "..."` — `from` again, and it reads as JavaScript
  surface; Quill's declarations are keyword-led (service, type, let, main).

### Pre-amendment: the witness does not derive

Witness: `import "lib.quill" { load }`

1. P11 File → Decl. P12 Decl's alternatives all open with `service`, `type`,
   `error`, `main`, `let`, or LowerName. `import` is not among them and is not a
   reserved word, so the lexer would emit LowerName("import").
2. As LowerName, P17 ValueDecl expects `:` or `=` next. The next token is
   StringLit. Neither matches. The witness does not derive.

### Post-amendment derivation of the witness

1. P11 File → Decl
2. P12 Decl → ImportDecl
3. P19b → `import` StringLit ImportNames; P19o → `{` ImportName `}`
4. P6 StringLit derives `"lib.quill"`
5. P19c ImportName → LowerName → P3 `load`

Termination: P19b and P19o do not recurse into Decl or Expr; the brace list is a flat
sequence of ImportName. Nesting depth is constant.

### Reachability of an UpperName import

Witness: `import "lib.quill" { Point }`

Same spine as above; P19c → UpperName → P2. Needed so type and constructor
names can cross files (the geometry-port defect).

### `pub` prefix derivation

Witness: `pub load = 1`

Pre-amendment: `pub` lexes as LowerName. P17 takes it as the binding name, then
expects `:` or `=`, and finds LowerName `load`. Does not derive.

Post-amendment: P17 → `[ "pub" ]` LowerName `=` Expr. The optional `pub` is
consumed as the reserved word; `load` is the binding name; `1` is P4.

`pub` on ServiceDecl, TypeDecl, ErrorDecl, TypeSig and RecDecl is the same
optional prefix on each production. MainDecl has no `pub`: the program boundary
is not an export.

### Trailing comma and empty list

`import "lib.quill" { load, }` derives by the same trailing-comma convention as
P18/P25. `import "lib.quill" { }` derives (empty name list); S15 is vacuously
true of the names, and the importer still receives the target's public
requirements row. An empty import is therefore a deliberate row-only dependency. Omitting the braces
is a different import: it brings every public name of the module.

### What this does not break

Every existing example and the geometry port has no `import` and no `pub`. Their
derivations are unchanged: optional `pub` is absent, and P12 still admits every
prior Decl alternative. A file with no imports keeps working (the brief's
constraint).

## 16. Derivation record: `Ref` as a reserved type

Witness: `x:Ref<int>`

1. P11 File → P12 Decl → P17a TypeSig.
2. P17a reads LowerName `x`, then `:`, then P20 Type.
3. P20 chooses P23 SimpleType; P23 chooses P24 AppType.
4. P24 reads TypeName `Ref`, derived as P28 TypeName → P29 ReservedType →
   `Ref`, then `<`, P20 Type → P23 SimpleType → P28 TypeName → P29
   ReservedType → `int`, and `>`.

This is reachable because P24 is an alternative of P23 and P29 is an
alternative of P28; `Ref` is named directly by P29. The application nests only
through the existing P24-to-P20 path. P20's parser depth guard bounds that
recursion; the reserved name adds no recursive production and cannot create a
nonterminating derivation. Reachability and termination are checked
independently: the checker test parses and checks the witness `Ref<int>` through
the shipped parser, while the existing nested-application depth test checks
that type recursion stops at its guard.

`Ref` is a type constructor and is useful applied to one type argument. The
grammar deliberately leaves arity to the checker, as it does for every type
application; this amendment adds no parser-side arity rule.

## 17. Derivation record: angle brackets for type application

P24 and P14a use `<` and `>`; `[` and `]` stay punctuation (P8) with no production, so `m[0]` is
still rejected at P12. Types and expressions are separate nonterminals: no production reaches both
`Type` and `CmpOp`, so `<` is never read two ways. There is no shift operator, so `>>` is not a
token and nested applications need no space. `>=` is one token; P14a and P24 accept it as `>`
followed by `=`, which `type T<a>= | Empty` needs. Witnesses are asserted in
`internal/syntax/angle_test.go`.

## 18. Protocol syntax

Protocol and implementation declarations are syntax only. The parser retains names,
parameters, requirements, method signatures (including method-local constraints),
target type arguments and method bodies;
name resolution, kinds, coherence, completeness and dictionary elaboration belong to
the checker. A type argument is a full type, so a partially applied constructor such
as `Map<string>` is accepted as an argument to `Functor`.

`=>` separates constraints from signature types and is distinct from the function
arrow `->`. One constraint may appear unparenthesized; multiple constraints require
parentheses. The shared `Annotation` production places the prefix before its `Type`
on value/type signatures, `main`, `let rec`, and protocol methods. Service
declarations use the plain `Type` production.
Record fields and constructor fields still contain plain `Type`. `(Foldable<f>) =>` is a constraint prefix because and only because its
closing `)` is immediately followed by `=>`. `(Foldable<f>) -> x` and
`(Foldable<f>)` remain ordinary grouped types. Qualified method calls such as
`Functor.map(xs)` and service reads such as `file.readFile(path)` need no new
production: P43 already parses a name followed by field access. The checker
uses a local value before a service label, and uses ordinary record selection
when neither applies.

## 19. Derivation record: `test` declarations and `expect`

Checked before applying P17e, against the grammar as it stood. The form is
`test "name" = Expr`, a declaration whose name is a string. Its first two tokens
are a LowerName spelled `test` and a StringLit, the same contextual word the
`foreign` form uses (P19d), so `test` is not a reserved word.

### Witness and derivation

Witness: `test "alerts post" = ok(1)`

1. P11 File → P12 Decl → P17e TestDecl.
2. P17e reads the LowerName `test`, then StringLit `"alerts post"` (P6), then `=`.
3. Expr → `ok(1)`, by the existing expression productions.

Termination: P17e recurses into Expr only, as P17 does, so the nesting bound is
the one the expression parser already has. P17e adds no production that reaches
Decl again.

### Why the witness selects P17e and nothing else

P17 ValueDecl and P17a TypeSig each need LowerName followed by `=` or `:`. The
second token here is a StringLit, so neither derives the witness. The other
alternatives of P12 begin with a reserved word, and P17e is the only one that
begins LowerName StringLit.

The reverse case is also unchanged: `test = 1` and `test: int` still derive P17
and P17a, because `=` and `:` are not StringLit. A name `test` used as a value
needs no escape. An expression never starts a declaration, so `test "x"` in
expression position is not a new derivation: a call still needs parentheses.

### Why `test` is marked `"test"~`

The mark records what the grammar already says: `test` is a LowerName, so
`test = 1` derives P17 with the name `test`. Without the mark, the grammar
would present `test` as a reserved word, and the derivation check would reject
the valid declaration `test = 1`. The mark is read by the test harness only;
the parser does not use it.

### `pub` is refused

A test is not exported. Its name is a string, so no other file can name it, and a
`pub` prefix on it has nothing to export. The parser refuses `pub test`, as it
refuses `pub main` (P17b).

### `expect(c)` is not a production

`expect` is an ordinary LowerName call (P43 with one argument, P44 name). The
grammar gains no production for it. Its meaning is a static rule, S25, and its
row in the builtins table. Its message is derived from the source span of `c`,
so the grammar needs no string argument.

### What this does not break

Every existing declaration keeps its derivation. Section 3's P12 gains one
alternative, and no existing witness reaches it. The `test` form has no
recursive alternative and no `pub` variant, so the oracle in
`internal/syntax/grammar_oracle_test.go` finds no new ambiguity with P17 or P17a.

## 20. Derivation record: `rejects` declarations

Checked before applying P17f, against the grammar as it stood. The form is
`rejects "diagnostic" { Expr }`, a declaration whose diagnostic is a string and whose body is
one expression between braces. Its first two tokens are a LowerName spelled
`rejects` and a StringLit, the same contextual head as `test` (P17e), so
`rejects` is not a reserved word.

### Witness and derivation

Witness: `rejects "mayRead" { file.readFile("ann", "notes.txt") }`

1. P11 File → P12 Decl → P17f RejectsDecl.
2. P17f reads the LowerName `rejects`, then StringLit `"mayRead"` (P6), then `{`.
3. Expr → `file.readFile("ann", "notes.txt")`, by the existing expression
   productions.
4. `}` closes the form.

Termination: P17f recurses into Expr only, as P17e does, so the nesting bound is
the one the expression parser already has. P17f adds no production that reaches
Decl again.

### Why the witness selects P17f and nothing else

P17 ValueDecl and P17a TypeSig need LowerName followed by `=` or `:`. The second
token here is a StringLit, so neither derives the witness. P17e needs `"test"`
as the word, so it does not match `rejects`. No other alternative of P12 begins
with LowerName StringLit.

The reverse case is unchanged: `rejects = 1` and `rejects: int` still derive P17
and P17a, because `=` and `:` are not StringLit.

### Why the body ends at `}`

`}` cannot begin or continue an Expr, so the expression parser stops before it
and P17f reads the closing brace. The body's own braces, such as a record
literal, close inside the body and do not end the form.

### Why `rejects` is marked `"rejects"~`

As with `test`, the mark records that the word is a LowerName wherever a name is
allowed. Without it the grammar would present `rejects` as reserved, and the
oracle would reject the valid declaration `rejects = 1`. The parser does not read
the mark.

### `pub` is refused

A rejects form binds no name, so a `pub` prefix has nothing to export. The parser
refuses `pub rejects`, as it refuses `pub test`.

### What this does not break

Every existing declaration keeps its derivation. Section 3's P12 gains one
alternative, and no existing witness reaches it. The form has no `pub` variant and
no recursive alternative, so the oracle in `internal/syntax/grammar_oracle_test.go`
finds no new ambiguity with P17, P17a or P17e.

## 21. Derivation record: the `derive` clause

Checked before applying P14j, against the grammar as it stood. The form is
`type T<a> = ... derive (Decode, Encode)`: a trailing clause on a type declaration
whose body is a braced record or a constructor list. Its first two tokens are the
LowerName `derive` and `(`, and nothing else follows the declaration body but
the next declaration.

**Two tokens decide it.** P12 starts a declaration with `pub`, `import`, `service`,
`protocol`, `implement`, `type`, `alias`, `error`, `main`, `let`, or a LowerName.
A LowerName that starts P17, P17a or P17c is followed by `=`, `:` or `let`. A
LowerName followed by `(` starts no declaration, because `(` appears in P17a only
after the `:` of an Annotation. So `derive (` cannot begin a declaration, and the
clause cannot take a declaration's first token.

**The clause follows a body with no separator.** The body of P14 ends at a `}` or at
a Constructor, and no production continues either with a LowerName. The grammar has
no separator between a declaration and the next one, so the clause adds no
ambiguity with P12.

**Refined types take no clause.** P14's RefinedDecl alternative is outside the
bracket that holds P14j. A refined type's decoder is written from its predicate and
base (design.md#derived-decoders), so the grammar gives it no derive form.

### Why `derive` is marked `"derive"~`

`derive` is a LowerName wherever a name is allowed: `derive = 1` and `derive : int`
are valid. Without the mark, the grammar would present `derive` as reserved, and the
oracle would reject those declarations. The parser reads the word as a clause only
when a `(` follows it; the mark is read by the test harness only.

### What this does not break

Every existing declaration keeps its derivation. P14 gains one optional suffix on
its non-refined alternatives, and P12 gains no alternative. No witness that
reaches P14 without the word `derive` changes its derivation. The oracle in
`internal/syntax/grammar_oracle_test.go` finds no new ambiguity with P17, P17a or
P17c.

## 22. Derivation record: keyword field labels

This derivation was recorded and checked during review, after the parser
amendment. It does not establish that the required check preceded implementation.
The amendment replaces LowerName with FieldName in explicit field positions:
P19, P19a, P21, P43, P44b and P57. P19k is LowerName plus the lower-case reserved
words. The lexical distinction between a reserved word and LowerName remains.

### Explicit labels and bindings are separate

`type Image = { type: string }` follows P14, P18 and P19. Its label follows
P19k's `type` alternative; its field type follows P20, P23, P28 and P29.
Before the amendment, P19 required LowerName, so this witness did not derive.
Likewise, `{ type: 1 }` follows P44a and P44b, `Image { type: "jpg" }` follows
P42 and P19a, and `image.type` follows P43.

A pattern `Image { type: kind }` follows P49, P56 and P57. The label follows
FieldName, while `kind` follows Pattern's existing LowerName binder. No reserved
word becomes a binding. P17, P17a, P17c, lambda parameters and named function
parameters retain their LowerName requirement.

P19a and P44b retain a separate LowerName alternative for value puns. P57 does
the same for pattern puns. Thus `{ type }`, `Image { type }` and a pattern
`Image { type }` do not derive: a keyword requires `:` and a value or pattern.
`{ title }` and `Image { title }` retain their original pun derivations.

### Braces still have their enclosing role

In `match Wrap { type: image } { Wrap { type: value } -> value.type }`, the
first brace follows P42's payload. The second opens P33's arms. A keyword in a
payload is followed by `:`, while a constructor arm is followed by its pattern
payload or `->`. The parser's payload lookahead uses that colon distinction.
`match true { true -> 1, false -> 0 }` keeps its literal-pattern derivation:
neither arm begins with a keyword label followed by a colon.

A field named `if` in `{ if: 1 }` follows P44b, while `if c then a else b`
keeps P30c. The enclosing record brace selects the field production. Dot access
likewise selects a label, so `value.if` cannot start an if expression. P25's
braces select labelled types; the same FieldName alternative applies there.

### Verification and preserved forms

`regress/keyword-fields.quill` exercises explicit labels in the named type,
values, updates, payloads, patterns, dot access and a pipe callee. The rejected
pun fixture checks the LowerName restriction. P19k has a production-table case;
the grammar reader and rejected-mutant checks use the amended grammar. Existing
LowerName fields keep every previous derivation because P19k includes LowerName.
The amendment adds no declaration or standalone expression alternative.

## 23. Derivation record: namespace imports

Checked against the grammar as it stood: P19b took a brace list or nothing, and
section 13 said an alias form was out (design.md#namespace-imports).

### Pre-amendment: the witnesses do not derive

Witness 1: `import "quill/time" as Time`

1. P12 Decl → ImportDecl; P19b takes `import` and StringLit, then its optional
   brace list. The next token is LowerName `as`, not `{`, so P19b ends.
2. A new Decl starts at `as`. P17 ValueDecl takes LowerName `as`, then expects `:`
   or `=` and finds UpperName `Time`. The witness does not derive.

Witness 2: `x : Time.Zone`

1. P17a takes `x :` and reads a Type. P28 TypeName takes UpperName `Time`.
2. No type production continues with `.`. The witness does not derive.

### Post-amendment derivations

Witness 1: P12 → ImportDecl; P19b → `import` StringLit Namespace; P19p → `"as"~`
UpperName. `as` is a contextual word, so a value named `as` still derives through
P17; the parser reads `as` as P19p only on the path's line.

Witness 2: P28 TypeName → QualifiedName; P2a → UpperName `.` UpperName. The same
alternative serves P44 Atom (`Time.utc` reads as P44 UpperName then P43 FieldAccess,
and the parser forms the qualified name when `Time` is an imported namespace) and
P50 PatternName (`Stream.Chunk { items }`) and P14d ProtocolConstraint
(`implement Geo.Sized<Box>`).

Termination: P2a and P19p are fixed sequences of tokens and recurse into nothing.

### Ambiguity

Before the amendment `Upper "." Upper` derived nowhere, because P43 FieldAccess
takes a FieldName after the dot. So P2a adds sentences and changes the derivation
of none. `Upper "." lower` keeps its one derivation in the grammar, P44 then P43.
The parser picks the reading: before the main pass it reads the namespaces of the
file's imports from its tokens, and it forms a qualified name where the name before
the dot is one of them. S7 keeps that choice unambiguous: a namespace cannot have the
name of anything with members.

### What this does not break

A file with no `as` import has the derivations it had: P19o is the old brace list
under a name, and P2a matches no sentence that derived before. The corpus checks the
same, measured by `go run ./cmd/quill-gaps`, whose ledger is unchanged.

## 24. Derivation record: the `pure` marker

Checked before applying P19q and the `pure` option of P19n, against the grammar as it
stood (design.md#foreign-is-authority). The witnesses:

    import foreign js global { pure floor : float -> float as "Math.floor" }
    import foreign js global { pure assume half : float -> float as "half" }
    import runtime { pure RefGet : Ref<a> -> Effect<never, never, a> }
    import foreign js global { pure : int as "pureCount" }

### Pre-amendment: the witness does not derive

1. P19g ForeignMember → ForeignValueMember (P19h).
2. P19h takes no ForeignKind, because `pure` is not one, and reads LowerName `pure`.
3. P19h expects `:` and finds LowerName `floor`. Does not derive. The runtime witness
   fails in the same way at P19n.

### Post-amendment derivations

Witness 1: P19g → PureMember; P19q → `"pure"~` ForeignValueMember; P19h → LowerName
`floor` `:` Type ForeignAlias. Witness 2: P19q → `"pure"~` AssumedMember; P19l →
`"assume"~` ForeignValueMember. Witness 3: P19n → `"pure"~` UpperName `:` Type.
Witness 4 is a member named `pure`: P19g → ForeignValueMember, as before.

Termination: P19q is a fixed word in front of a production that already terminates.

### One token decides it

After `pure`, a `:` makes it the name of a member (P19h, P19n). A LowerName, an
UpperName, a ForeignKind word or `assume` makes it the modifier. This is the rule
that P19l already uses for `assume`, so the parser needs no new lookahead. The order
is fixed: `pure assume` derives, and `assume pure` does not, because P19l takes a
ForeignValueMember. One order gives each member one derivation.

### Why `pure` is marked `"pure"~`

The mark records that the word is a LowerName wherever a name is allowed, so a value
and a member may still be named `pure`. Without it the grammar would present `pure`
as reserved, and the oracle would reject witness 4.

### What this does not break

Every existing member keeps its derivation. P19q adds only sentences in which
LowerName `pure` is followed by a token other than `:`, and none of them derived
before. Who may write the word is a checker rule (S30), not a production, because a
parser is not a checker. The production table in `internal/syntax/parse_test.go` holds
witnesses 1, 2 and 4 as the P19q case and a pure runtime member as a P19n case, and the
grammar tests pass with them.

## 25. Derivation record: build steps

### What changes

P17i BuildStepDecl is the bind step of a block (P36 `LowerName "<-" Expr`) at the
top of a module: `cell <- ok(Ref.new(0))`. It runs the Effect when the module builds
and binds the name to its value (design.md#build-steps). P12 gains it as one more
alternative. It takes no `pub`, as a bind step takes none, and no annotation; a
signature `x : T` before it states the type of the bound value, as it does for a
value.

### Witnesses

1. `cell <- ok(Ref.new(0))` derives P12 → P17i.
2. `a = f` then `x <- e` on the next line: P17's Expr ends at `f`, because no
   production continues an Expr with a LowerName, and `x <-` starts the next
   declaration.
3. `x : int` then `x <- ok(1)`: a P17a TypeSig, then a P17i.
4. `pub x <- e` derives nothing, and the parser names P17i in its diagnostic.

### What this does not break

Every existing sentence keeps its derivation. Before P17i no declaration began with a
LowerName followed by `<-`, and inside braces P36 and P35b are unchanged. What a build
step means (an Effect, its error in the builder's E) is a checker rule, not a
production, because a parser is not a checker. The production table in
`internal/syntax/parse_test.go` holds witness 1 as the P17i case.
