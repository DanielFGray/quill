import { javascript } from "@codemirror/lang-javascript";
import { Result } from "effect";
import { Show } from "solid-js";
import type { Binding } from "@quill/runner-core/contract";
import { Editor } from "./Editor";
import { mergeStubs, staticGaps, type Gap } from "@quill/runner-core/host-stubs";
import type { Workspace } from "./workspace";

/**
 * host.js: the module that supplies the capabilities the chosen binding needs. It is generated
 * from the binding's R row, and it is the user's to edit; "Add missing stubs" only adds. The gaps
 * are read from the text without running it.
 */
export function HostPane(props: { workspace: Workspace; target: Binding | undefined }) {
  const row = () => props.target?.effect?.r;
  const check = () => {
    const r = row();
    return r === undefined ? undefined : staticGaps(props.workspace.host(), r);
  };
  const gaps = (): ReadonlyArray<Gap> => {
    const found = check();
    return found !== undefined && Result.isSuccess(found) ? found.success : [];
  };
  const unreadable = () => {
    const found = check();
    return found !== undefined && Result.isFailure(found) ? found.failure.message : undefined;
  };
  const addStubs = () => {
    const r = row();
    if (r === undefined) return;
    const merged = mergeStubs(props.workspace.host(), r);
    if (Result.isSuccess(merged)) props.workspace.editHost(merged.success);
  };
  return (
    <div class="host">
      <div class="host-head">
        <strong>host.js</strong>
        <Show when={props.target}>
          {(target) => <span class="muted">for {target().name}</span>}
        </Show>
        <button class="action" disabled={gaps().length === 0} onClick={addStubs}>
          Add missing stubs
        </button>
      </div>
      <p class="gaps">
        <Show when={unreadable()}>
          {(message) => <span class="failure">Cannot check host.js: {message()}</span>}
        </Show>
        <Show when={gaps().length > 0}>
          <span class="failure">Missing: {gaps().map(gapText).join(", ")}</span>
        </Show>
        <Show when={row() !== undefined && unreadable() === undefined && gaps().length === 0}>
          <span class="muted">host.js supplies everything the binding needs.</span>
        </Show>
        <Show when={row() === undefined}>
          <span class="muted">No binding to run.</span>
        </Show>
      </p>
      <Editor
        value={props.workspace.host()}
        language={javascript()}
        onInput={(text) => props.workspace.editHost(text)}
      />
    </div>
  );
}

const gapText = (gap: Gap): string => (gap.fn === undefined ? gap.label : `${gap.label}.${gap.fn}`);
