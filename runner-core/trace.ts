import { originalPositionFor, TraceMap } from "@jridgewell/trace-mapping";
import type { FileResult, Node, Span } from "./contract";
import { indexToByte } from "./offsets";
import type { TraceEvent } from "./protocol";

export interface MappedTrace {
  readonly event: TraceEvent;
  readonly file?: string;
  readonly span?: Span;
  readonly before?: ReadonlyArray<string> | undefined;
  readonly after?: ReadonlyArray<string> | undefined;
}

/** Decode source maps once per run, then use them to map each Worker frame by exact start. */
export const createTraceMapper = (
  files: ReadonlyArray<FileResult>,
  sources: ReadonlyMap<string, string>,
): ((event: TraceEvent) => MappedTrace) => {
  const decoded = new Map<string, TraceMap>();
  for (const file of files) {
    if (file.sourceMap === undefined) continue;
    try {
      decoded.set(file.name, new TraceMap(file.sourceMap));
    } catch {
      // An invalid map makes only this file's trace sites unavailable.
    }
  }
  return (event) => mapTraceEvent(event, files, sources, decoded);
};

const mapTraceEvent = (
  event: TraceEvent,
  files: ReadonlyArray<FileResult>,
  sources: ReadonlyMap<string, string>,
  decoded: ReadonlyMap<string, TraceMap>,
): MappedTrace => {
  if (event.site === undefined) return { event };
  const moduleName = event.site.module;
  const file = files.find((candidate) => candidate.module === moduleName);
  if (file?.sourceMap === undefined || file.checked === undefined) return { event };

  const traceMap = decoded.get(file.name);
  if (traceMap === undefined) return { event };
  const original = originalPositionFor(traceMap, {
    line: event.site.line + 1,
    column: event.site.column,
  });
  if (original.source === null || original.line === null || original.column === null)
    return { event };
  const source = sources.get(file.name);
  if (source === undefined) return { event };
  const generatedSource = original.source.replace(/^\.\//, "");
  if (generatedSource !== file.name && !file.name.endsWith(`/${generatedSource}`)) return { event };

  const lineStart = lineOffset(source, original.line);
  if (lineStart === undefined) return { event };
  const line = source.split("\n")[original.line - 1] ?? "";
  const offset = indexToByte(source, lineStart + Math.min(original.column, line.length));
  const path = findPath(file.checked, offset);

  // An Effect match compiles to one handler, which reports at the match. A catch is
  // placed on the arm whose pattern names the failure's tag, and on the whole match
  // when no arm names it (a catch-all or an or-pattern took it); a pass is placed on
  // the match it went through.
  if (event._tag === "caught" || event._tag === "passed") {
    const match = [...path].reverse().find((candidate) => candidate.kind === "match");
    if (match === undefined) return { event };
    const scrutinee = match.children?.find((child) => child.role === "scrutinee");
    const arm =
      event._tag === "caught"
        ? match.children?.find(
            (child) =>
              child.kind === "arm" &&
              child.children?.some((part) => part.kind === "pattern" && part.text === event.tag),
          )
        : undefined;
    return {
      event,
      file: file.name,
      span: (arm ?? match).span,
      before: scrutinee?.effect?.e.tags,
      after: match.effect?.e.tags,
    };
  }
  const node =
    event._tag === "raised"
      ? ([...path].reverse().find((candidate) => candidate.kind === "call") ?? path.at(-1))
      : ([...path].reverse().find((candidate) => candidate.kind === "foreign") ?? path.at(-1));
  if (node === undefined) return { event };
  const errors = node.effect?.e.tags;
  return {
    event,
    file: file.name,
    span: node.span,
    ...(errors === undefined ? {} : { before: errors, after: errors }),
  };
};

const findPath = (root: Node, offset: number): ReadonlyArray<Node> => {
  const path: Array<Node> = [];
  const visit = (node: Node): boolean => {
    path.push(node);
    const children = (node.children ?? [])
      .filter(
        (candidate) => candidate.span.start.offset <= offset && candidate.span.end.offset >= offset,
      )
      .toSorted(
        (left, right) =>
          Number(right.span.start.offset === offset) - Number(left.span.start.offset === offset) ||
          left.span.end.offset -
            left.span.start.offset -
            (right.span.end.offset - right.span.start.offset),
      );
    for (const child of children) {
      if (visit(child)) return true;
    }
    if (node.span.start.offset === offset) return true;
    path.pop();
    return false;
  };
  visit(root);
  return path;
};

const lineOffset = (source: string, line: number): number | undefined => {
  if (line < 1) return undefined;
  let offset = 0;
  for (let current = 1; current < line; current++) {
    const newline = source.indexOf("\n", offset);
    if (newline < 0) return undefined;
    offset = newline + 1;
  }
  return offset;
};
