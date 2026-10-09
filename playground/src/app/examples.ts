import type { SourceFile } from "@quill/runner-core/contract";
import type { ExampleDefinition } from "../examples/define";

const definitions = import.meta.glob<ExampleDefinition>("../../../examples/*/example.ts", {
  eager: true,
  import: "default",
});
const quillSources = import.meta.glob<string>("../../../examples/*/*.quill", {
  query: "?raw",
  import: "default",
});
const hosts = import.meta.glob<string>("../../../examples/*/host.js", {
  query: "?raw",
  import: "default",
});
const readmes = import.meta.glob<string>("../../../examples/*/README.md", {
  query: "?raw",
  import: "default",
});
const localModules = import.meta.glob<string>("../../../examples/*/*.js", {
  query: "?raw",
  import: "default",
});

export interface Example extends ExampleDefinition {
  readonly key: string;
  readonly directory: string;
}

const directoryOf = (path: string): string => /examples\/([^/]+)\//.exec(path)?.[1] ?? "";

const byDirectory = new Map(
  Object.entries(definitions).map(([path, definition]) => {
    const directory = directoryOf(path);
    return [directory, { ...definition, key: directory, directory }] as const;
  }),
);

export const examples: ReadonlyArray<Example> = [...byDirectory.values()].toSorted(
  (left, right) => left.order - right.order,
);

export interface LoadedExample {
  readonly files: ReadonlyArray<SourceFile>;
  readonly host: string;
  readonly modules: ReadonlyArray<{ readonly name: string; readonly js: string }>;
  /** The example's README.md as Markdown, or "" when the directory holds none. */
  readonly readme: string;
}

export const loadExample = async (example: Example): Promise<LoadedExample> => {
  const files = await Promise.all(
    Object.entries(quillSources)
      .filter(([path]) => directoryOf(path) === example.directory)
      .map(async ([path, load]) => ({ name: path.split("/").at(-1) ?? "", source: await load() })),
  );
  const hostEntry = Object.entries(hosts).find(([path]) => directoryOf(path) === example.directory);
  const modules = await Promise.all(
    Object.entries(localModules)
      .filter(([path]) => directoryOf(path) === example.directory && !path.endsWith("/host.js"))
      .map(async ([path, load]) => ({ name: path.split("/").at(-1) ?? "", js: await load() })),
  );
  const readmeEntry = Object.entries(readmes).find(
    ([path]) => directoryOf(path) === example.directory,
  );
  return {
    files: files.toSorted(
      (left, right) =>
        Number(right.name === "main.quill") - Number(left.name === "main.quill") ||
        left.name.localeCompare(right.name),
    ),
    host: hostEntry === undefined ? "" : await hostEntry[1](),
    modules,
    readme: readmeEntry === undefined ? "" : await readmeEntry[1](),
  };
};
