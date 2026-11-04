# Finding inputs

Each file is a fuzz input for `FuzzGeneratedProgramsRun` that the current compiler
fails. `go test` does not read this folder, so the gate stays green. Feed one to the
fuzz target with `go test ./internal/gen -run 'FuzzGeneratedProgramsRun/<name>'` after
copying it to `testdata/fuzz/FuzzGeneratedProgramsRun/`, or print its program with
`Generate`.

A file moves into `testdata/fuzz/FuzzGeneratedProgramsRun/` when the bug it shows is
fixed. It then guards the fix. A file whose program passes after a generator change
no longer shows its bug: delete it.

Inputs are bytes read by the generator, so a change to the generator changes the
program a file gives. The classes below were checked against the generator in the
same commit as this file.

## Emitter drops parentheses (ts-45a434)

Class `mismatch` unless noted. Operands lose the parentheses JavaScript precedence
needs: a ternary used as an operand, a receiver or a condition; `not` over a binary
expression; unary minus over a binary expression; a comparison inside `==`.

- `seed-00`, `seed-14`, `seed-19`, `seed-21`, `seed-22`, `seed-24`, `seed-30`,
  `seed-36`, `seed-37`, `seed-44`, `seed-46`, `seed-56`, `seed-59`
- `seed-16`, `seed-40`: class `node-error` (a ternary as a receiver or condition
  gives a value where an Effect is required)
- `neg-of-binary-3fb73e0c9110a077`: `-((-10) + (-10))`
- `nested-ternary-condition-8bdedb5b03b9be35`: `if (if true then false else false) then ...`
- `arrow-body-starts-with-record-literal-seed615`: class `emit-failed`. A function
  whose body is `if ({ c: false }).c then ...` is emitted as `(p) => { c: false}.c ? ...`,
  which JavaScript reads as a block (SyntaxError: Unexpected token '.').

## Checker rejects a program the language accepts (ts-21dafb)

Class `rejected-by-checker`.

- `ambiguous-append-after-err-seed1741` moved to `testdata/fuzz/FuzzGeneratedProgramsRun/`
  when the diagnostic stopped naming unifier variables (holes instead of `a1`).

## Checker accepts an ill-typed mutant (ts-398b14)

These are inputs for `FuzzMutantsRejected`: two byte strings (the program and the
choices that pick the mutation site) and one byte, the index of the operator in
`Operators` (`byte('\x00')` is `wrong-type`). Copy one to `testdata/fuzz/FuzzMutantsRejected/`
when the bug is fixed.

- `handler-success-type-not-unified-bf1aa4e8a6c5494b` (found by the fuzz run), `handler-success-type-not-unified-seed32`, `handler-success-type-not-unified-seed140`, `handler-success-type-not-unified-seed09` (fuzz corpus seed 9 after round 1), `handler-success-type-not-unified-fc97abd24da77aac` (fuzz run, round 1):
  operator `wrong-type` replaces a payload inside the effect a handler guards, and
  the checker accepts a handler whose success type differs from the guarded effect's.

## Fuzz byte inputs from before the effects generator

The byte inputs listed in the sections above were recorded against the generator of
round 1. Round 2 (full effects) changes how bytes become programs, so most of them
no longer give the program that showed the bug. Each file stays until a fuzz run
shows it passes; the sections' `.quill` and named files with a source line in the
section are the reliable records.


## Refinement demands the checker cannot prove (ts-d4269f)

Class `completeness-gap`: the generator writes a call that meets a refined parameter or
a `requires` by the facts of an `if` condition, and the checker rejects it.

- `refined-arg-ignores-strict-bound-seed681`: a refined argument is rejected when the
  condition bounds it with `<` (ts-44eb4b).
- `refined-arg-ignores-chained-facts-seed385`: a refined argument is rejected when the
  bound follows from two conditions through a second variable (ts-861faa).
- `refined-variable-gives-no-fact-seed569`, `refined-variable-as-refined-arg-seed993`: a
  comparison that names a variable of refined type gives no fact (ts-1bb131).

The class `rejected-by-checker` on a refined variable in a record field (ts-d480a1) has
no input: the generator keeps refined variables out of that position.
