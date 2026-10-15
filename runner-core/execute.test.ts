import { mkdtempSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { pathToFileURL } from "node:url";
import { afterAll, describe, expect, it } from "vitest";
import { execute, parseStackSite } from "./execute";
import type { TimelineEvent } from "./protocol";

describe("parseStackSite", () => {
  it("maps Chromium and Firefox frames to a published module position", () => {
    const entry = "https://quill.test/quill-run/abc/main.js";
    expect(
      parseStackSite("Error\n    at Fail (https://quill.test/quill-run/abc/main.js:12:7)", entry),
    ).toEqual({ module: "main.js", line: 11, column: 6 });
    expect(parseStackSite("Fail@https://quill.test/quill-run/abc/main.js:12:7", entry)).toEqual({
      module: "main.js",
      line: 11,
      column: 6,
    });
  });

  it("reads the location of V8's async frames, and ignores one outside the published tree", () => {
    const entry = "file:///tmp/quill-pub/main.js";
    expect(parseStackSite("Error\n    at async file:///tmp/quill-pub/lib.js:3:4", entry)).toEqual({
      module: "lib.js",
      line: 2,
      column: 3,
    });
    expect(
      parseStackSite("Error\n    at async file:///home/dan/vitest.js:3:4", entry),
    ).toBeUndefined();
  });
});

const runtimeUrl = new URL("../runtime/js/index.js", import.meta.url).href;
// An emitted module opens its body with this call (runtime/js/evaluation.js). It is on one
// line, so the module's own code keeps its line numbers from 1.
const started = `import { ModuleStarted } from "${runtimeUrl}"; ModuleStarted();\n`;
const publishedDirs: Array<string> = [];

afterAll(() => {
  for (const dir of publishedDirs) rmSync(dir, { recursive: true, force: true });
});

// Writes a published module tree to a fresh directory and returns the URL of its entry.
const publish = (files: Record<string, string>): string => {
  const dir = mkdtempSync(join(tmpdir(), "quill-execute-test-"));
  publishedDirs.push(dir);
  writeFileSync(join(dir, "package.json"), '{"type":"module"}');
  for (const [name, source] of Object.entries(files)) writeFileSync(join(dir, name), source);
  return pathToFileURL(join(dir, "main.js")).href;
};

describe("execute", () => {
  it("reports a throw in a module's top-level code as a defect at its position, not as a load failure", async () => {
    const entryUrl = publish({
      "main.js": `${started}export const main = 1;\nthrow new RangeError("initializer failed");\n`,
    });
    const events: Array<TimelineEvent> = [];
    const result = await execute(
      { entryUrl, runtimeUrl, hostSource: "", binding: "main" },
      (event) => events.push(event),
    );
    expect(result).toEqual({
      kind: "completed",
      exit: {
        kind: "failure",
        channel: "die",
        defect: { _tag: "string", value: "RangeError: initializer failed" },
      },
      durationMs: 0,
    });
    expect(events).toEqual([
      {
        _tag: "raised",
        defect: true,
        value: { _tag: "string", value: "RangeError: initializer failed" },
        site: { module: "main.js", line: 2, column: 6 },
      },
    ]);
  });

  it("reports a non-Error throw from top-level code as a defect with no site", async () => {
    const entryUrl = publish({ "main.js": `${started}throw "boom";\n` });
    const events: Array<TimelineEvent> = [];
    const result = await execute(
      { entryUrl, runtimeUrl, hostSource: "", binding: "main" },
      (event) => events.push(event),
    );
    expect(result).toMatchObject({
      kind: "completed",
      exit: { kind: "failure", channel: "die", defect: { _tag: "string", value: "boom" } },
    });
    expect(events).toEqual([
      { _tag: "raised", defect: true, value: { _tag: "string", value: "boom" } },
    ]);
  });

  it("reports a rerun of an entry whose top-level code threw as the same defect", async () => {
    const entryUrl = publish({
      "main.js": `${started}export const main = 1;\nthrow new RangeError("initializer failed");\n`,
    });
    const defect = { _tag: "string", value: "RangeError: initializer failed" };
    for (let run = 0; run < 2; run++) {
      const events: Array<TimelineEvent> = [];
      const result = await execute(
        { entryUrl, runtimeUrl, hostSource: "", binding: "main" },
        (event) => events.push(event),
      );
      expect(result).toMatchObject({
        kind: "completed",
        exit: { kind: "failure", channel: "die", defect },
      });
      expect(events).toEqual([
        {
          _tag: "raised",
          defect: true,
          value: defect,
          site: { module: "main.js", line: 2, column: 6 },
        },
      ]);
    }
  });

  it("reports a throw from a nested module inside the published tree at that module's position", async () => {
    const entryUrl = publish({
      "main.js": `${started}import "./lib.js";\nexport const main = 1;\n`,
      "lib.js": `${started}throw new RangeError("lib failed");\n`,
    });
    const events: Array<TimelineEvent> = [];
    const result = await execute(
      { entryUrl, runtimeUrl, hostSource: "", binding: "main" },
      (event) => events.push(event),
    );
    expect(result).toMatchObject({
      kind: "completed",
      exit: {
        kind: "failure",
        channel: "die",
        defect: { _tag: "string", value: "RangeError: lib failed" },
      },
    });
    expect(events).toEqual([
      {
        _tag: "raised",
        defect: true,
        value: { _tag: "string", value: "RangeError: lib failed" },
        site: { module: "lib.js", line: 1, column: 6 },
      },
    ]);
  });

  it("reports a throw from a dependency outside the published tree as a defect once a program module has started", async () => {
    const outsideUrl = publish({ "main.js": `throw new RangeError("outside failed");\n` });
    const entryUrl = publish({
      "main.js": `import "./first.js";\nimport ${JSON.stringify(outsideUrl)};\nexport const main = 1;\n`,
      "first.js": started,
    });
    const events: Array<TimelineEvent> = [];
    const result = await execute(
      { entryUrl, runtimeUrl, hostSource: "", binding: "main" },
      (event) => events.push(event),
    );
    expect(result).toMatchObject({
      kind: "completed",
      exit: {
        kind: "failure",
        channel: "die",
        defect: { _tag: "string", value: "RangeError: outside failed" },
      },
    });
    expect(events).toEqual([
      {
        _tag: "raised",
        defect: true,
        value: { _tag: "string", value: "RangeError: outside failed" },
      },
    ]);
  });

  it("reports a module that does not parse as a load failure", async () => {
    const entryUrl = publish({ "main.js": `export const main = (\n` });
    const result = await execute(
      { entryUrl, runtimeUrl, hostSource: "", binding: "main" },
      () => {},
    );
    expect(result).toEqual({
      kind: "loadFailed",
      what: "module",
      // The parser's wording differs by loader (node, or vite under vitest); the classification is what is pinned.
      message: expect.any(String),
    });
  });

  it("reports a module that cannot be found as a load failure", async () => {
    const entryUrl = publish({});
    const result = await execute(
      {
        entryUrl: new URL("missing.js", entryUrl).href,
        runtimeUrl,
        hostSource: "",
        binding: "main",
      },
      () => {},
    );
    expect(result).toEqual({
      kind: "loadFailed",
      what: "module",
      message: expect.stringContaining("missing.js"),
    });
  });
});
