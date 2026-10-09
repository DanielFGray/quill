import { createMemo } from "solid-js";
import { renderReadme } from "./readme";

// The open example's README as read-only prose. It renders only when the
// loader found a README.md; the caller hides it otherwise.
export function ReadmePane(props: { markdown: string }) {
  const html = createMemo(() => renderReadme(props.markdown));
  return (
    <section class="readme" role="region" aria-label="Example readme">
      <div innerHTML={html()} />
    </section>
  );
}
