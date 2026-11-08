import { Errored, For, Loading, Show, createMemo, createSignal } from "solid-js";
import { Effect } from "effect";
import { Ast } from "./AstPane";
import { Bindings } from "./Bindings";
import { Editor } from "./Editor";
import { FileTabs } from "./FileTabs";
import { HostPane } from "./HostPane";
import { Output } from "./Output";
import { DiagnosticList, Emitted } from "./Panes";
import { ReadmePane } from "./ReadmePane";
import { RunControl } from "./RunControl";
import { toLint } from "./diagnostics";
import { examples, loadExample, type LoadedExample } from "./examples";
import { createSelections } from "./selection";
import { typeHover } from "./hover";
import { quillLanguage } from "./quill-language";
import { createRunner } from "./run";
import { createTraceMapper, type MappedTrace } from "@quill/runner-core/trace";
import type { TraceEvent } from "@quill/runner-core/protocol";
import type { AppRuntime } from "./workspace";
import { createWorkspace } from "./workspace";
import type { Session } from "./session";
import { useTheme } from "./theme";
import "./app.css";

const panes = [
  { id: "bindings", label: "Bindings" },
  { id: "js", label: "Emitted JS" },
  { id: "ast", label: "AST" },
  { id: "output", label: "Output" },
] as const;
type PaneId = (typeof panes)[number]["id"];

export function App(props: { initial: Session; runtime: AppRuntime }) {
  useTheme();
  // The workspace is built once, from the session the page opened with.
  const workspace = createWorkspace(props.initial, props.runtime);
  const runner = createRunner(props.runtime, workspace, {
    draws: () => workspace.draws(),
    mountId: "quill-frame-mount",
  });
  const [pane, setPane] = createSignal<PaneId>("bindings");
  const [selectedTrace, setSelectedTrace] = createSignal<number | undefined>(undefined);
  // The open example's README as Markdown, or "" when it holds none.
  const [readme, setReadme] = createSignal("");
  const traces = createMemo(() => {
    const state = runner.state();
    const settled = workspace.settled();
    if (state._tag !== "Finished" || settled === undefined) return new Map<number, MappedTrace>();
    const sources = new Map(settled.input.map((file) => [file.name, file.source]));
    const mapTrace = createTraceMapper(settled.result.files, sources);
    return new Map(
      state.report.events.flatMap((event, id) =>
        event._tag === "raised" ||
        event._tag === "caught" ||
        event._tag === "passed" ||
        event._tag === "lookup"
          ? [[id, mapTrace(event)] as const]
          : [],
      ),
    );
  });
  const traceMarkers = createMemo(() =>
    [...traces()].flatMap(([id, trace]) =>
      trace.file === workspace.activeName() && trace.span !== undefined
        ? [
            {
              id,
              line: trace.span.start.line,
              title: traceTitle(trace.event),
              selected: selectedTrace() === id,
            },
          ]
        : [],
    ),
  );
  const selectTrace = (id: number, trace: MappedTrace) => {
    setSelectedTrace(id);
    if (trace.file !== undefined && trace.span !== undefined)
      workspace.show(trace.file, trace.span);
  };

  // A load writes the workspace and the README only while its selection is the latest.
  const select = createSelections<{ loaded: LoadedExample; draws: boolean }>(
    ({ loaded, draws }) => {
      workspace.load(loaded.files, loaded.host, loaded.modules, draws);
      setReadme(loaded.readme);
    },
  );
  const pick = (key: string) => {
    const example = examples.find((e) => e.key === key);
    if (!example) return;
    select(() =>
      runner
        .stop()
        .then(() =>
          props.runtime
            .runPromise(Effect.promise(() => loadExample(example)))
            .then((loaded) => ({ loaded, draws: example.draws === true })),
        ),
    );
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
          <For each={examples}>
            {(example) => <option value={example.key}>{example.title}</option>}
          </For>
        </select>
        <RunControl
          runner={runner}
          onRun={() => {
            setSelectedTrace(undefined);
            void runner.start();
            setPane("output");
          }}
        />
      </header>
      <main>
        <section class="left">
          <Show when={readme() !== ""}>
            <ReadmePane markdown={readme()} />
          </Show>
          <FileTabs workspace={workspace} />
          <Show when={workspace.activeFile()}>
            {(file) => (
              <Editor
                value={file().source}
                language={quillLanguage}
                onInput={(text) => workspace.edit(file().name, text)}
                onCursor={(range) => workspace.focusFromEditor(file().name, range)}
                reveal={workspace.reveal()}
                traceMarkers={traceMarkers()}
                onTraceMarker={(id) => {
                  const trace = traces().get(id);
                  if (trace !== undefined) selectTrace(id, trace);
                }}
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
                <Output
                  runner={runner}
                  traces={traces()}
                  selectedTrace={selectedTrace()}
                  onTraceSelect={selectTrace}
                />
                <HostPane workspace={workspace} target={runner.target()} />
              </div>
            </Show>
            <div id="quill-frame-mount" class="drawing-frame" />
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

const traceTitle = (event: TraceEvent): string => {
  switch (event._tag) {
    case "raised":
      return `Raised ${event.defect ? "defect" : "failure"}`;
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
