import { javascript } from "@codemirror/lang-javascript";
import { For, Show, createMemo, createSignal } from "solid-js";
import type { Diagnostic, Result } from "@quill/runner-core/contract";
import { Editor } from "./Editor";

export function Emitted(props: { result: Result }) {
  const modules = createMemo(() => props.result.files.filter((f) => f.emitted !== undefined));
  const [chosen, setChosen] = createSignal("");
  const current = createMemo(() => modules().find((f) => f.name === chosen()) ?? modules()[0]);
  return (
    // Keyed: `current` is derived from the async compile result, so it can flip between a
    // module and none outside the Loading transition that holds this pane. A narrowed
    // accessor read after such a flip throws "Stale read from <Show>" (and can leave the
    // fallback standing over a clean compile); the keyed form hands the child the module
    // value itself and rebuilds it when the module changes.
    <Show
      when={current()}
      keyed
      fallback={<p class="muted">No JavaScript yet: every file must parse and check clean.</p>}
    >
      {(file) => (
        <div class="emitted">
          <div class="tabs">
            <For each={modules()}>
              {(m) => (
                <button
                  class={["tab", { active: m.name === file.name }]}
                  onClick={() => setChosen(m.name)}
                >
                  {m.module}
                </button>
              )}
            </For>
          </div>
          <Editor value={file.emitted ?? ""} language={javascript()} />
        </div>
      )}
    </Show>
  );
}

export function DiagnosticList(props: { diagnostics: ReadonlyArray<Diagnostic> }) {
  return (
    <Show when={props.diagnostics.length > 0}>
      <ul class="diagnostics" aria-label="Compile diagnostics">
        <For each={props.diagnostics}>
          {(d) => {
            // A recovered crash names no file and carries the zero span, so there is no
            // position to show: "0:0" reads as a line that does not exist. Its message holds
            // the Go stack, and inline text drops the line breaks, so it renders as a block.
            const place = d.file === "" ? "" : `${d.file}:${d.span.start.line}:${d.span.start.col}`;
            return (
              <li>
                <span class="badge">{d.phase}</span> {place}{" "}
                <Show when={d.message.includes("\n")} fallback={<code>{d.message}</code>}>
                  <pre>{d.message}</pre>
                </Show>
                <Show when={d.left !== undefined && d.right !== undefined}>
                  <div class="rows">
                    {d.left} vs {d.right}
                  </div>
                </Show>
              </li>
            );
          }}
        </For>
      </ul>
    </Show>
  );
}
