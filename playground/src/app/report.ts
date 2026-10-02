// A RunReport reduced to what the Output pane draws, and a Display reduced to what a row of
// the tree shows. No view code here: the pane renders what these return.
import type { Call, Display, Ending, HostFault, RunReport } from "../runner/protocol";

/** One line of the call log: a call, or a host fault drawn at the place it happened. */
export type LogEntry =
  | { readonly kind: "call"; readonly call: Call }
  | { readonly kind: "fault"; readonly fault: HostFault };

/**
 * The calls in order with each fault in the place it happened. A fault's `at` is the number of
 * calls logged when it was recorded, so a fault about a call that never completed (a missing
 * capability) sits before the call at that index, and a fault about a call that threw sits after
 * that call, which is the one at that index.
 */
export function callLog(report: Pick<RunReport, "calls" | "faults">): ReadonlyArray<LogEntry> {
  const at = (index: number, threw: boolean) =>
    report.faults
      .filter((f) => f.at === index && (f.fault._tag === "HostThrew") === threw)
      .map((f): LogEntry => ({ kind: "fault", fault: f.fault }));
  return [
    ...report.calls.flatMap((call, index): ReadonlyArray<LogEntry> => [
      ...at(index, false),
      { kind: "call", call },
      ...at(index, true),
    ]),
    ...at(report.calls.length, false),
  ];
}

export const faultText = (fault: HostFault): string =>
  fault._tag === "MissingCapability"
    ? fault.fn === undefined
      ? `the host source has no capability "${fault.label}"`
      : `the capability "${fault.label}" has no function "${fault.fn}"`
    : `${fault.label}.${fault.fn} threw: ${fault.message}`;

/** `label.fn(arg, arg)`, as the call log shows a call. */
export const callText = (call: Call): string =>
  `${call.label}.${call.fn}(${call.args.map((a) => preview(a)).join(", ")})`;

const previewLimit = 60;

/** A Display on one line. A long one is cut short, because the tree below it shows the rest. */
export function preview(display: Display, limit: number = previewLimit): string {
  const text = oneLine(display);
  return text.length > limit ? `${text.slice(0, limit - 1)}…` : text;
}

const oneLine = (display: Display): string => {
  switch (display._tag) {
    case "unit":
      return "()";
    case "string":
      return JSON.stringify(display.value);
    case "number":
    case "bool":
      return String(display.value);
    case "bytes":
      return `<${display.value.length} bytes>`;
    case "tagged":
      return display.fields.length === 0
        ? display.tag
        : `${display.tag} { ${display.fields.map((f) => `${f.name}: ${oneLine(f.value)}`).join(", ")} }`;
    case "record":
      return `{ ${display.fields.map((f) => `${f.name}: ${oneLine(f.value)}`).join(", ")} }`;
    case "list":
      return `[${display.items.map(oneLine).join(", ")}]`;
    case "map":
      return `{${display.entries.map((e) => `${oneLine(e.key)} => ${oneLine(e.value)}`).join(", ")}}`;
    case "ref":
      return `ref #${display.id} ${oneLine(display.value)}`;
    case "function":
      return `<function ${display.name}>`;
    case "opaque":
      return `<${display.description}>`;
  }
};

/** What a tree row of `display` expands into: a label for the row and the value under it. */
export interface Child {
  readonly label: string;
  readonly value: Display;
}

export function children(display: Display): ReadonlyArray<Child> {
  switch (display._tag) {
    case "tagged":
    case "record":
      return display.fields.map((f) => ({ label: f.name, value: f.value }));
    case "list":
      return display.items.map((value, index) => ({ label: String(index), value }));
    case "map":
      return display.entries.map((e) => ({ label: oneLine(e.key), value: e.value }));
    case "ref":
      return [{ label: "value", value: display.value }];
    default:
      return [];
  }
}

/** How a run ended, as the pane shows it: a headline, and the value behind it when there is one. */
export interface EndingView {
  readonly tone: "ok" | "error" | "cut";
  readonly headline: string;
  readonly channel?: "fail" | "die" | "interrupt";
  readonly value?: Display;
  readonly detail?: string;
}

export function endingView(ending: Ending): EndingView {
  switch (ending.kind) {
    case "success":
      return { tone: "ok", headline: "succeeded", value: ending.value };
    case "failure":
      return ending.channel === "fail"
        ? {
            tone: "error",
            headline: "failed with a typed error",
            channel: "fail",
            value: ending.error,
          }
        : ending.channel === "die"
          ? { tone: "error", headline: "died with a defect", channel: "die", value: ending.defect }
          : {
              tone: "error",
              headline: "was interrupted",
              channel: "interrupt",
              value: ending.interruptedBy,
            };
    case "timeout":
      return {
        tone: "cut",
        headline: `timed out after ${ending.ms} ms`,
        detail: "The Worker was stopped. What it did before that is below.",
      };
    case "crashed":
      return { tone: "cut", headline: "the Worker crashed", detail: ending.message };
  }
}

/** What an open tree row shows for a value that has things inside it. */
export const shape = (display: Display): string => {
  switch (display._tag) {
    case "tagged":
      return display.tag;
    case "record":
      return "record";
    case "list":
      return `list (${display.items.length})`;
    case "map":
      return `map (${display.entries.length})`;
    case "ref":
      return `ref #${display.id}`;
    default:
      return preview(display);
  }
};
