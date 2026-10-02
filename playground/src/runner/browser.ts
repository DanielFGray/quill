// The browser's ModuleHost and WorkerHost. A service worker (sw.js) serves
// /quill-run/<run id>/ from the Cache API, the runtime is served unbundled at
// /quill-runtime/ by the Vite plugin, and each run starts a fresh module Worker.
import { Effect, Layer } from "effect";
import { ModuleHost, WorkerHost, type ModuleSource, type WorkerHandle } from "./client";
import { LoadFailed } from "./protocol";

/** What to give the compiler as the runtime import specifier. */
export const RUNTIME_SPECIFIER = "/quill-runtime/index.js";

const SERVICE_WORKER_URL = "/quill-run-sw.js";
const CACHE = "quill-run";
const RUN_ROOT = "/quill-run/";

export const BrowserLayer = Layer.mergeAll(
  Layer.succeed(ModuleHost, {
    runtimeSpecifier: RUNTIME_SPECIFIER,
    runtimeUrl: new URL(RUNTIME_SPECIFIER, globalThis.location.href).href,
    publish: (runId, modules) =>
      Effect.acquireRelease(publishModules(runId, modules), () => unpublish(runId)),
  }),
  Layer.succeed(WorkerHost, { start: startWorker }),
);

const failed = (message: string) => new LoadFailed({ what: "module", message });

const publishModules = (runId: string, modules: ReadonlyArray<ModuleSource>) =>
  Effect.tryPromise({
    try: async () => {
      await serviceWorkerControlling();
      const cache = await caches.open(CACHE);
      for (const { name, js } of modules) {
        const url = new URL(`${RUN_ROOT}${runId}/${name}`, globalThis.location.href);
        await cache.put(url, new Response(js, { headers: { "content-type": "text/javascript" } }));
      }
      return new URL(`${RUN_ROOT}${runId}/`, globalThis.location.href).href;
    },
    catch: (cause) => failed(`could not publish the modules: ${String(cause)}`),
  });

// Dropping the run's entries is housekeeping after the run has ended; a failure
// leaves stale cache entries that no later run id will ever ask for.
const unpublish = (runId: string) =>
  Effect.promise(async () => {
    const cache = await caches.open(CACHE);
    for (const request of await cache.keys()) {
      if (new URL(request.url).pathname.startsWith(`${RUN_ROOT}${runId}/`)) {
        await cache.delete(request);
      }
    }
  });

// The Worker's imports only reach the service worker once the page is controlled.
const serviceWorkerControlling = async (): Promise<void> => {
  const container = navigator.serviceWorker;
  await container.register(SERVICE_WORKER_URL);
  await container.ready;
  if (container.controller) return;
  await new Promise<void>((resolve, reject) => {
    container.addEventListener("controllerchange", () => resolve(), { once: true });
    setTimeout(
      () => reject(new Error("the service worker did not take control of the page")),
      5000,
    );
  });
};

// A function declaration, so the layer above can name it before this line runs.
function startWorker(): WorkerHandle {
  const worker = new Worker(new URL("./worker.ts", import.meta.url), { type: "module" });
  return {
    post: (request) => worker.postMessage(request),
    onMessage: (listener) => {
      worker.onmessage = (event: MessageEvent<unknown>) => listener(event.data);
    },
    onError: (listener) => {
      worker.onerror = (event) => listener(event.message);
      worker.onmessageerror = () => listener("the Worker sent a message that could not be read");
    },
    terminate: () => worker.terminate(),
  };
}
