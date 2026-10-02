// Vite plugin for the runner's build-time files: the runtime, served as the
// repository's own unbundled ES modules at /quill-runtime/, and the service worker
// that serves published modules, at /quill-run-sw.js. Nothing is copied into the
// playground; dev serves the files in place and a build emits them as assets.
import { readdirSync, readFileSync } from "node:fs";
import { resolve } from "node:path";
import type { Plugin } from "vite";

const RUNTIME_ROUTE = "/quill-runtime/";
const SERVICE_WORKER_ROUTE = "/quill-run-sw.js";

// The runtime's tests and its test fixture are not part of what ships.
const shipped = (file: string): boolean =>
  file.endsWith(".js") && !file.endsWith(".test.js") && file !== "fixture.js";

export const quillRunner = (): Plugin => {
  let runtimeDir = "";
  let serviceWorker = "";
  return {
    name: "quill-runner",
    configResolved(config) {
      runtimeDir = resolve(config.root, "../runtime/js");
      serviceWorker = resolve(config.root, "src/runner/sw.js");
    },
    configureServer(server) {
      server.middlewares.use((request, response, next) => {
        const path = new URL(request.url ?? "/", "http://localhost").pathname;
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
    generateBundle() {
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
    },
  };
};
