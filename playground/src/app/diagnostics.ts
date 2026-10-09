import type { Diagnostic as LintDiagnostic } from "@codemirror/lint";
import type { Diagnostic } from "@quill/runner-core/contract";
import { indexOf } from "@quill/runner-core/offsets";

/**
 * Turns compiler diagnostics into editor markers. `source` is the text the compiler saw, which
 * is what its byte offsets index; `length` is the editor's current length, because the text may
 * have moved on since. A point diagnostic (an error at end of file) widens to one character so
 * the marker has something to underline.
 */
export function toLint(
  source: string,
  length: number,
  diagnostics: ReadonlyArray<Diagnostic>,
): LintDiagnostic[] {
  return diagnostics.map((d) => {
    let from = Math.min(indexOf(source, d.span.start), length);
    let to = Math.min(indexOf(source, d.span.end), length);
    if (to <= from) {
      to = Math.min(from + 1, length);
      from = Math.max(Math.min(from, to - 1), 0);
    }
    const detail =
      d.left !== undefined && d.right !== undefined ? `\n${d.left}  vs  ${d.right}` : "";
    return { from, to, severity: "error", source: d.phase, message: d.message + detail };
  });
}
