// A RunReport reduced to what the Output pane draws, and a Display reduced to what a row of
// the tree shows. No view code here: the pane renders what these return.
import type { Call, Display, HostFault, TimelineEvent } from "@quill/runner-core/protocol";
import { displayLine, preview } from "@quill/runner-core/timeline-text";
import type { Ending } from "../runner/protocol";

/** One line of the call log: a call, or a host fault, in event order. */
export type LogEntry =
  | { readonly kind: "call"; readonly call: Call }
  | { readonly kind: "fault"; readonly fault: HostFault };

export function callLog(events: ReadonlyArray<TimelineEvent>): ReadonlyArray<LogEntry> {
  return events.flatMap((event): ReadonlyArray<LogEntry> => {
    switch (event._tag) {
      case "Call":
        return [{ kind: "call", call: event.call }];
      case "Fault":
        return [{ kind: "fault", fault: event.fault }];
      case "Print":
      case "raised":
      case "caught":
      case "passed":
      case "lookup":
        return [];
      default: {
        const exhaustive: never = event;
        return exhaustive;
      }
    }
  });
}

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
      return display.entries.map((e) => ({ label: displayLine(e.key), value: e.value }));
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
    case "interrupted":
      return { tone: "cut", headline: "was interrupted", detail: "You stopped the program." };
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
