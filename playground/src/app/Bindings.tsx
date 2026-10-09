import { For, Show } from "solid-js";
import type { Binding, CapabilityRow, ErrorRow, Result } from "@quill/runner-core/contract";
import type { Workspace } from "./workspace";

/** Each module's bindings with their E and R rows, and the module's own rows. Clicking a binding moves the cursor to it. */
export function Bindings(props: { result: Result; workspace: Workspace }) {
  return (
    <For each={props.result.files}>
      {(file) => (
        <section class="module">
          <h3>{file.name}</h3>
          <Show when={file.publicRow}>{(row) => <ModuleRow title="public" row={row()} />}</Show>
          <Show when={file.requirements}>
            {(row) => <ModuleRow title="requires" row={row()} />}
          </Show>
          <Show when={file.bindings.length > 0} fallback={<p class="muted">No bindings.</p>}>
            <ul class="bindings">
              <For each={file.bindings}>
                {(binding) => (
                  <BindingRow binding={binding} file={file.name} workspace={props.workspace} />
                )}
              </For>
            </ul>
          </Show>
        </section>
      )}
    </For>
  );
}

function BindingRow(props: { binding: Binding; file: string; workspace: Workspace }) {
  const go = () => {
    const span = props.binding.span;
    if (span) props.workspace.show(props.file, { start: span.start, end: span.start });
  };
  return (
    <li>
      <code>
        <Show when={props.binding.public}>
          <span class="badge">pub</span>{" "}
        </Show>
        <Show when={props.binding.imported}>
          <span class="badge">imported</span>{" "}
        </Show>
        <button class="link name" disabled={props.binding.span === undefined} onClick={go}>
          {props.binding.name}
        </button>{" "}
        : {props.binding.type}
      </code>
      <Show when={props.binding.effect}>
        {(effect) => (
          <div class="effect">
            <div class="row">
              <span class="row-title">E</span>
              <ErrorTags row={effect().e} />
            </div>
            <div class="row">
              <span class="row-title">R</span>
              <Capabilities row={effect().r} />
            </div>
          </div>
        )}
      </Show>
    </li>
  );
}

/** The tags of an error row. An open row ends in its tail: more tags may arrive from the caller. */
function ErrorTags(props: { row: ErrorRow }) {
  return (
    <span class="chips">
      <For each={props.row.tags}>{(tag) => <span class="chip">{tag}</span>}</For>
      <Show when={props.row.tail}>
        {(tail) => (
          <span
            class="chip open"
            title={`open: the caller may add more tags (row variable ${tail()})`}
          >
            …{tail()}
          </span>
        )}
      </Show>
      <Show when={props.row.tags.length === 0 && props.row.tail === undefined}>
        <span class="muted">none</span>
      </Show>
    </span>
  );
}

/** The capabilities of a requirements row, each with the type of every field. */
function Capabilities(props: { row: CapabilityRow }) {
  return (
    <span class="caps">
      <For each={props.row.capabilities}>
        {(capability) => (
          <span class="cap">
            <span class="chip">{capability.label}</span>
            <For each={capability.fields}>
              {(field) => (
                <code class="field">
                  {field.name} : {field.type}
                </code>
              )}
            </For>
            <Show when={capability.fields.length === 0}>
              <code class="field">{capability.type}</code>
            </Show>
          </span>
        )}
      </For>
      <Show when={props.row.tail}>
        {(tail) => (
          <span
            class="chip open"
            title={`open: the caller may add more capabilities (row variable ${tail()})`}
          >
            …{tail()}
          </span>
        )}
      </Show>
      <Show when={props.row.capabilities.length === 0 && props.row.tail === undefined}>
        <span class="muted">none</span>
      </Show>
    </span>
  );
}

function ModuleRow(props: { title: string; row: CapabilityRow }) {
  return (
    <div class="row module-row">
      <span class="row-title">{props.title}</span>
      <Capabilities row={props.row} />
    </div>
  );
}
