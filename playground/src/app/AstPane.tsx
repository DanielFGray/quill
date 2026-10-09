import { For, Show, createEffect, createMemo, createSignal } from "solid-js";
import type { FileResult, Node, Result } from "@quill/runner-core/contract";
import { pathAt, pathTo } from "./spans";
import type { Workspace } from "./workspace";

type Tree = "parse" | "checked";

/**
 * The parse tree or the checked tree of each file. The focus (the editor's cursor, or the last
 * node clicked) highlights the innermost node that covers it, in whichever tree is shown, and
 * clicking a node selects its span in the editor.
 */
export function Ast(props: { result: Result; workspace: Workspace }) {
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
              {(root) => <FileTree file={file.name} root={root()} workspace={props.workspace} />}
            </Show>
          </section>
        )}
      </For>
    </>
  );
}

function FileTree(props: { file: string; root: Node; workspace: Workspace }) {
  // The chain from the root to the focused node. The last of it is the node that is highlighted.
  const path = createMemo((): ReadonlyArray<Node> => {
    const focus = props.workspace.focus();
    if (focus?.file !== props.file) return [];
    const clicked = focus.node === undefined ? [] : pathTo(props.root, focus.node);
    return clicked.length > 0 ? clicked : pathAt(props.root, focus.start, focus.end);
  });
  const onPath = createMemo(() => new Set(path()));
  return (
    <TreeNode
      node={props.root}
      depth={0}
      onPath={onPath()}
      target={path().at(-1)}
      onSelect={(node) => props.workspace.show(props.file, node.span, node)}
    />
  );
}

interface TreeNodeProps {
  readonly node: Node;
  readonly depth: number;
  readonly onPath: ReadonlySet<Node>;
  readonly target: Node | undefined;
  readonly onSelect: (node: Node) => void;
}

function TreeNode(props: TreeNodeProps) {
  const [toggled, setToggled] = createSignal<boolean | undefined>(undefined);
  const expandable = () => (props.node.children?.length ?? 0) > 0;
  const hit = () => props.target === props.node;
  // An ancestor of the highlighted node stays open, so the highlight is never hidden.
  const open = () => (props.onPath.has(props.node) && !hit()) || (toggled() ?? props.depth < 2);
  let row: HTMLElement | undefined;
  createEffect(hit, (isHit) => {
    if (isHit) row?.scrollIntoView({ block: "nearest" });
  });
  return (
    <div class="node">
      <div class={["label", { hit: hit() }]} ref={(el) => (row = el)}>
        <button class="twist" disabled={!expandable()} onClick={() => setToggled(!open())}>
          {expandable() ? (open() ? "▾" : "▸") : "·"}
        </button>
        <button class="select" onClick={() => props.onSelect(props.node)}>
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
        </button>
      </div>
      <Show when={open() && expandable()}>
        <div class="children">
          <For each={props.node.children}>
            {(child) => (
              <TreeNode
                node={child}
                depth={props.depth + 1}
                onPath={props.onPath}
                target={props.target}
                onSelect={props.onSelect}
              />
            )}
          </For>
        </div>
      </Show>
    </div>
  );
}
