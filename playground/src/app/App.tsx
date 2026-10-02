import { Errored, For, Loading, Show, createSignal } from "solid-js";
import { Effect } from "effect";
import { Ast } from "./AstPane";
import { Bindings } from "./Bindings";
import { Editor } from "./Editor";
import { FileTabs } from "./FileTabs";
import { HostPane } from "./HostPane";
import { Output } from "./Output";
import { DiagnosticList, Emitted } from "./Panes";
import { RunControl } from "./RunControl";
import { toLint } from "./diagnostics";
import { examples, loadExample } from "./examples";
import { typeHover } from "./hover";
import { quillLanguage } from "./quill-language";
import { createRunner } from "./run";
import type { AppRuntime } from "./workspace";
import { createWorkspace } from "./workspace";
import type { Session } from "./session";
import "./app.css";

const panes = [
  { id: "bindings", label: "Bindings" },
  { id: "js", label: "Emitted JS" },
  { id: "ast", label: "AST" },
  { id: "output", label: "Output" },
] as const;
type PaneId = (typeof panes)[number]["id"];

export function App(props: { initial: Session; runtime: AppRuntime }) {
  // The workspace is built once, from the session the page opened with.
  const workspace = createWorkspace(props.initial, props.runtime);
  const runner = createRunner(props.runtime, workspace);
  const [pane, setPane] = createSignal<PaneId>("bindings");

  const pick = (key: string) => {
    const example = examples.find((e) => e.key === key);
    if (!example) return;
    void props.runtime
      .runPromise(Effect.promise(() => loadExample(example)))
      .then((files) => workspace.load(files));
  };

  return (
    <div class="app">
      <header>
        <h1>Quill</h1>
        <select
          aria-label="Load an example"
          value=""
          onChange={(e) => {
            pick(e.currentTarget.value);
            e.currentTarget.value = "";
          }}
        >
          <option value="" disabled>
            Load an example…
          </option>
          <For each={["examples", "regress"]}>
            {(group) => (
              <optgroup label={group}>
                <For each={examples.filter((e) => e.group === group)}>
                  {(e) => <option value={e.key}>{e.name}</option>}
                </For>
              </optgroup>
            )}
          </For>
        </select>
        <RunControl
          runner={runner}
          onRun={() => {
            runner.start();
            setPane("output");
          }}
        />
      </header>
      <main>
        <section class="left">
          <FileTabs workspace={workspace} />
          <Show when={workspace.activeFile()}>
            {(file) => (
              <Editor
                value={file().source}
                language={quillLanguage}
                onInput={(text) => workspace.edit(file().name, text)}
                onCursor={(range) => workspace.focusFromEditor(file().name, range)}
                reveal={workspace.reveal()}
                hover={hoverAt}
                diagnostics={activeDiagnostics()}
              />
            )}
          </Show>
          <Errored fallback={() => null}>
            <Loading>
              <DiagnosticList diagnostics={workspace.result().diagnostics} />
            </Loading>
          </Errored>
        </section>
        <section class="right">
          <div class="tabs">
            <For each={panes}>
              {(p) => (
                <button class={["tab", { active: pane() === p.id }]} onClick={() => setPane(p.id)}>
                  {p.label}
                </button>
              )}
            </For>
          </div>
          <div class="pane">
            <Errored
              fallback={(error) => <p class="failure">The compiler failed: {String(error())}</p>}
            >
              <Loading fallback={<p class="muted">Loading the compiler…</p>}>
                <Show when={pane() === "bindings"}>
                  <Bindings result={workspace.result()} workspace={workspace} />
                </Show>
                <Show when={pane() === "js"}>
                  <Emitted result={workspace.result()} />
                </Show>
                <Show when={pane() === "ast"}>
                  <Ast result={workspace.result()} workspace={workspace} />
                </Show>
              </Loading>
            </Errored>
            <Show when={pane() === "output"}>
              <div class="output-split">
                <Output runner={runner} />
                <HostPane workspace={workspace} target={runner.target()} />
              </div>
            </Show>
          </div>
        </section>
      </main>
    </div>
  );

  function activeDiagnostics() {
    const file = workspace.activeFile();
    const source = file && workspace.compiledSource(file.name);
    if (!file || source === undefined) return [];
    return toLint(
      source,
      file.source.length,
      workspace.result().diagnostics.filter((d) => d.file === file.name),
    );
  }

  // The type under the pointer. It reads the settled result, because an event handler cannot
  // wait on a compile, and answers only when that result is of the text on screen.
  function hoverAt(index: number) {
    const file = workspace.activeFile();
    const settled = workspace.settled();
    if (!file || !settled || !workspace.current()) return undefined;
    const checked = settled.result.files.find((f) => f.name === file.name)?.checked;
    return checked ? typeHover(file.source, checked, index) : undefined;
  }
}
