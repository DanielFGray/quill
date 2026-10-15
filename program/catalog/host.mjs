// Bun host for program/catalog: fetches the catalogue over HTTP with fetch(),
// then runs the built program with the outcome already in hand. The source
// service stays synchronous on purpose: the host fetches before run(), so the
// program never depends on the runtime adopting a promise from a service.
import { $run } from "./catalog.js";

const url = process.argv[2];
if (!url) {
  console.error("usage: bun host.mjs <url>");
  process.exit(2);
}

let outcome;
try {
  const response = await fetch(url);
  if (!response.ok) {
    outcome = { _tag: "FetchFailed", message: "HTTP " + response.status + " for " + url };
  } else {
    outcome = { _tag: "Fetched", data: await response.json() };
  }
} catch (thrown) {
  outcome = { _tag: "FetchFailed", message: String(thrown) };
}

const exit = await $run(
  new Map([
    ["source", { fetchJson(requested) { return outcome; } }],
    ["out", { printLine(line) { console.log(line); } }],
  ]),
);

const [cause, failed] = exit.cause();
if (failed) {
  console.error("catalog defect: " + JSON.stringify(cause));
  process.exit(1);
}
