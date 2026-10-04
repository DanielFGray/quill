// The browser's ModuleHost and WorkerHost. A service worker (sw.js) serves
// /quill-run/<run id>/ from the Cache API, the runtime is served unbundled at
// /quill-runtime/ by the Vite plugin, and each run starts a fresh module Worker.
import { Effect, Layer, Predicate, Schema } from "effect";
import { ModuleHost, WorkerHost, type ModuleSource } from "./client";
import { FrameHost } from "./frame-host";
import { LoadFailed } from "./protocol";
import {
  FrameHeartbeat,
  type FrameEnvelope,
  type RunnerHandle,
  type WorkerRequest,
} from "./protocol";

/** What to give the compiler as the runtime import specifier. */
export const RUNTIME_SPECIFIER = "/quill-runtime/index.js";

const SERVICE_WORKER_URL = "/quill-run-sw.js";
const FRAME_DOCUMENT_URL = "/quill-frame.html";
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
  Layer.succeed(FrameHost, { start: startFrame }),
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
function startWorker(): RunnerHandle {
  const worker = new Worker(new URL("./worker.ts", import.meta.url), { type: "module" });
  return {
    post: (message) => worker.postMessage(message),
    onMessage: (listener) => {
      worker.onmessage = (event: MessageEvent<unknown>) => listener(event.data);
    },
    onError: (listener) => {
      worker.onerror = (event) => listener(event.message);
      worker.onmessageerror = () => listener("the Worker sent a message that could not be read");
    },
    onHeartbeat: () => {},
    onInterrupt: () => {},
    interrupt: () => {},
    terminate: () => worker.terminate(),
  };
}

// One frame run: an opaque-origin iframe (sandbox="allow-scripts", no
// allow-same-origin, so a runaway loop cannot freeze the page) in the mount
// the page shows beside the output. Removing the element ends the run: the
// timeout path terminates the handle, which destroys the frame's process.
//
// Posts before the frame armed its handler wait in the handle: the frame
// answers its load with frame-ready, and only then does the request go out.
// A frame that never answers leaves the run to the timeout, with whatever it
// sent (nothing, for a loop that never yields). A function declaration, so
// the layer above can name it before this line runs.
function startFrame(mountId: string): RunnerHandle {
  const iframe = document.createElement("iframe");
  iframe.setAttribute("sandbox", "allow-scripts");
  iframe.src = FRAME_DOCUMENT_URL;
  iframe.title = "Program canvas";
  let wrapped: ((event: MessageEvent<unknown>) => void) | undefined;
  let queued: WorkerRequest | FrameEnvelope | undefined;
  let armed = false;
  let heartbeat: (() => void) | undefined;
  let interrupted = false;
  let interruptListener: () => void = () => {};
  const handle: RunnerHandle = {
    post: (message) => {
      if (!armed) {
        queued = message;
        return;
      }
      iframe.contentWindow?.postMessage(message, "*");
    },
    onMessage: (listener) => {
      if (wrapped !== undefined) window.removeEventListener("message", wrapped);
      wrapped = (event: MessageEvent<unknown>) => {
        if (event.source !== iframe.contentWindow) return;
        const data: unknown = event.data;
        if (
          Predicate.isObject(data) &&
          Predicate.hasProperty(data, "tag") &&
          data.tag === "frame-ready"
        ) {
          armed = true;
          if (queued !== undefined) {
            iframe.contentWindow?.postMessage(queued, "*");
            queued = undefined;
          }
          return;
        }
        if (Schema.is(FrameHeartbeat)(event.data)) {
          heartbeat?.();
          return;
        }
        listener(event.data);
      };
      window.addEventListener("message", wrapped);
    },
    // A frame's script errors stay in its process: nothing arrives here. A
    // run whose frame never answers ends at the timeout, not here.
    onError: () => {},
    onHeartbeat: (listener) => {
      heartbeat = listener;
    },
    onInterrupt: (listener) => {
      interruptListener = listener;
      if (interrupted) listener();
    },
    interrupt: () => {
      interrupted = true;
      interruptListener();
    },
    terminate: () => {
      if (wrapped !== undefined) window.removeEventListener("message", wrapped);
      iframe.remove();
    },
  };
  // Without a mount the request waits in the handle and the run ends at the
  // timeout, the same as a frame that never answers. The page keeps Run
  // disabled until the drawing section renders, so this stays unreachable.
  document.getElementById(mountId)?.appendChild(iframe);
  return handle;
}
