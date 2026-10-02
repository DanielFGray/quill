import { Annotation, EditorState, type Extension } from "@codemirror/state";
import { EditorView } from "@codemirror/view";
import { setDiagnostics, type Diagnostic as LintDiagnostic } from "@codemirror/lint";
import { basicSetup } from "codemirror";
import { createEffect, onSettled, untrack } from "solid-js";

/** Marks a change that came from `value`, so it is not reported back through `onInput`. */
const fromProps = Annotation.define<boolean>();

export interface EditorProps {
  readonly value: string;
  readonly language?: Extension;
  /** Present for an editable editor. */
  readonly onInput?: (text: string) => void;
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
          EditorView.updateListener.of((update) => {
            if (update.docChanged && !update.transactions.some((t) => t.annotation(fromProps)))
              props.onInput?.(update.state.doc.toString());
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
    () => props.diagnostics ?? [],
    (diagnostics) => view?.dispatch(setDiagnostics(view.state, [...diagnostics])),
  );
  onSettled(() => () => view?.destroy());

  return <div class="editor" ref={mount} />;
}
