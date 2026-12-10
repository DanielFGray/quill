# tavern's scoped-reads cases in Gleam

The 13 cases of `program/scoped_reads/` written in idiomatic Gleam, plus the escape
hatches that each language leaves open. The write-up is
`doc/research/scoped-reads-gleam-vs-quill.md`.

- `src/scoped_reads/`: the base modules. An opaque `Scope`, a `Repo` value, opaque
  proofs that carry their subject (`CanView`, `MayGrant`), an opaque `Services` that
  handlers receive in place of the Repo, and a router that names the handler type.
- `cases/`: one Gleam module per case or hatch. Its first line declares
  `rejects <substring>`, `compiles` or `not-caught`. A `rejects` case states its error
  count on the second line.
- `quill-probes/`: the Quill hatches and one Quill probe, checked against a copy of
  `program/scoped_reads/`.
- `./check.sh [gleam binary]` holds every Gleam case, every Quill case and every Quill
  probe to its declaration. It exits 1 if any declaration fails.
- `./count.py <file>...` counts code lines and annotations by the one rule the
  report states.
