// Vite plugin for the runner's build-time files: the runtime, served as the
// repository's own unbundled ES modules at /quill-runtime/, and the service worker
// that serves published modules, at /quill-run-sw.js. Nothing is copied into the
// playground; dev serves the files in place and a build emits them as assets.
//
// The frame runner's document and program ship the same way: frame.html (static,
// with the canvas) and quill-frame.js (frame-entry.ts bundled) at the server
// root. Production is static files, so the frame loads nothing over http:
// every module arrives by postMessage, and the runtime travels as text the
// parent inlined from the same files at build time.
import { readdirSync, readFileSync } from "node:fs";
import { resolve } from "node:path";
import type { Plugin } from "vite";
import { build } from "vite";

const RUNTIME_ROUTE = "/quill-runtime/";
const SERVICE_WORKER_ROUTE = "/quill-run-sw.js";
const FRAME_ROUTE = "/quill-frame.html";
const BUNDLE_MARKER = "<!--quill-frame-bundle-->";

// The runtime's tests and its test fixture are not part of what ships.
const shipped = (file: string): boolean =>
  file.endsWith(".js") && !file.endsWith(".test.js") && file !== "fixture.js";

// Inline escaping for the frame bundle: the HTML parser ends a script block
// at `</script` no matter the JavaScript context, so every occurrence is
// spelled with an identity escape (a string, template, or regex holding it
// reads back unchanged). `<!--` gets the same treatment for the escaped
// script-data state. A bundle holding either pattern anywhere else (outside
// a string, template, or regex) would not survive this, so neither may occur.
const inline = (code: string): string =>
  code.replace(/<\/(script)/gi, "<\\/$1").replace(/<!--/g, "<\\!--");

export const quillRunner = (): Plugin => {
  let runtimeDir = "";
  let serviceWorker = "";
  let frameHtml = "";
  let frameEntry = "";
  // The frame bundle, built once: dev serves it from memory, a build emits it.
  let frameDocument: Promise<string> | undefined;
  const bundleFrame = (): Promise<string> =>
    (frameDocument ??= build({
      configFile: false,
      logLevel: "silent",
      build: {
        write: false,
        rollupOptions: {
          input: frameEntry,
          // A classic script, not a module: Firefox and Safari ignore an import
          // map added after the document's first module load, and the frame
          // writes its map at run time, before it imports the program.
          output: { format: "iife", entryFileNames: "quill-frame.js" },
        },
      },
    }).then((output) => {
      const chunks = (Array.isArray(output) ? output : [output]).flatMap((result) =>
        "output" in result ? result.output : [],
      );
      const entry = chunks.find((chunk) => chunk.type === "chunk" && chunk.isEntry);
      if (entry?.type !== "chunk") throw new Error("the frame bundle has no entry chunk");
      const template = readFileSync(frameHtml, "utf8");
      if (!template.includes(BUNDLE_MARKER)) {
        throw new Error("frame.html holds no bundle marker");
      }
      return template.replace(
        BUNDLE_MARKER,
        () => `<script>\n${inline(entry.code)}\n</script>`,
      );
    }));
  return {
    name: "quill-runner",
    configResolved(config) {
      runtimeDir = resolve(config.root, "../runtime/js");
      serviceWorker = resolve(config.root, "src/runner/sw.js");
      frameHtml = resolve(config.root, "src/runner/frame.html");
      frameEntry = resolve(config.root, "src/runner/frame-entry.ts");
    },
    configureServer(server) {
      server.middlewares.use((request, response, next) => {
        const path = new URL(request.url ?? "/", "http://localhost").pathname;
        if (path === FRAME_ROUTE) {
          bundleFrame().then(
            (document) => {
              response.setHeader("content-type", "text/html");
              response.setHeader("cache-control", "no-cache");
              response.end(document);
            },
            (cause) => next(cause instanceof Error ? cause : new Error(String(cause))),
          );
          return;
        }
        const file =
          path === SERVICE_WORKER_ROUTE
            ? serviceWorker
            : path.startsWith(RUNTIME_ROUTE) && shipped(path.slice(RUNTIME_ROUTE.length))
              ? resolve(runtimeDir, path.slice(RUNTIME_ROUTE.length))
              : undefined;
        if (file === undefined || (path !== SERVICE_WORKER_ROUTE && !file.startsWith(runtimeDir))) {
          next();
          return;
        }
        response.setHeader("content-type", "text/javascript");
        response.setHeader("cache-control", "no-cache");
        response.end(readFileSync(file));
      });
    },
    async generateBundle() {
      this.emitFile({
        type: "asset",
        fileName: SERVICE_WORKER_ROUTE.slice(1),
        source: readFileSync(serviceWorker),
      });
      for (const file of readdirSync(runtimeDir).filter(shipped)) {
        this.emitFile({
          type: "asset",
          fileName: `${RUNTIME_ROUTE.slice(1)}${file}`,
          source: readFileSync(resolve(runtimeDir, file)),
        });
      }
      this.emitFile({
        type: "asset",
        fileName: FRAME_ROUTE.slice(1),
        source: await bundleFrame(),
      });
    },
  };
};
