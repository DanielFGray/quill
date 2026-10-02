import { For, Show, createSignal } from "solid-js";
import type { Call, Display, RunReport } from "../runner/protocol";
import { callLog, callText, children, endingView, faultText, preview } from "./report";
import type { Runner } from "./run";

/**
 * The latest run: how it ended, the calls it made with each host fault beside the call it
 * belongs to, what it printed, and how long it took.
 */
export function Output(props: { runner: Runner }) {
  const finished = () => {
    const state = props.runner.state();
    return state._tag === "Finished" ? state : undefined;
  };
  const notRun = () => {
    const state = props.runner.state();
    return state._tag === "NotRun" ? state : undefined;
  };
  return (
    <div class="output">
      <Show when={props.runner.state()._tag === "Idle"}>
        <p class="muted">Press Run to run a binding. Its report appears here.</p>
      </Show>
      <Show when={props.runner.state()._tag === "Running"}>
        <p class="muted">Running…</p>
      </Show>
      <Show when={notRun()}>
        {(state) => <p class="failure">Nothing ran: {state().error.message}</p>}
      </Show>
      <Show when={finished()}>
        {(state) => <ReportView binding={state().binding} report={state().report} />}
      </Show>
    </div>
  );
}

function ReportView(props: { binding: string; report: RunReport }) {
  const ending = () => endingView(props.report.ending);
  const log = () => callLog(props.report);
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
        <h3>Host calls ({props.report.calls.length})</h3>
        <Show
          when={log().length > 0}
          fallback={<p class="muted">The program made no host calls.</p>}
        >
          <ol class="calls">
            <For each={log()}>
              {(entry) =>
                entry.kind === "call" ? (
                  <CallRow call={entry.call} />
                ) : (
                  <li class="fault">⚠ {faultText(entry.fault)}</li>
                )
              }
            </For>
          </ol>
        </Show>
      </section>
      <section>
        <h3>Printed</h3>
        <Show
          when={props.report.output.length > 0}
          fallback={<p class="muted">Nothing was printed.</p>}
        >
          <pre class="printed">{props.report.output.join("\n")}</pre>
        </Show>
      </section>
      <p class="muted">{props.report.durationMs.toFixed(1)} ms</p>
    </>
  );
}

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
