// Finding the node at a place in the source. A tree's spans are UTF-8 byte offsets into the text
// the compiler saw; the editor speaks UTF-16 indexes into the text it shows. Everything here is in
// bytes, and `indexToByte` / `byteToIndex` (@quill/runner-core/offsets.ts) are the two doors.
import type { Node, Span } from "@quill/runner-core/contract";
import { byteToIndex } from "@quill/runner-core/offsets";

export interface IndexRange {
  readonly from: number;
  readonly to: number;
}

/** A span as UTF-16 indexes into `source`, which must be the text the span was computed from. */
export const spanToRange = (source: string, span: Span): IndexRange => ({
  from: byteToIndex(source, span.start.offset),
  to: byteToIndex(source, span.end.offset),
});

/**
 * The chain of nodes from `root` down to the innermost node that covers the byte range
 * `[start, end]`, outermost first. Empty when `root` does not cover it.
 *
 * A point (`start === end`) at the exact end of a node still counts as inside it when no node
 * covers the point from the inside, so a cursor just after a name finds the name.
 */
export function pathAt(root: Node, start: number, end: number): ReadonlyArray<Node> {
  if (!covers(root, start, end, true)) return [];
  const path = [root];
  for (;;) {
    const children = path[path.length - 1]?.children ?? [];
    const next =
      children.find((child) => covers(child, start, end, false)) ??
      children.find((child) => covers(child, start, end, true));
    if (!next) return path;
    path.push(next);
  }
}

/** The chain from `root` down to `target`, found by identity. Empty when `target` is not below `root`. */
export function pathTo(root: Node, target: Node): ReadonlyArray<Node> {
  if (root === target) return [root];
  for (const child of root.children ?? []) {
    const below = pathTo(child, target);
    if (below.length > 0) return [root, ...below];
  }
  return [];
}

/**
 * The innermost node at a byte offset that has a printed type, with that type. The checked tree
 * gives a type to every expression and binding, but not to a pattern, a field, or a step, so the
 * walk goes up from the innermost node until it meets one that has one.
 */
export function typedAt(
  root: Node,
  offset: number,
): { readonly node: Node; readonly type: string } | undefined {
  for (const node of pathAt(root, offset, offset).toReversed()) {
    if (node.type !== undefined) return { node, type: node.type };
  }
  return undefined;
}

// A range is covered when it lies inside the span. A point is covered when it is before the span's
// end, or, for `closed`, on it.
const covers = (node: Node, start: number, end: number, closed: boolean): boolean => {
  const from = node.span.start.offset;
  const to = node.span.end.offset;
  if (from > start) return false;
  if (start < end) return end <= to;
  return closed ? start <= to : start < to;
};
