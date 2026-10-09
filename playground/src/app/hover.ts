// The type shown when the pointer rests on an expression: the innermost checked node under it.
import type { Node } from "@quill/runner-core/contract";
import { indexToByte } from "@quill/runner-core/offsets";
import { spanToRange, typedAt, type IndexRange } from "./spans";

/** What to show over the text between `from` and `to` while the pointer rests on it. */
export interface Hover extends IndexRange {
  readonly text: string;
}

const snippetLimit = 40;

/**
 * The hover for the UTF-16 `index` of `source`, which must be the text `checked` was computed
 * from. The text is the expression as written, cut short if it is long, and its type.
 */
export function typeHover(source: string, checked: Node, index: number): Hover | undefined {
  const found = typedAt(checked, indexToByte(source, index));
  if (found === undefined) return undefined;
  const range = spanToRange(source, found.node.span);
  const written = source.slice(range.from, range.to).replace(/\s+/g, " ").trim();
  const snippet =
    written.length > snippetLimit ? `${written.slice(0, snippetLimit - 1)}…` : written;
  return { ...range, text: `${snippet} : ${found.type}` };
}
