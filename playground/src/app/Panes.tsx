import { javascript } from "@codemirror/lang-javascript";
import { For, Show, createMemo, createSignal } from "solid-js";
import type { Diagnostic, Result } from "../compiler/contract";
import { Editor } from "./Editor";
import { moduleName } from "./run";

export function Emitted(props: { result: Result }) {
  const modules = createMemo(() => props.result.files.filter((f) => f.emitted !== undefined));
  const [chosen, setChosen] = createSignal("");
  const current = createMemo(() => modules().find((f) => f.name === chosen()) ?? modules()[0]);
  return (
    <Show
      when={current()}
      fallback={<p class="muted">No JavaScript yet: every file must parse and check clean.</p>}
    >
      {(file) => (
        <div class="emitted">
          <div class="tabs">
            <For each={modules()}>
              {(m) => (
                <button
                  class={["tab", { active: m.name === file().name }]}
                  onClick={() => setChosen(m.name)}
                >
                  {moduleName(m.name)}
                </button>
              )}
            </For>
          </div>
          <Editor value={file().emitted ?? ""} language={javascript()} />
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
          {(d) => (
            <li>
              <span class="badge">{d.phase}</span> {d.file}:{d.span.start.line}:{d.span.start.col}{" "}
              <code>{d.message}</code>
              <Show when={d.left !== undefined && d.right !== undefined}>
                <div class="rows">
                  {d.left} vs {d.right}
                </div>
              </Show>
            </li>
          )}
        </For>
      </ul>
    </Show>
  );
}
