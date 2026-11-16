/** The right column's sections, and which of them start open. */
export const sectionDefaults = {
  output: true,
  bindings: true,
  js: false,
  ast: false,
} as const;
export type SectionId = keyof typeof sectionDefaults;

const key = "quill.sections";

/**
 * Each section's open state as last saved. Storage is a per-viewer convenience: it can be
 * absent, throw, or hold anything, so every failure falls back to the defaults.
 */
export function loadSections(storage: () => Pick<Storage, "getItem">): Record<SectionId, boolean> {
  const open: Record<SectionId, boolean> = { ...sectionDefaults };
  try {
    const saved: unknown = JSON.parse(storage().getItem(key) ?? "null");
    if (typeof saved !== "object" || saved === null) return open;
    for (const id of Object.keys(open) as SectionId[]) {
      const value = (saved as Record<string, unknown>)[id];
      if (typeof value === "boolean") open[id] = value;
    }
  } catch {
    // Keep the defaults.
  }
  return open;
}

export function saveSections(
  storage: () => Pick<Storage, "setItem">,
  open: Record<SectionId, boolean>,
): void {
  try {
    storage().setItem(key, JSON.stringify(open));
  } catch {
    // The state lasts until reload.
  }
}
