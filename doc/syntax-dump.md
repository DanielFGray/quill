# The canonical syntax dump

`quill dump-syntax <entry.quill>` prints one JSON text for an entry module and every
module it imports. A second implementation of the lexer, parser and module loader
(the Quill compiler in `program/quillc/`) prints the same text. A byte-for-byte diff
of the two outputs is the test that the two implementations agree.

The builder is `internal/syntax/canonical.go`. This file states the form. When the
two disagree, the Go code decides and this file is wrong.

## Document

```
{ "entry": <name>, "modules": [ <module>, ... ] }
```

- Module names are paths relative to the entry's directory, with `/` as separator
  (`../x.quill` is allowed). The dump never holds an absolute path.
- `modules` is in load order: a module, then the modules it imports in declaration
  order, each with its own imports first (depth first). A module that is reached
  twice is listed once, at its first position. An import cycle is therefore not an
  error: the second visit is dropped.
- An import that names no file is listed in the importer's `imports` and has no
  module entry. The checker reports it, not the loader.
- The file ends in one newline.

## Module

Members, in this order:

| Member        | Value                                                                   |
| ------------- | ----------------------------------------------------------------------- |
| `name`        | the module name                                                         |
| `embedded`    | `true` for the prelude (`quill/prelude`), else `false`                  |
| `imports`     | `[{"path": <as written>, "module": <resolved name>}]` in source order    |
| `tokens`      | the token list (not present for an embedded module)                     |
| `tree`        | the parsed file (not present for an embedded module)                    |
| `diagnostics` | lexer and parser diagnostics (not present for an embedded module)       |

An embedded module is listed by name only. The compiler parses it with
constructors that only the compiler knows, so a second implementation cannot
reproduce its tree from the text.

The resolved name of an import of `quill/prelude` is `quill/prelude`. Any other path
is joined to the importing module's directory and cleaned (`.` and `..` removed).

## Positions

A position is `{"line": L, "col": C, "offset": O}`.

- `line` starts at 1. `col` starts at 1 and counts runes (code points), not bytes.
- `offset` starts at 0 and counts bytes of the source as read. A byte-order mark
  counts. A tab counts as one column.
- A span is `{"start": <position>, "end": <position>}`. `end` is the position
  after the last rune, so `end.offset - start.offset` is the byte length of the text.
- The dump holds no file name in a position. The module entry names the file.
- A `.quill.md` file keeps the positions of the original file: prose and fence
  lines are masked, not removed.

## Tokens and trivia

`tokens` is the full list, ending in an `EOF` token. A token is
`{"kind", "text", "span"}`.

- `kind` is the name `Kind.String` gives: the spelling for a keyword or a
  punctuation token (`"let"`, `"->"`, `"{"`), and `"LowerName"`, `"UpperName"`,
  `"IntLit"`, `"FloatLit"`, `"StringLit"`, `"_"`, `"end of file"` and
  `"invalid token"` for the rest.
- `text` is the source text of the token, exactly as written, with quotes and
  escapes of a string kept.
- Whitespace and `--` line comments are trivia. They are dropped: no token and no
  member of the tree holds them. Their text is still in the source, and offsets
  count them.

## Tree

A node is an object. The first member is `"node"`, the name of the Go type in
`internal/syntax/ast.go`. The next members are the exported fields of that type,
in the order the struct declares them, with the field name unchanged
(`Declarations`, `Span`, `Public`). Because the builder reads the struct, a new AST
field appears in the dump by itself.

- An expression node holds `span` (lower case) in the place of its embedded
  `ExprInfo`. The `ExprInfo.Type` inference variable is not written.
- A list that is empty is `[]`. An absent node, pointer or type is `null`. A
  `bool` is `true` or `false`. No member is ever left out for being empty.
- A `Kind` field (the kind of a name or a literal) is written as a token `kind`.
- `ForeignKind`, `PatternKind`, `StepKind` and `Variance` are written by name:
  `"Value"`, `"Method"`, `"Property"`, `"Effect"`, `"Default"`, `"Type"`;
  `"Constructor"`, `"Array"`, `"Variable"`, `"Rest"`, `"Literal"`, `"Wildcard"`,
  `"Or"`, `"Tuple"`, `"Typed"`; `"Effect"`, `"Value"`, `"Discard"`;
  `"Invariant"`, `"Covariant"`, `"Contravariant"`.
- Members left out because they are not syntax: `File.Source`, `File.Name`,
  `Binding.Type` (a per-binding inference variable), `Pattern.Tests` (filled by
  the checker), and `TypeDecl.Derives`.
- A derived implementation is one `ImplementDecl` in `Declarations`, after the type
  it derives from. Its `DerivedFrom` is the name of that type, as a string, or
  `null` for an implementation the programmer wrote. `TypeDecl.Derives` is left
  out so each derived implementation appears once.

### Literals

A literal node has `Kind` and `Value`.

- `IntLit`, `FloatLit`, `True`, `False`: `Value` is the token text.
- `StringLit`: `Value` is the text between the quotes with the escapes decoded.
  The five escapes are `\n`, `\t`, `\r`, `\"` and `\\`, decoded left to right in
  one pass, so `\\n` is a backslash and an `n`. Any other escape is a lexer
  diagnostic, and the token is `invalid token`.
- A negative literal pattern has `Value` with a leading `-`.
- A string is written as a JSON string. Characters that JSON requires escaped are
  escaped; `<`, `>` and `&` are not. A byte sequence that is not valid UTF-8 is
  written as U+FFFD.

### Types

A written type is a `types.Type`, and is written as a node by the rules below.
Its members are lower case and in the order shown.

| `node`       | Members                                                              |
| ------------ | -------------------------------------------------------------------- |
| `Primitive`  | `name`: `int`, `string`, `bool`, `float`, `unit`                     |
| `Var`        | `name`: the written variable name (`a`)                              |
| `RowVar`     | `name`, `lacks` (sorted labels)                                      |
| `Hole`       | `index`, `row`, `lacks`: a type the programmer omitted               |
| `RowEmpty`   |                                                                      |
| `RowExtend`  | `label`, `variance`, `value`, `tail`                                 |
| `RowCase`    | `label`, `variance`, `value`, `tail`                                 |
| `RecordType` | `row`                                                                |
| `UnionType`  | `row`                                                                |
| `Func`       | `params`, `names`, `result`, `precondition`                          |
| `Apply`      | `con` (a `Con` node: `Module`, `Name`, `Params`), `args`             |
| `Slotted`    | `members` (outermost first), `base`                                  |
| `ApplyVar`   | `head` (a `Var`), `args`                                             |

A `Slotted` member is `{"kind": "Named", "name", "module"}` or
`{"kind": "Where", "binder", "predicate"}`.

`precondition` is `null` or `{"params": [...], "predicate": <predicate>}`.

The parser names an inference variable for an omitted type with a counter. The
dump does not write the counter. A `Hole` has an `index`: holes of one module are
numbered from 0 in the order the dump meets them, and two places that share a hole
share its index. A written variable `a` is written as `a`; two uses of `a` in one
declaration are one variable, and the dump does not number scopes.

### Predicates

A predicate node (`requires` clauses and `where` refinements) has `node`, its
members in lower case, then `at`, a span:

`PredName` (`name`, `id`), `PredInt` (`text`), `PredString` (`text`),
`PredFloat` (`text`), `PredBool` (`value`), `PredRecord` (`constructor`, `fields`
as `{"name", "value"}`), `PredArray` (`elements`), `PredUnary` (`op`, `operand`),
`PredBinary` (`op`, `left`, `right`), `PredSelect` (`value`, `field`),
`PredCall` (`function`, `arguments`), `PredImplies` (`left`, `right`).

`PredBinary.Operand` and `PredRecord.Representation` are set by the checker and are
not written.

## Diagnostics

`diagnostics` is the list the lexer and parser report for the module, in the order
`syntax.Parse` returns it (a stable sort by the offset of the token). A diagnostic
is `{"production", "message", "token", "related"}`. `token` is a token object.
`related` is `null` or `{"message", "token"}`. The source line a diagnostic quotes
is not written, because it is derived from the source and the span.

A module with diagnostics still has a `tree`: it holds the declarations the parser
recovered.

## Layout

The layout carries no meaning, but it is fixed so that a text diff is useful.
Indentation is two spaces. An object or array is written on one line when its
one-line form is at most 160 characters; otherwise each member is on its own line.
Members are separated by `, ` on one line and by `,` and a newline otherwise.
