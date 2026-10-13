import { describe, expect, it } from "vitest";
import type { FileResult, Node } from "./contract";
import { createTraceMapper } from "./trace";

const position = (line: number, col: number, offset: number) => ({ line, col, offset });
const span = (from: number, to: number) => ({
  start: position(1, from + 1, from),
  end: position(1, to + 1, to),
});

describe("mapTraceEvent", () => {
  it("maps a site through the module source map and reads E from the match's checked nodes", () => {
    const scrutinee: Node = {
      kind: "call",
      role: "scrutinee",
      span: span(0, 30),
      effect: {
        arity: 0,
        a: "unit",
        e: { tags: ["NoSuchFile", "ParseError"] },
        r: { capabilities: [] },
      },
    };
    const arm: Node = { kind: "arm", span: span(10, 30), children: [] };
    const match: Node = {
      kind: "match",
      span: span(0, 30),
      effect: {
        arity: 0,
        a: "unit",
        e: { tags: ["ParseError"] },
        r: { capabilities: [] },
      },
      children: [scrutinee, arm],
    };
    const file: FileResult = {
      name: "main.quill",
      module: "main.js",
      bindings: [],
      sourceMap: JSON.stringify({
        version: 3,
        sources: ["main.quill"],
        sourcesContent: ["abcdefghij catch"],
        names: [],
        mappings: "AAAU",
      }),
      // The checked root span follows binding order and need not enclose every child.
      checked: { kind: "program", span: span(0, 5), children: [match] },
    };
    const mapTrace = createTraceMapper([file], new Map([["main.quill", "abcdefghij catch"]]));
    const mapped = mapTrace({
      _tag: "caught",
      tag: "NoSuchFile",
      site: { module: "main.js", line: 0, column: 0 },
    });
    expect(mapped.span).toEqual(arm.span);
    expect(mapped.before).toEqual(["NoSuchFile", "ParseError"]);
    expect(mapped.after).toEqual(["ParseError"]);
  });
});
