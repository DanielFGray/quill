import { describe, expect, it } from "vitest";
import { Effect } from "effect";
import { run, ModuleHost } from "./client";
import { emit, example } from "./test/emit";
import { nodeLayer } from "./test/node";

const layer = await nodeLayer();
const host = Effect.service(ModuleHost).pipe(Effect.provide(layer));

// The runtime specifier is whatever the host serves the runtime at.
const specifier = (await Effect.runPromise(host)).runtimeSpecifier;

const printStub = `export default (io) => ({
  out: { printLine(s) { io.print(s); return null } },
})`;

const text = (value: string) => ({ _tag: "string", value });
const printLine = (line: string) => ({
  label: "out",
  fn: "printLine",
  args: [text(line)],
  result: { _tag: "unit" },
});

const start = (
  files: ReadonlyArray<{ readonly name: string; readonly source: string }>,
  entry: string,
  hostSource: string,
  options: { readonly binding?: string; readonly timeoutMs?: number | undefined } = {},
) =>
  Effect.promise(() => emit(specifier, files)).pipe(
    Effect.flatMap((modules) =>
      run({
        modules,
        entry,
        hostSource,
        timeoutMs: options.timeoutMs ?? 10_000,
        ...(options.binding === undefined ? {} : { binding: options.binding }),
      }),
    ),
    Effect.provide(layer),
  );

const jDoFailure = (hostSource: string, timeoutMs?: number) =>
  start([example("j-do-failure.quill")], "j-do-failure.js", hostSource, { timeoutMs });

const fails = <A, E>(effect: Effect.Effect<A, E>) => Effect.runPromise(Effect.flip(effect));

describe("run", () => {
  it("runs a program whose modules import each other", async () => {
    const report = await Effect.runPromise(
      start(
        [
          { name: "lib.quill", source: `pub greeting = "hello from lib"` },
          {
            name: "main.quill",
            source: `import "lib.quill" { greeting }
service out : { printLine: string -> unit }
main = out.printLine(greeting)`,
          },
        ],
        "main.js",
        printStub,
      ),
    );
    expect(report.events.flatMap((event) => (event._tag === "Print" ? [event.text] : []))).toEqual([
      "hello from lib",
    ]);
    expect(report.ending).toEqual({ kind: "success", value: { _tag: "unit" } });
  });

  it("runs the typed failure fixture: the failure is handled and the call log has two calls", async () => {
    const report = await Effect.runPromise(jDoFailure(printStub));
    expect(report.ending.kind).toBe("success");
    expect(report.events.map((event) => event._tag)).toEqual([
      "lookup",
      "Print",
      "Call",
      "raised",
      "caught",
      "lookup",
      "Print",
      "Call",
    ]);
    expect(report.events.filter((event) => event._tag === "Call")).toEqual([
      { _tag: "Call", call: printLine("before") },
      { _tag: "Call", call: printLine("stopped: middle step") },
    ]);
    expect(
      report.events.filter((event) => event._tag === "raised" || event._tag === "caught"),
    ).toHaveLength(2);
  });

  it("runs a named binding, and shows a typed failure as channel fail with its tag", async () => {
    const report = await Effect.runPromise(
      start(
        [
          {
            name: "main.quill",
            source: `error Oops { why: string }
main = ok("unused")
bad = do { err(Oops { why: "x" }) }`,
          },
        ],
        "main.js",
        `export default () => ({})`,
        { binding: "bad" },
      ),
    );
    expect(report.ending).toEqual({
      kind: "failure",
      channel: "fail",
      error: { _tag: "tagged", tag: "Oops", fields: [{ name: "why", value: text("x") }] },
    });
  });

  // Skipped until the run forms exist: a host callback that returns Effect has no path
  // since the dispatcher was removed, and F1 refuses the declaration below. The test
  // returns with a runner that carries the callback.
  it.skip("keeps a queued animation callback out of the message stream after main ends", async () => {
    const report = await Effect.runPromise(
      start(
        [
          {
            name: "main.quill",
            source: `import foreign js global {
  raf : (float -> Effect<{}, never, unit>) -> Effect<{}, never, int> as "requestAnimationFrame"
}
main = do { raf(timestamp -> ok(())), ok(()) }`,
          },
        ],
        "main.js",
        `export default () => {
          globalThis.requestAnimationFrame = (callback) => {
            setTimeout(() => callback(16), 10);
            return 1;
          };
          return {};
        }`,
      ),
    );

    expect(report.ending).toEqual({ kind: "success", value: { _tag: "unit" } });
    // The frame posts these events to the page, and structured clone rejects a symbol.
    expect(() => structuredClone(report.events)).not.toThrow();
    expect(
      report.events.some((event) => event._tag === "lookup" && event.label === "Symbol(Scope)"),
    ).toBe(true);
  });

  it("keeps the runtime's defect and records a missing capability as a fault", async () => {
    const report = await Effect.runPromise(jDoFailure(`export default () => ({})`));
    expect(report.ending).toEqual({
      kind: "failure",
      channel: "die",
      defect: text("the row has no service named out"),
    });
    expect(report.events.filter((event) => event._tag === "Fault")).toEqual([
      { _tag: "Fault", fault: { _tag: "MissingCapability", label: "out" } },
    ]);
  });

  it("reports an integer overflow in a top-level initializer as a failure to start, at its position", async () => {
    // The check throws while the module is imported, before any binding is run.
    const error = await fails(
      start(
        [{ name: "main.quill", source: `main = ok(9007199254740991 + 1)` }],
        "main.js",
        printStub,
      ),
    );
    expect(error).toMatchObject({
      _tag: "LoadFailed",
      what: "module",
      message: "Error: int + out of range: 9007199254740991 + 1",
      site: { module: "main.js", line: 4, column: 42 },
    });
  });

  it("records a function the capability lacks as a fault", async () => {
    const report = await Effect.runPromise(jDoFailure(`export default () => ({ out: {} })`));
    expect(report.ending.kind).toBe("failure");
    expect(report.events.filter((event) => event._tag === "Fault")).toEqual([
      { _tag: "Fault", fault: { _tag: "MissingCapability", label: "out", fn: "printLine" } },
    ]);
  });

  it("keeps the log of a run whose stub threw on the second call", async () => {
    const report = await Effect.runPromise(
      jDoFailure(`export default (io) => {
        let n = 0
        return { out: { printLine(s) { io.print(s); if (++n === 2) throw new Error("boom"); return null } } }
      }`),
    );
    expect(report.events.filter((event) => event._tag === "Print")).toEqual([
      { _tag: "Print", text: "before" },
      { _tag: "Print", text: "stopped: middle step" },
    ]);
    expect(report.events.filter((event) => event._tag === "Call")).toEqual([
      { _tag: "Call", call: printLine("before") },
      {
        _tag: "Call",
        call: {
          label: "out",
          fn: "printLine",
          args: [text("stopped: middle step")],
          thrown: "Error: boom",
        },
      },
    ]);
    expect(report.events.at(-1)).toEqual({
      _tag: "Fault",
      fault: { _tag: "HostThrew", label: "out", fn: "printLine", message: "Error: boom" },
    });
    expect(report.ending.kind).toBe("failure");
  });

  it("ends a run that never returns with a Timeout and keeps what it did", async () => {
    // The total deadline starts before the worker reaches the first print. Allow
    // worker startup under load; once the second call spins, the watchdog ends it.
    const timeoutMs = 10_000;
    const report = await Effect.runPromise(
      jDoFailure(
        `export default (io) => ({ out: { printLine(s) { io.print(s); if (s !== "before") while (true) {}; return null } } })`,
        timeoutMs,
      ),
    );
    expect(report.ending).toEqual({ kind: "timeout", ms: timeoutMs });
    expect(report.events.flatMap((event) => (event._tag === "Print" ? [event.text] : []))).toEqual([
      "before",
      "stopped: middle step",
    ]);
    expect(report.events.filter((event) => event._tag === "Call")).toEqual([
      { _tag: "Call", call: printLine("before") },
    ]);
  }, 15_000);

  it("reports LoadFailed when the host source is not a module of the right shape", async () => {
    const error = await fails(jDoFailure(`export default 3`));
    expect(error).toMatchObject({ _tag: "LoadFailed", what: "host" });
  });

  it("reports LoadFailed for a binding that is not an Effect, or does not exist", async () => {
    const files = [{ name: "main.quill", source: `pub greeting = "hi"\nmain = ok(greeting)` }];
    const stub = `export default () => ({})`;
    expect(await fails(start(files, "main.js", stub, { binding: "greeting" }))).toMatchObject({
      _tag: "LoadFailed",
      what: "module",
      message: expect.stringContaining("not an Effect"),
    });
    expect(await fails(start(files, "main.js", stub, { binding: "nope" }))).toMatchObject({
      _tag: "LoadFailed",
      what: "module",
    });
  });
});
