# Test examples

These files show `test` declarations and `expect`. Each `.quill` file holds tests,
and `quill test` runs them.

Run them from the repository root. `-runtime` is required: it is the path to the
runtime module the test build imports.

    quill test -runtime runtime/js/index.js program/tests/arithmetic.quill
    quill test -runtime runtime/js/index.js program/tests/broken.quill

`arithmetic.quill` passes: each test prints `ok` and the command exits 0.
`broken.quill` has one failing test: it prints `FAIL` with the failed `expect`
message and the command exits 1. Node must be on the PATH.

## Must-not-compile tests

`rejects "diagnostic" { code }` passes when the checker rejects `code` with a
diagnostic whose message contains `diagnostic`. The braced code is never emitted.

    quill test -runtime runtime/js/index.js program/tests/rejects.quill
    quill test -runtime runtime/js/index.js program/tests/broken-rejects.quill

`rejects.quill` passes. `broken-rejects.quill` has a form whose diagnostic does not
match the one the checker gives, so it prints `FAIL` with the diagnostics it got and
the command exits 1.
