# program/catalog

A Quill program that fetches a JSON product catalogue, decodes it into typed
values, groups the products by brand, and prints a fixed-width text report.
Target program 3 of design.md#target-programs: fetches and transforms
structured data, with failures of three kinds (network, decode, domain) in `E`.

## Payload

The shape and constraints mirror the product schema of
[schemabenchmarks.dev](https://github.com/open-circle/schema-benchmarks),
file `schemas/src/data.ts`: nested records (`ImageData`, `RatingData`,
`ProductData`), arrays, an enum (`"jpg" | "png"`), a nullable number
(`discount`), numeric ranges (price 1–10000, quantity 0–10, stars 1–5),
string lengths (title 1–100, brand 1–30, description 1–500, text 1–1000,
tags 1–30 each), a URL and a date. Two deliberate differences:

- The catalogue is a top-level **array** of products, so there is something to
  group. Upstream has one product; grouping needs many.
- `created` stays an ISO date **string** in JSON and decodes to a Quill
  string checked by `isDateString`. JSON has no Date; the program never
  pretends it does.
- Integer ranges that the decider proves (`Price`, `Quantity`, `Discount`)
  are refinement types entered through `R.check`. Float ranges and string
  lengths are explicit comparisons (DEFECTS D2).

## Domain rules

Decoding accepts every schema-valid catalogue. Two listing rules then apply:

1. A product needs at least one image.
2. The effective price (`price` minus `discount`, 0 when null) must stay >= 1.

`testdata/domain-error.json` breaks rule 2 (price 50, discount 100).

## Layout

- `catalog.quill` — the program: foreign decode helpers, types, hand-written
  decoders, group/sort/render, domain validator, the fetch pipeline, `main`.
- `decode.mjs` — the foreign helpers: field access, type tests, string and
  number utilities. Pure functions; the program holds every decision.
- `host.mjs` — the Bun host: `fetch()`es the URL given on the command line,
  then runs the built program. A non-2xx status or a throw becomes
  `FetchFailed`, the same outcome the test double builds for an unreadable URL.
- `testdata/` — `good.json`, `decode-error.json`, `domain-error.json`.
  The fetch failure is triggered by an unreadable URL
  (`testdata/unreadable.json`, which does not exist).

## Run it

```
go run ./cmd/quill build -runtime <abs path>/runtime/js/index.js -o out program/catalog/catalog.quill
cp program/catalog/decode.mjs program/catalog/host.mjs out/
bun out/host.mjs https://example.com/catalog.json
```

Serve a fixture locally to exercise the real `fetch()` path without leaving
the machine:

```
bun -e 'Bun.serve({ port: 8131, fetch(r) { return new Response(Bun.file("program/catalog/testdata" + new URL(r.url).pathname)); } })' &
bun out/host.mjs http://localhost:8131/good.json
```

Expected output on `good.json`:

```
BRAND            COUNT    TOTAL  AVG-EFF AVG-DISC
Sunny Backyard       2      160       80       10
Alpine Meadows       1      115      115        5
```

Sunny Backyard holds products 252 (90 − 10) and 253 (80 − 0): total 160,
average 80, one discount of 10. Alpine Meadows holds product 99 (120 − 5):
total 115, average 115, one discount of 5. Groups sort by total, descending.

## Tests

`program/catalog_test.go` runs the program on the good fixture (exact report)
and on each failure fixture (failure kind and path). It never touches the
network.
