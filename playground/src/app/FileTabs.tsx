import { For, Show, createSignal } from "solid-js";
import type { Workspace } from "./workspace";

export function FileTabs(props: { workspace: Workspace }) {
  const [renaming, setRenaming] = createSignal<string | undefined>(undefined);
  const commit = (from: string, input: HTMLInputElement) => {
    // A refused name keeps the tab as it was.
    props.workspace.rename(from, input.value.trim());
    setRenaming(undefined);
  };
  return (
    <div class="tabs files">
      <For each={props.workspace.files()}>
        {(file) => (
          <div class={["tab", { active: file.name === props.workspace.activeName() }]}>
            <Show
              when={renaming() === file.name}
              fallback={
                <button
                  class="tab-name"
                  onClick={() => props.workspace.select(file.name)}
                  onDblClick={() => setRenaming(file.name)}
                  title="Double-click to rename"
                >
                  {file.name}
                </button>
              }
            >
              <input
                class="rename"
                value={file.name}
                ref={(el) => queueMicrotask(() => el.select())}
                onBlur={(e) => commit(file.name, e.currentTarget)}
                onKeyDown={(e) => {
                  if (e.key === "Enter") e.currentTarget.blur();
                  if (e.key === "Escape") {
                    e.currentTarget.value = file.name;
                    e.currentTarget.blur();
                  }
                }}
              />
            </Show>
            <Show when={props.workspace.files().length > 1}>
              <button
                class="close"
                aria-label={`Close ${file.name}`}
                onClick={() => props.workspace.close(file.name)}
              >
                ×
              </button>
            </Show>
          </div>
        )}
      </For>
      <button class="add" aria-label="Add file" onClick={() => props.workspace.add()}>
        +
      </button>
    </div>
  );
}
