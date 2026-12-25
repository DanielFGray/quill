import { For, Show, createSignal, untrack } from "solid-js";
import type { Call, Display, TimelineEvent } from "@quill/runner-core/protocol";
import type { RunReport } from "../runner/protocol";
import { callText, faultText, preview } from "@quill/runner-core/timeline-text";
import { children, endingView } from "./report";
import type { MappedTrace } from "@quill/runner-core/trace";
import type { Runner } from "./run";

/**
 * The latest run: how it ended, the calls it made with each host fault beside the call it
 * belongs to, what it printed, and how long it took.
 */
export function Output(props: {
  runner: Runner;
  traces: ReadonlyMap<number, MappedTrace>;
  selectedTrace?: number | undefined;
  onTraceSelect: (id: number, trace: MappedTrace) => void;
}) {
  const finished = () => {
    const state = props.runner.state();
    return state._tag === "Finished" ? state : undefined;
  };
  const notRun = () => {
    const state = props.runner.state();
    return state._tag === "NotRun" ? state : undefined;
  };
  return (
    <div class="output" role="region" aria-label="Run output">
      <Show when={props.runner.state()._tag === "Idle"}>
        <p class="muted">Press Run to run a binding. Its report appears here.</p>
      </Show>
      <Show when={props.runner.state()._tag === "Running"}>
        <p class="muted">Running…</p>
      </Show>
      {/* Keyed: a report is a snapshot of one run, so its view is built from that run's
          state value and rebuilt for the next, never read through a narrowed accessor
          after the state has moved on. */}
      <Show when={notRun()} keyed>
        {(state) => <p class="failure">Nothing ran: {state.error.message}</p>}
      </Show>
      <Show when={finished()} keyed>
        {(state) => (
          <ReportView
            binding={state.binding}
            report={state.report}
            traces={props.traces}
            selectedTrace={props.selectedTrace}
            onTraceSelect={props.onTraceSelect}
          />
        )}
      </Show>
    </div>
  );
}

function ReportView(props: {
  binding: string;
  report: RunReport;
  traces: ReadonlyMap<number, MappedTrace>;
  selectedTrace?: number | undefined;
  onTraceSelect: (id: number, trace: MappedTrace) => void;
}) {
  const ending = () => endingView(props.report.ending);
  return (
    <>
      <section>
        <h3>
          {props.binding} <span class={["outcome", ending().tone]}>{ending().headline}</span>
          <Show when={ending().channel}>{(channel) => <span class="badge">{channel()}</span>}</Show>
        </h3>
        <Show when={ending().detail}>{(detail) => <p class="muted">{detail()}</p>}</Show>
        <Show when={ending().value}>{(value) => <ValueTree value={value()} depth={0} />}</Show>
      </section>
      <section>
        <h3>Execution timeline ({props.report.events.length})</h3>
        <Show
          when={props.report.events.length > 0}
          fallback={<p class="muted">The program produced no runtime events.</p>}
        >
          <ol class="calls">
            <For each={props.report.events}>
              {(event, index) => <TimelineRow event={event} id={index()} props={props} />}
            </For>
          </ol>
        </Show>
      </section>
      <section>
        <h3>Printed</h3>
        <Show
          when={props.report.events.some((event) => event._tag === "Print")}
          fallback={<p class="muted">Nothing was printed.</p>}
        >
          <pre class="printed" role="region" aria-label="Printed output">
            {props.report.events
              .flatMap((event) => (event._tag === "Print" ? [event.text] : []))
              .join("\n")}
          </pre>
        </Show>
      </section>
      <p class="muted">{props.report.durationMs.toFixed(1)} ms</p>
    </>
  );
}

function TimelineRow(props: {
  event: TimelineEvent;
  id: number;
  props: {
    traces: ReadonlyMap<number, MappedTrace>;
    selectedTrace?: number | undefined;
    onTraceSelect: (id: number, trace: MappedTrace) => void;
  };
}) {
  const event = untrack(() => props.event);
  const id = untrack(() => props.id);
  const trace = untrack(() => props.props.traces.get(id));
  switch (event._tag) {
    case "Call":
      return <CallRow call={event.call} />;
    case "Print":
      return <li class="timeline-print">Print: {event.text}</li>;
    case "Fault":
      return <li class="fault">⚠ {faultText(event.fault)}</li>;
    case "raised":
    case "caught":
    case "passed":
    case "lookup": {
      if (!trace) return <li class="trace-row">{traceLabel(event)} (source unavailable)</li>;
      const before = trace.before;
      const after = trace.after;
      return (
        <li>
          <button
            class={["trace-row", { selected: props.props.selectedTrace === id }]}
            title={
              trace.span === undefined
                ? trace.event.site === undefined
                  ? "The stack did not include a published module frame"
                  : `${trace.event.site.module}:${trace.event.site.line + 1}:${trace.event.site.column + 1} (source map did not resolve)`
                : `${trace.file}:${trace.span.start.line}:${trace.span.start.col}`
            }
            onClick={() => props.props.onTraceSelect(id, trace)}
          >
            <span>{traceLabel(event)}</span>
            <Show when={before !== undefined && after !== undefined}>
              <span class="trace-errors">
                E {`{${before?.join(", ")}}`} → {`{${after?.join(", ")}}`}
              </span>
            </Show>
          </button>
        </li>
      );
    }
    default: {
      const exhaustive: never = event;
      return exhaustive;
    }
  }
}

const traceLabel = (
  event: Extract<TimelineEvent, { readonly _tag: "raised" | "caught" | "passed" | "lookup" }>,
): string => {
  switch (event._tag) {
    case "raised":
      return `Raised ${event.defect ? "defect" : "failure"}: ${preview(event.value)}`;
    case "caught":
      return `Caught ${event.tag}`;
    case "passed":
      return `Passed ${event.tag} through handler for ${event.handles.join(" | ")}`;
    case "lookup":
      return `Lookup ${event.label}`;
    default: {
      const exhaustive: never = event;
      return exhaustive;
    }
  }
};

// One call: `label.fn(args) → result`, or `✗ message` when the host function threw. It opens
// into the arguments and the result as trees.
function CallRow(props: { call: Call }) {
  const [open, setOpen] = createSignal(false);
  const result = () => ("result" in props.call ? props.call.result : undefined);
  const thrown = () => ("thrown" in props.call ? props.call.thrown : undefined);
  return (
    <li class="call">
      <button class="call-head" onClick={() => setOpen(!open())}>
        <span class="twist">{open() ? "▾" : "▸"}</span>
        <code>
          {callText(props.call)}{" "}
          <Show when={result()} fallback={<span class="failure">✗ {thrown()}</span>}>
            {(value) => <>→ {preview(value())}</>}
          </Show>
        </code>
      </button>
      <Show when={open()}>
        <div class="call-body">
          <For each={props.call.args}>
            {(arg, index) => <ValueTree label={`arg ${index() + 1}`} value={arg} depth={1} />}
          </For>
          <Show when={result()}>
            {(value) => <ValueTree label="result" value={value()} depth={1} />}
          </Show>
        </div>
      </Show>
    </li>
  );
}

// A Display as a collapsible tree. A closed row shows the whole value on one line; an open row
// names the value's shape and lists what is inside it.
function ValueTree(props: { label?: string; value: Display; depth: number }) {
  const [toggled, setToggled] = createSignal<boolean | undefined>(undefined);
  const kids = () => children(props.value);
  const open = () => kids().length > 0 && (toggled() ?? props.depth < 2);
  return (
    <div class="node value">
      <div class="label">
        <button class="twist" disabled={kids().length === 0} onClick={() => setToggled(!open())}>
          {kids().length === 0 ? "·" : open() ? "▾" : "▸"}
        </button>
        <Show when={props.label}>
          <span class="role">{props.label}:</span>
        </Show>
        <span class="text">{open() ? shape(props.value) : preview(props.value, 120)}</span>
      </div>
      <Show when={open()}>
        <div class="children">
          <For each={kids()}>
            {(child) => (
              <ValueTree label={child.label} value={child.value} depth={props.depth + 1} />
            )}
          </For>
        </div>
      </Show>
    </div>
  );
}

const shape = (value: Display): string => {
  switch (value._tag) {
    case "tagged":
      return value.tag;
    case "record":
      return "record";
    case "list":
      return `list (${value.items.length})`;
    case "map":
      return `map (${value.entries.length})`;
    case "ref":
      return `ref #${value.id}`;
    default:
      return preview(value);
  }
};
