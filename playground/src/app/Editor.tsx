import { Annotation, EditorState, type Extension } from "@codemirror/state";
import { EditorView, hoverTooltip } from "@codemirror/view";
import { setDiagnostics, type Diagnostic as LintDiagnostic } from "@codemirror/lint";
import { basicSetup } from "codemirror";
import { createEffect, onSettled, untrack } from "solid-js";
import type { Hover } from "./hover";
import type { IndexRange } from "./spans";

/** Marks a change that came from the props, so it is not reported back through `onInput` or `onCursor`. */
const fromProps = Annotation.define<boolean>();

export interface EditorProps {
  readonly value: string;
  readonly language?: Extension;
  /** Present for an editable editor. */
  readonly onInput?: (text: string) => void;
  /** The user moved the selection; `range` is in UTF-16 indexes. A selection set by `reveal` is not reported. */
  readonly onCursor?: (range: IndexRange) => void;
  /** Selects this range and scrolls it into view. A new object selects again. */
  readonly reveal?: IndexRange | undefined;
  /** What to show for the text at a UTF-16 index, if anything. */
  readonly hover?: (index: number) => Hover | undefined;
  readonly diagnostics?: ReadonlyArray<LintDiagnostic>;
}

/**
 * CodeMirror holds the text while the user types, and `value` follows it through `onInput`.
 * A `value` that differs from the document (a tab switch, an example load) replaces it.
 */
export function Editor(props: EditorProps) {
  let view: EditorView | undefined;

  const mount = (parent: HTMLElement) => {
    // The mount runs once, outside a tracking scope; later changes arrive through the effects below.
    const editable = untrack(() => props.onInput !== undefined);
    view = new EditorView({
      parent,
      state: EditorState.create({
        doc: untrack(() => props.value),
        extensions: [
          basicSetup,
          props.language ?? [],
          EditorState.readOnly.of(!editable),
          EditorView.editable.of(editable),
          hoverTooltip((_view, index) => {
            const hover = props.hover?.(index);
            if (hover === undefined) return null;
            return {
              pos: hover.from,
              end: hover.to,
              above: true,
              create: () => {
                const dom = document.createElement("div");
                dom.className = "hover-type";
                dom.textContent = hover.text;
                return { dom };
              },
            };
          }),
          EditorView.updateListener.of((update) => {
            if (update.transactions.some((t) => t.annotation(fromProps))) return;
            if (update.docChanged) props.onInput?.(update.state.doc.toString());
            if (update.selectionSet) {
              const { from, to } = update.state.selection.main;
              props.onCursor?.({ from, to });
            }
          }),
        ],
      }),
    });
  };

  createEffect(
    () => props.value,
    (value) => {
      if (view && value !== view.state.doc.toString()) {
        view.dispatch({
          changes: { from: 0, to: view.state.doc.length, insert: value },
          annotations: fromProps.of(true),
        });
      }
    },
  );
  createEffect(
    () => props.reveal,
    (range) => {
      if (!view || !range) return;
      const length = view.state.doc.length;
      const anchor = Math.min(range.from, length);
      const head = Math.min(range.to, length);
      view.dispatch({
        selection: { anchor, head },
        effects: EditorView.scrollIntoView(anchor, { y: "center" }),
        annotations: fromProps.of(true),
      });
      view.focus();
    },
  );
  createEffect(
    () => props.diagnostics ?? [],
    (diagnostics) => view?.dispatch(setDiagnostics(view.state, [...diagnostics])),
  );
  onSettled(() => () => view?.destroy());

  return <div class="editor" ref={mount} />;
}
