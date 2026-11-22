// A ModuleHost and a WorkerHost for tests under node. Modules are written to a temp
// directory and imported as file URLs, so their relative imports resolve for real,
// exactly as they do from the service worker's virtual directory in the browser. The
// Worker is a worker_threads thread running the bundled `execute`.
import { mkdirSync, mkdtempSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { dirname, join } from "node:path";
import { fileURLToPath, pathToFileURL } from "node:url";
import { Worker } from "node:worker_threads";
import { Effect, Layer } from "effect";
import { build } from "vite";
import { ModuleHost, WorkerHost } from "../client";
import type { RunnerHandle } from "../protocol";

const runtimeIndex = fileURLToPath(new URL("../../../../runtime/js/index.js", import.meta.url));
const workerEntry = fileURLToPath(new URL("./node-worker.ts", import.meta.url));

/** Bundles the Worker entry once per process, with the same bundler the browser build uses. */
const bundleWorker = async (): Promise<string> => {
  const output = await build({
    configFile: false,
    logLevel: "silent",
    build: {
      write: false,
      ssr: workerEntry,
      target: "node22",
      rollupOptions: { output: { format: "es", entryFileNames: "worker.mjs" } },
    },
    ssr: { noExternal: true },
  });
  const chunks = (Array.isArray(output) ? output : [output]).flatMap((result) =>
    "output" in result ? result.output : [],
  );
  const entry = chunks.find((chunk) => chunk.type === "chunk" && chunk.isEntry);
  if (entry?.type !== "chunk") throw new Error("the Worker bundle has no entry chunk");
  const dir = mkdtempSync(join(tmpdir(), "quill-runner-worker-"));
  const file = join(dir, "worker.mjs");
  writeFileSync(file, entry.code);
  return file;
};

export const nodeLayer = async () => {
  const workerFile = await bundleWorker();
  return Layer.mergeAll(
    Layer.succeed(ModuleHost, {
      runtimeSpecifier: pathToFileURL(runtimeIndex).href,
      runtimeUrl: pathToFileURL(runtimeIndex).href,
      publish: (runId, modules) =>
        Effect.acquireRelease(
          Effect.sync(() => {
            const root = mkdtempSync(join(tmpdir(), "quill-run-"));
            // Without a package.json saying "type": "module", node re-parses each module to find out.
            writeFileSync(join(root, "package.json"), '{"type":"module"}');
            const dir = join(root, runId);
            mkdirSync(dir);
            // A stdlib module is named by its path, such as quill/clock.js.
            for (const { name, js } of modules) {
              mkdirSync(dirname(join(dir, name)), { recursive: true });
              writeFileSync(join(dir, name), js);
            }
            return dir;
          }),
          (dir) => Effect.sync(() => rmSync(join(dir, ".."), { recursive: true, force: true })),
        ).pipe(Effect.map((dir) => `${pathToFileURL(dir).href}/`)),
    }),
    Layer.succeed(WorkerHost, {
      start: (): RunnerHandle => {
        const worker = new Worker(workerFile);
        return {
          post: (request) => worker.postMessage(request),
          onMessage: (listener) => worker.on("message", listener),
          onError: (listener) => worker.on("error", (error: Error) => listener(error.message)),
          onHeartbeat: () => {},
          onInterrupt: () => {},
          interrupt: () => {},
          terminate: () => void worker.terminate(),
        };
      },
    }),
  );
};
