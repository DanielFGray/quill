# The reference program, in Effect-TS

The spike. Fetch and transform structured data, one source, either host.

Read **[WORKAROUNDS.md](./WORKAROUNDS.md)** for the deliverable: the count of
Effect's four workarounds, with a file and line for each.

## What it does

Reads a JSON document describing a measurement run, parses it, decodes it into a
recursive structure, validates it field by field, transforms it into a summary, and
renders the summary as lines of text.

```
run 2026-09-30/alpha
  window core  range [20, 24]  leaves 7  groups 3  depth 3
    min 20.300  max 24.000  mean 22.314
    2026-09-30T10:00:00Z  21.400  core.samples[0]
    2026-09-30T10:01:00Z  21.900  core.samples[1]
      2026-09-30T10:02:00Z  20.300  core.samples[2].members[0]
        2026-09-30T10:03:00Z  22.150  core.samples[2].members[1].members[0]
        ...
```

The structure is genuinely recursive. `Sample` is either a `Leaf` or a `Group` of
further `Sample`s, so the decoder calls itself and no depth is derivable from the
type. `data/run.json` nests three deep and carries a list at two levels.

## Running it

Two hosts, one program, identical output.

```bash
# server host: file + render
bun src/main-server.ts data/run.json

# browser host: net + render, against a local static server
bun tools/serve.ts &
bun src/main-browser.ts http://localhost:8787/run.json
```

Four failure kinds, all demonstrated:

```bash
bun src/main-server.ts data/run.json              # ok
bun src/main-server.ts data/bad-syntax.json       # parse: line 6, column 5
bun src/main-server.ts data/bad-validation.json   # validation: ...members[0].at
bun src/main-server.ts data/nope.json             # io: ENOENT
bun src/main-browser.ts http://localhost:8787/missing.json   # network: 404
```

Recursion is load-bearing, and it has no limit the shape suggests:

```bash
bun tools/mkdeep.ts 25 > data/deep.json
bun src/main-server.ts data/deep.json | tail -1   # deepest nesting 25
```

The probes:

```bash
bun probes/run.ts        # the runtime facts, next to what the type checker accepted
bun probes/e-erased.ts   # E erased at the boundary, on the real program
```

Type checking. There is no `node_modules` and no manifest; `tsconfig.json` points
`effect` at the reference checkout on disk, and a `tsc` from anywhere works. The
claims below were checked with `typescript@7.0.2`, the version the reference
checkout itself pins.

```bash
tsc -p tsconfig.json
```

Everything at once, including the byte-for-byte comparison of the two hosts:

```bash
sh verify.sh                 # or: sh verify.sh /path/to/tsc
```

Every claim in `probes/` is either a build-time assertion
(`const x: true = true`, or an `@ts-expect-error` that stops the build if Effect
stops behaving as described) or a line of `probes/run.ts` output. Nothing is
asserted in prose that the build does not check.

## The files

| Path | What it holds |
|---|---|
| `src/program.ts` | the program. Names no host. The row and the error channel are inferred |
| `src/host.ts` | the target-neutral host contract: two capabilities, four failure types |
| `src/host-server.ts` | `file` + `render` from `node:fs` and stdout |
| `src/host-browser.ts` | `net` + `render` from `fetch` and the DOM |
| `src/main-server.ts`, `src/main-browser.ts` | the two entry points. Four lines apart |
| `src/json.ts` | a hand-written recursive JSON reader |
| `src/domain.ts` | the domain and its hand-written recursive decoders |
| `src/analyse.ts` | the transform, and the rendering. Pure functions of the decoded run |
| `probes/` | one file per workaround, plus the assertions |
| `tools/serve.ts` | a static server so `net` has something to talk to |
| `tools/mkdeep.ts` | builds a document nested to any depth, to show the recursion has no limit |
| `verify.sh` | every claim in one script, failing loudly |

## Notes on the setup

- **Effect is the reference checkout**, `~/build/effect-v4` at `4.0.0-rc.115`,
  resolved through a `paths` mapping. Nothing is installed and no manifest is added.
- **`src/host-globals.d.ts` declares `process` and `node:fs/promises`** because
  `@types/node` is not reachable. Browser globals come from `lib.dom`, which is the
  real thing.
- **No Schema.** design.md#preconditions is undecided, so every field is read by hand and the
  repetition is measured in `WORKAROUNDS.md` rather than designed away.
- **Nothing here is version-controlled.** No commit, no stage, no `jj`.