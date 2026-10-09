import { describe, expect, it } from "vitest";
import type { Node, Position } from "@quill/runner-core/contract";
import { typeHover } from "./hover";
import { pathAt, pathTo, typedAt } from "./spans";

const at = (offset: number): Position => ({ line: 1, col: offset + 1, offset });
const node = (
  kind: string,
  start: number,
  end: number,
  rest: { type?: string; children?: ReadonlyArray<Node> } = {},
): Node => ({ kind, span: { start: at(start), end: at(end) }, ...rest });

// `f(ab, c)` in bytes: call 0..8, name f 0..1, argument ab 2..4, argument c 6..7.
const f = node("name", 0, 1, { type: "int -> int" });
const ab = node("name", 2, 4, { type: "int" });
const c = node("name", 6, 7, { type: "int" });
const call = node("call", 0, 8, { type: "int", children: [f, ab, c] });
const arm = node("arm", 0, 8, { children: [call] });
const root = node("program", 0, 8, { children: [arm] });

describe("pathAt", () => {
  it("descends to the innermost node that covers a point", () => {
    expect(pathAt(root, 3, 3)).toEqual([root, arm, call, ab]);
  });

  it("stops at the parent when no child covers the point", () => {
    expect(pathAt(root, 5, 5)).toEqual([root, arm, call]);
  });

  it("finds the name just before a point at the end of its span", () => {
    expect(pathAt(root, 4, 4)).toEqual([root, arm, call, ab]);
  });

  it("prefers the node a point starts to the node it ends", () => {
    expect(pathAt(root, 2, 2).at(-1)).toBe(ab);
  });

  it("covers a range with the innermost node that contains all of it", () => {
    expect(pathAt(root, 2, 4).at(-1)).toBe(ab);
    expect(pathAt(root, 2, 7).at(-1)).toBe(call);
  });

  it("is empty outside the root", () => {
    expect(pathAt(root, 9, 9)).toEqual([]);
  });
});

describe("pathTo", () => {
  it("finds a node by identity", () => {
    expect(pathTo(root, c)).toEqual([root, arm, call, c]);
  });
  it("is empty for a node of another tree", () => {
    expect(pathTo(root, node("name", 6, 7))).toEqual([]);
  });
});

describe("typedAt", () => {
  it("walks up from a node that has no type", () => {
    const pattern = node("pattern", 0, 4);
    const tree = node("program", 0, 8, {
      children: [node("arm", 0, 8, { type: "string", children: [pattern] })],
    });
    expect(typedAt(tree, 1)?.type).toBe("string");
  });
  it("is undefined when nothing on the way has a type", () => {
    expect(typedAt(node("program", 0, 8, { children: [node("arm", 0, 8)] }), 1)).toBeUndefined();
  });
});

describe("typeHover", () => {
  it("shows the expression as written and its type, in editor indexes", () => {
    // "é" is two bytes, so the node at bytes 4..5 is the index range 3..4.
    const source = "éa b";
    const tree = node("program", 0, 5, { children: [node("name", 4, 5, { type: "bool" })] });
    expect(typeHover(source, tree, 3)).toEqual({ from: 3, to: 4, text: "b : bool" });
  });
});
