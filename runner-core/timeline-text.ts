import type { Display, HostFault, RunExit, TimelineEvent } from "./protocol";

export const timelineText = (events: ReadonlyArray<TimelineEvent>): string =>
  events.map(eventText).join("\n");

// One line for how the run ended, after the timeline. Each failure channel has its own word,
// so a fail, a defect and an interrupt read differently in the output.
export const exitText = (exit: RunExit): string => {
  if (exit.kind === "success") return `result: ${displayLine(exit.value)}`;
  switch (exit.channel) {
    case "fail":
      return `failure: ${displayLine(exit.error)}`;
    case "die":
      return `defect: ${displayLine(exit.defect)}`;
    case "interrupt":
      return `interrupted by: ${displayLine(exit.interruptedBy)}`;
    default: {
      const exhaustive: never = exit;
      return exhaustive;
    }
  }
};

export const callText = (call: Extract<TimelineEvent, { readonly _tag: "Call" }>["call"]): string =>
  `${call.label}.${call.fn}(${call.args.map((value) => preview(value)).join(", ")})`;

export const faultText = (fault: HostFault): string =>
  fault._tag === "MissingCapability"
    ? fault.fn === undefined
      ? `the host source has no capability "${fault.label}"`
      : `the capability "${fault.label}" has no function "${fault.fn}"`
    : `${fault.label}.${fault.fn} threw: ${fault.message}`;

export const preview = (display: Display, limit = 60): string => {
  const text = displayLine(display);
  return text.length > limit ? `${text.slice(0, limit - 1)}…` : text;
};

export const displayLine = (display: Display): string => {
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
        : `${display.tag} { ${display.fields.map(({ name, value }) => `${name}: ${displayLine(value)}`).join(", ")} }`;
    case "record":
      return `{ ${display.fields.map(({ name, value }) => `${name}: ${displayLine(value)}`).join(", ")} }`;
    case "list":
      return `[${display.items.map(displayLine).join(", ")}]`;
    case "map":
      return `{${display.entries.map(({ key, value }) => `${displayLine(key)} => ${displayLine(value)}`).join(", ")}}`;
    case "ref":
      return `ref #${display.id} ${displayLine(display.value)}`;
    case "function":
      return `<function ${display.name}>`;
    case "opaque":
      return `<${display.description}>`;
    default: {
      const exhaustive: never = display;
      return exhaustive;
    }
  }
};

const eventText = (event: TimelineEvent): string => {
  switch (event._tag) {
    case "Call":
      return callText(event.call);
    case "Print":
      return event.text;
    case "Fault":
      return faultText(event.fault);
    case "raised":
      return `${event.defect ? "defect" : "failure"}: ${preview(event.value)}`;
    case "caught":
      return `caught ${event.tag}`;
    case "passed":
      return `passed ${event.tag} to ${event.handles.join(" | ")}`;
    case "lookup":
      return `lookup ${event.label}`;
    default: {
      const exhaustive: never = event;
      return exhaustive;
    }
  }
};
