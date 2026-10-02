// Serves the emitted modules of a run from the Cache API, so that a Worker imports
// them from /quill-run/<run id>/<name>.js and their relative imports ("./lib.js")
// resolve natively. The page writes the modules into the cache; this worker only reads.
//
// It is plain JavaScript, served as it is, because a service worker cannot be a
// bundled module in every browser.
const CACHE = "quill-run";
const PREFIX = "/quill-run/";

self.addEventListener("install", () => self.skipWaiting());

// Claiming at once lets the page that registered this worker use it without a reload.
self.addEventListener("activate", (event) => event.waitUntil(self.clients.claim()));

self.addEventListener("fetch", (event) => {
  const url = new URL(event.request.url);
  if (url.origin !== self.location.origin || !url.pathname.startsWith(PREFIX)) return;
  event.respondWith(
    caches
      .open(CACHE)
      .then((cache) => cache.match(url.href))
      .then((hit) => hit ?? new Response("this run's module is not published", { status: 404 })),
  );
});
