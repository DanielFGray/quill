# Visibility rules, twice

tavern's access rules written in Gleam (`gleam/`) and in Quill (`quill/`), with one
patch per recorded bug in `bugs/<language>/`. The write-up is
`doc/research/visibility-rules.md`.

- `./check.sh <gleam binary>` checks the correct program in each language, then each
  patch on a fresh copy, and prints the verdict and the first error.
- `gleam run` in `gleam/`, and `quill test -runtime runtime/js/index.js
  spike/visibility/quill/web_test.quill` from the repository root, run the behaviour checks.
- `probes/run.sh <gleam binary>` builds the Gleam layouts the main program does not
  use: a store several modules share (`gleam-shared`), the store in its own package
  (`gleam-packages`), and the grant rule split into stages (`gleam-staged`).
