// The runtime as text for the frame. The parent posts every module as text
// and the frame mints their blobs, so the frame loads nothing over http and
// production needs no headers or routes. Inlined at build time with ?raw, the
// same way the example picker inlines its sources: the files are already the
// build's static assets, and this copy is what a run sends.
const texts = import.meta.glob<string>("../../../runtime/js/*.js", {
  query: "?raw",
  import: "default",
  eager: true,
});

const shipped = (path: string): boolean => {
  const file = path.split("/").at(-1) ?? "";
  return file.endsWith(".js") && !file.endsWith(".test.js") && file !== "fixture.js";
};

/** The shipped runtime files, name and text, for posting to the frame. */
export const runtimeModules = (): ReadonlyArray<{ readonly name: string; readonly js: string }> =>
  Object.entries(texts)
    .filter(([path]) => shipped(path))
    .map(([path, js]) => ({ name: path.split("/").at(-1) ?? "", js }))
    .toSorted((left, right) => left.name.localeCompare(right.name));
