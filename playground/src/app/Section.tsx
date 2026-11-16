import type { JSX } from "@solidjs/web";
import { Show } from "solid-js";

/**
 * A collapsible section of the right column. The body mounts only while the section is open,
 * so a closed section builds no editor or tree. The digest is the one line the header keeps
 * showing when the body is hidden.
 */
export function Section(props: {
  id: string;
  title: string;
  digest?: string | undefined;
  open: boolean;
  onToggle: (open: boolean) => void;
  children: JSX.Element;
}) {
  return (
    <details
      class="section"
      id={`section-${props.id}`}
      open={props.open}
      onToggle={(e) => props.onToggle(e.currentTarget.open)}
    >
      <summary>
        <span class="section-title">{props.title}</span>
        <Show when={props.digest}>{(digest) => <span class="digest">{digest()}</span>}</Show>
      </summary>
      <Show when={props.open}>
        <div class="section-body">{props.children}</div>
      </Show>
    </details>
  );
}
