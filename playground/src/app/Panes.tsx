import { For, Show, createMemo, createSignal } from "solid-js";
import type { Diagnostic, FileResult, Node, Result } from "../compiler/contract";
import { Editor } from "./Editor";

export function Bindings(props: { result: Result }) {
  return (
    <For each={props.result.files}>
      {(file) => (
        <section class="module">
          <h3>{file.name}</h3>
          <Show when={file.bindings.length > 0} fallback={<p class="muted">No bindings.</p>}>
            <ul class="bindings">
              <For each={file.bindings}>
                {(binding) => (
                  <li>
                    <code>
                      <Show when={binding.public}>
                        <span class="badge">pub</span>{" "}
                      </Show>
                      <span class="name">{binding.name}</span> : {binding.type}
                    </code>
                    <Show when={binding.effect}>
                      {(effect) => (
                        <div class="rows">
                          E [{effect().e.tags.join(" | ")}
                          {effect().e.tail ? ` | ${effect().e.tail}…` : ""}] · R [
                          {effect()
                            .r.capabilities.map((c) => c.label)
                            .join(", ")}
                          {effect().r.tail ? `, ${effect().r.tail}…` : ""}]
                        </div>
                      )}
                    </Show>
                  </li>
                )}
              </For>
            </ul>
          </Show>
        </section>
      )}
    </For>
  );
}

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
                  {m.name.replace(/\.quill$/, ".js")}
                </button>
              )}
            </For>
          </div>
          <Editor value={file().emitted ?? ""} />
        </div>
      )}
    </Show>
  );
}

type Tree = "parse" | "checked";

export function Ast(props: { result: Result }) {
  const [tree, setTree] = createSignal<Tree>("parse");
  const shown = (file: FileResult) => (tree() === "parse" ? file.parse : file.checked);
  return (
    <>
      <div class="toggle">
        <For each={["parse", "checked"] as const}>
          {(t) => (
            <button class={["tab", { active: tree() === t }]} onClick={() => setTree(t)}>
              {t}
            </button>
          )}
        </For>
      </div>
      <For each={props.result.files}>
        {(file) => (
          <section class="module">
            <h3>{file.name}</h3>
            <Show
              when={shown(file)}
              fallback={<p class="muted">No {tree()} tree: fix the diagnostics first.</p>}
            >
              {(root) => <TreeNode node={root()} depth={0} />}
            </Show>
          </section>
        )}
      </For>
    </>
  );
}

function TreeNode(props: { node: Node; depth: number }) {
  const [open, setOpen] = createSignal(props.depth < 2);
  const expandable = () => (props.node.children?.length ?? 0) > 0;
  return (
    <div class="node">
      <div class="label">
        <button class="twist" disabled={!expandable()} onClick={() => setOpen(!open())}>
          {expandable() ? (open() ? "▾" : "▸") : "·"}
        </button>
        <Show when={props.node.role}>
          <span class="role">{props.node.role}:</span>
        </Show>
        <span class="kind">{props.node.kind}</span>
        <Show when={props.node.text}>
          <span class="text">{props.node.text}</span>
        </Show>
        <Show when={props.node.type}>
          <span class="type">: {props.node.type}</span>
        </Show>
      </div>
      <Show when={open() && expandable()}>
        <div class="children">
          <For each={props.node.children}>
            {(child) => <TreeNode node={child} depth={props.depth + 1} />}
          </For>
        </div>
      </Show>
    </div>
  );
}

export function Output() {
  return <p class="muted">Running a program is not wired up yet.</p>;
}

export function DiagnosticList(props: { diagnostics: ReadonlyArray<Diagnostic> }) {
  return (
    <Show when={props.diagnostics.length > 0}>
      <ul class="diagnostics">
        <For each={props.diagnostics}>
          {(d) => (
            <li>
              <span class="badge">{d.phase}</span> {d.file}:{d.span.start.line}:{d.span.start.col}{" "}
              {d.message}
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
