import {
  Annotation,
  Compartment,
  EditorState,
  RangeSet,
  StateEffect,
  type Extension,
} from "@codemirror/state";
import { EditorView, GutterMarker, gutter, hoverTooltip } from "@codemirror/view";
import { setDiagnostics, type Diagnostic as LintDiagnostic } from "@codemirror/lint";
import { basicSetup } from "codemirror";
import { createEffect, onSettled, untrack } from "solid-js";
import type { Hover } from "./hover";
import type { IndexRange } from "./spans";
import { activeTheme } from "./theme";

/** Marks a change that came from the props, so it is not reported back through `onInput` or `onCursor`. */
const fromProps = Annotation.define<boolean>();
const refreshTraceGutter = StateEffect.define<void>();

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
  readonly traceMarkers?: ReadonlyArray<{
    readonly id: number;
    readonly line: number;
    readonly title: string;
    readonly selected: boolean;
  }>;
  readonly onTraceMarker?: (id: number) => void;
}

class TraceMarker extends GutterMarker {
  constructor(
    readonly id: number,
    readonly title: string,
    readonly selected: boolean,
    readonly select: (id: number) => void,
  ) {
    super();
  }
  eq(other: TraceMarker) {
    return this.id === other.id && this.title === other.title && this.selected === other.selected;
  }
  toDOM() {
    const button = document.createElement("button");
    button.className = `trace-gutter${this.selected ? " selected" : ""}`;
    button.title = this.title;
    button.textContent = "●";
    button.onclick = () => this.select(this.id);
    return button;
  }
}

/**
 * CodeMirror holds the text while the user types, and `value` follows it through `onInput`.
 * A `value` that differs from the document (a tab switch, an example load) replaces it.
 */
export function Editor(props: EditorProps) {
  let view: EditorView | undefined;
  // The theme is a compartment, because a flavour swap replaces the extension rather than
  // reconfiguring around it.
  const theme = new Compartment();
  let themed: Extension | undefined;

  const mount = (parent: HTMLElement) => {
    // The mount runs once, outside a tracking scope; later changes arrive through the effects below.
    const editable = untrack(() => props.onInput !== undefined);
    themed = untrack(activeTheme).editor;
    view = new EditorView({
      parent,
      state: EditorState.create({
        doc: untrack(() => props.value),
        extensions: [
          basicSetup,
          theme.of(themed),
          gutter({
            class: "trace-gutter-lane",
            markers: (editor) => {
              const marks = untrack(() => props.traceMarkers ?? []).flatMap((marker) => {
                if (marker.line < 1 || marker.line > editor.state.doc.lines) return [];
                const line = editor.state.doc.line(marker.line);
                return [
                  new TraceMarker(marker.id, marker.title, marker.selected, (id) =>
                    untrack(() => props.onTraceMarker?.(id)),
                  ).range(line.from),
                ];
              });
              return RangeSet.of(marks.sort((a, b) => a.from - b.from));
            },
          }),
          untrack(() => props.language ?? []),
          EditorState.readOnly.of(!editable),
          EditorView.editable.of(editable),
          hoverTooltip((_view, index) => {
            const hover = untrack(() => props.hover?.(index));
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
            if (update.docChanged) untrack(() => props.onInput?.(update.state.doc.toString()));
            if (update.selectionSet) {
              const { from, to } = update.state.selection.main;
              untrack(() => props.onCursor?.({ from, to }));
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
  createEffect(
    () => props.traceMarkers ?? [],
    () => view?.dispatch({ effects: refreshTraceGutter.of(undefined) }),
  );
  createEffect(
    () => activeTheme().editor,
    (editor) => {
      if (editor === themed) return;
      themed = editor;
      view?.dispatch({ effects: theme.reconfigure(editor) });
    },
  );
  onSettled(() => () => view?.destroy());

  return <div class="editor" ref={mount} />;
}
