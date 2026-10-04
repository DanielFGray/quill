// The stubs are generated from the real compiler's rows, and the generated host is run through
// the real runner, so a stub that does not do what it claims fails here.
import { Effect, Result } from "effect";
import { beforeAll, describe, expect, it } from "vitest";
import type { CapabilityRow, Result as CompileResult } from "../compiler/contract";
import { run, ModuleHost } from "../runner/client";
import { nodeLayer } from "../runner/test/node";
import { emptyHost, mergeStubs, staticGaps } from "./host-stubs";
import { runRequest, runnables } from "./run";
import { compileFiles, repoSource } from "./test/compile";

const layer = await nodeLayer();
const specifier = (await Effect.runPromise(Effect.service(ModuleHost).pipe(Effect.provide(layer))))
  .runtimeSpecifier;

const compile = (dir: "testdata" | "regress", name: string) =>
  compileFiles(specifier, [repoSource(dir, name)]);

const rowOf = (result: CompileResult, binding: string): CapabilityRow => {
  const row = result.files[0]?.bindings.find((b) => b.name === binding)?.effect?.r;
  if (row === undefined) {
    const known = result.files[0]?.bindings.map((b) => `${b.name}: ${b.type}`).join("; ");
    const problems = result.diagnostics.map((d) => d.message).join("; ");
    throw new Error(`no Effect binding ${binding}; bindings: ${known}; diagnostics: ${problems}`);
  }
  return row;
};

const merged = (source: string, row: CapabilityRow): string => {
  const out = mergeStubs(source, row);
  if (Result.isFailure(out)) throw new Error(out.failure.message);
  return out.success;
};

const gaps = (source: string, row: CapabilityRow) => {
  const out = staticGaps(source, row);
  if (Result.isFailure(out)) throw new Error(out.failure.message);
  return out.success;
};

let printLine: CapabilityRow;
let fileRow: CapabilityRow;
let recordRow: CapabilityRow;

beforeAll(async () => {
  printLine = rowOf(await compile("testdata", "j-do-failure.quill"), "main");
  fileRow = rowOf(
    await compileFiles(specifier, [
      {
        name: "size.quill",
        // A capability comes from a service label, so this file declares two of them.
        source: `service file : { readFile: string -> bytes } host
service stat : { sizeOf: bytes -> int } host
size = do {
  raw <- file.readFile("in.txt"),
  stat.sizeOf(raw)
}
`,
      },
    ]),
    "size",
  );
  // The row of a service call whose result is a record.
  recordRow = rowOf(
    await compileFiles(specifier, [
      {
        name: "db.quill",
        source:
          'service db : { lookup: string -> { name: string } } host\nlookup = db.lookup("k")\n',
      },
    ]),
    "lookup",
  );
}, 120_000);

describe("mergeStubs", () => {
  it("generates a host for an empty source, with the field's type above each function", () => {
    const host = merged("", printLine);
    expect(host).toContain("// string -> unit");
    expect(host).toContain("printLine(arg1) {");
    expect(gaps(host, printLine)).toEqual([]);
  });

  it("makes up a value for a result it can, and throws 'not implemented' for one it cannot", () => {
    const host = merged("", fileRow);
    expect(host).toContain("// string -> bytes");
    expect(host).toContain("return new Uint8Array();");
    expect(host).toContain("// bytes -> int");
    expect(host).toContain("return 0;");
    expect(merged("", recordRow)).toContain('throw new Error("not implemented: db.lookup");');
  });

  it("adds nothing when the host already supplies the row, and is idempotent", () => {
    const once = merged("", fileRow);
    expect(merged(once, fileRow)).toBe(once);
  });

  it("keeps what the user wrote and adds only the missing label", () => {
    const user = `// mine\nexport default (io) => ({\n  other: { keep() { return 1 } },\n})\n`;
    const out = merged(user, printLine);
    expect(out).toContain("// mine");
    expect(out).toContain("other: { keep() { return 1 } },");
    expect(out).toContain("printLine(arg1) {");
    expect(gaps(out, printLine)).toEqual([]);
  });

  it("adds a missing function to a label the user already has, leaving theirs alone", () => {
    const user = `export default (io) => {\n  return {\n    out: {\n      shout(s) { return s },\n    },\n  }\n}\n`;
    expect(gaps(user, printLine)).toEqual([{ label: "out", fn: "printLine" }]);
    const out = merged(user, printLine);
    expect(out).toContain("shout(s) { return s },");
    expect(out).toContain("printLine(arg1) {");
    expect(gaps(out, printLine)).toEqual([]);
  });

  it("writes an object that is valid JavaScript whatever shape it merged into", () => {
    const inline = merged("export default (io) => ({ out: {} })", printLine);
    expect(gaps(inline, printLine)).toEqual([]);
  });

  it("changes nothing in a source it cannot read", () => {
    const broken = mergeStubs("export default (io => ({", printLine);
    expect(Result.isFailure(broken) && broken.failure.reason).toBe("syntax");
    const opaque = mergeStubs("const host = {}\nexport default () => host\n", printLine);
    expect(Result.isFailure(opaque) && opaque.failure.reason).toBe("shape");
  });
});

describe("mergeStubs from the row's structure", () => {
  it("makes one parameter per entry of `params`, whatever the printed type holds", () => {
    const row: CapabilityRow = {
      capabilities: [
        {
          label: "io",
          type: "{ each: ((int -> int) -> string -> unit) }",
          fields: [
            {
              name: "each",
              type: "(int -> int) -> string -> unit",
              params: ["(int -> int)", "string"],
              result: "unit",
            },
          ],
        },
      ],
    };
    const host = merged("", row);
    expect(host).toContain("// (int -> int) -> string -> unit");
    expect(host).toContain("each(arg1, arg2) {");
    expect(host).not.toContain("arg3");
  });
});

describe("staticGaps", () => {
  it("lists every label of the row for an empty or blank source", () => {
    expect(gaps("", printLine)).toEqual([{ label: "out" }]);
    expect(gaps("  \n", printLine)).toEqual([{ label: "out" }]);
    expect(gaps(emptyHost, printLine)).toEqual([{ label: "out" }]);
  });

  it("does not claim a gap it cannot see: a spread may supply the label", () => {
    expect(gaps("export default (io) => ({ ...other })", printLine)).toEqual([]);
    expect(gaps("export default (io) => ({ out: makeOut(io) })", printLine)).toEqual([]);
  });
});

describe("a generated host, run", () => {
  it("runs the typed failure fixture: two calls, both lines printed, no fault", async () => {
    const result = await compile("testdata", "j-do-failure.quill");
    const request = runRequest(result, "j-do-failure.quill", "main", merged("", printLine), []);
    expect(request._tag).toBe("Some");
    if (request._tag !== "Some") return;
    const report = await Effect.runPromise(run(request.value).pipe(Effect.provide(layer)));
    expect(report.events.flatMap((event) => (event._tag === "Print" ? [event.text] : []))).toEqual([
      "before",
      "stopped: middle step",
    ]);
    expect(
      report.events
        .filter((event) => event._tag === "Call")
        .map((event) => (event._tag === "Call" ? `${event.call.label}.${event.call.fn}` : "")),
    ).toEqual(["out.printLine", "out.printLine"]);
    expect(report.events.filter((event) => event._tag === "Fault")).toEqual([]);
    expect(report.ending.kind).toBe("success");
  });
});

describe("runnables and runRequest", () => {
  it("lists the Effect bindings that take no arguments, main first, and none that are imported", async () => {
    const result = await compileFiles(specifier, [
      { name: "lib.quill", source: "pub ready = succeed(1)\n" },
      {
        name: "app.quill",
        source:
          'import "lib.quill" { ready }\nextra = succeed(2)\nfn = x -> succeed(x)\nmain = ready\nplain = 3\n',
      },
    ]);
    expect(result.diagnostics).toEqual([]);
    const app = result.files[1];
    expect(app && runnables(app).map((b) => b.name)).toEqual(["main", "extra"]);
  });

  it("makes no request from a result that has diagnostics", async () => {
    const result = await compileFiles(specifier, [{ name: "bad.quill", source: "x = = 1" }]);
    expect(runRequest(result, "bad.quill", "main", "", [])._tag).toBe("None");
  });
});
