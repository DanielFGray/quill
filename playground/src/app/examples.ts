// The example picker's catalogue: every examples/*.quill and regress/*.quill in the
// repository, found at build time. Vite splits each into its own chunk, so a file's text
// loads when its entry is picked.
import type { SourceFile } from "../compiler/contract";

const modules = import.meta.glob<string>("../../../{examples,regress}/*.quill", {
  query: "?raw",
  import: "default",
});

export interface Example {
  /** `examples/b-do-block.quill`: the directory keeps the two groups' names apart. */
  readonly key: string;
  readonly group: string;
  readonly name: string;
}

const byKey = new Map(
  Object.entries(modules).map(([path, load]) => {
    const [, group = "", name = path] = /([^/]+)\/([^/]+\.quill)$/.exec(path) ?? [];
    return [`${group}/${name}`, { group, name, load }] as const;
  }),
);

export const examples: ReadonlyArray<Example> = [...byKey]
  .map(([key, { group, name }]) => ({ key, group, name }))
  .sort((a, b) => a.group.localeCompare(b.group) || a.name.localeCompare(b.name));

/**
 * Loads an example and the files it imports from its own directory, so a multi-file example
 * opens complete. Imports are named by file, as in `import "geo-d4-lib.quill" { origin }`.
 */
export async function loadExample(example: Example): Promise<ReadonlyArray<SourceFile>> {
  const files = new Map<string, SourceFile>();
  const visit = async (name: string): Promise<void> => {
    const entry = byKey.get(`${example.group}/${name}`);
    if (!entry || files.has(name)) return;
    const source = await entry.load();
    files.set(name, { name, source });
    for (const [, path] of source.matchAll(/^import\s+"([^"]+)"/gm)) {
      if (path) await visit(path);
    }
  };
  await visit(example.name);
  return [...files.values()];
}
