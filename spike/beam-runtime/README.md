# spike/beam-runtime

A throwaway spike: Quill's fiber kernel on the BEAM, hand-written in the Erlang an
emitter would produce. It answers the questions in
[doc/research/beam-runtime.md](../../doc/research/beam-runtime.md), and nothing in the
compiler depends on it.

- `src/qrt.erl`: the runtime. One process per fiber; a scheduler process passes one
  token, so one fiber runs at a time, in a Quill-owned first-in-first-out queue.
- `src/qcase.erl`: runs `runtime/conformance/cases.json` on `qrt` and checks each
  ported case's literal expected report; lists every other case with its reason.
- `src/qdata.erl`: the data-map cases on BEAM terms.
- `src/qfree.erl`: the BEAM's own order, with no Quill run queue.
- `src/qbench.erl`, `src/qarr_*.erl`: the measurements, and an Array held as a tuple,
  a list or an OTP `array`.
- `src/qfanout.erl`: `program/file_fanout` over `qrt`, with real file I/O.

`run.sh <out-dir>` compiles everything into `<out-dir>/ebin` and runs every
measurement in the research document. Run it through `heavy`.
