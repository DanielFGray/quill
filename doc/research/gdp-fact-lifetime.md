# GDP and fact lifetime

Research date: 2026-10-07. GDP means Ghosts of Departed Proofs.

## Haskell

GDP attaches a type name to a value. In the map example, that name identifies its key set. A membership proof belongs to that set, not to every later map. Updates that preserve the set, such as changing values, retain the name. Insertion introduces a fresh name and supplies a function that converts old membership proofs into new ones. The old proof still describes the old set. See sections 4 and 4.3, figures 8 and 9 of [Noonan's paper](https://kataskeue.com/gdp.pdf).

Section 3 controls access to mutable memory regions. Its example permits writes to a shared cell. It does not preserve claims about that cell's contents across writes. Section 1.4 gives library authors control of proof creation. These sections do not supply general proof revocation for external state. See [sections 1.4 and 3](https://kataskeue.com/gdp.pdf).

## gdp-ts

The project's limits document says a proof records what held when checked. It recommends request scope and transactions or database constraints for races. See [limits.md](https://github.com/rauchg/gdp-ts/blob/main/skills/gdp-ts/references/limits.md).

The implementation freezes the named wrapper, not the wrapped value. `prove` returns a fixed proof object. Neither operation tracks subsequent state changes or invalidates proofs. See [name and prove](https://github.com/rauchg/gdp-ts/blob/main/src/index.ts).

## Consequence for Quill

This is a design inference from those sources. A successful external check can establish that the check succeeded. A stronger guarantee about current state needs an operation that preserves it, such as a transaction. Immutable value properties can use named values and explicit proof conversion when their relevant structure changes. GDP alone does not make mutable external state permanent.

This note records prior art. It does not change the Quill design.
