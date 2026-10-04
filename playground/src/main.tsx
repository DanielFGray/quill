import { render } from "@solidjs/web";
import { Effect, Layer, ManagedRuntime } from "effect";
import { App } from "./app/App";
import { decodeSession, type Session } from "./app/session";
import { browserCompiler } from "./compiler/browser";
import { BrowserLayer, RUNTIME_SPECIFIER } from "./runner/browser";

const welcome: Session = {
  files: [
    {
      name: "main.quill",
      source: 'greeting : string\ngreeting = "hello, quill"\n',
    },
  ],
  active: "main.quill",
  host: "",
  modules: [],
  draws: false,
};

const runtime = ManagedRuntime.make(
  Layer.mergeAll(browserCompiler(RUNTIME_SPECIFIER), BrowserLayer),
);

// A link with no hash opens the welcome file, and so does one with a bad hash, with a warning.
const initial =
  location.hash === ""
    ? welcome
    : await Effect.runPromise(
        decodeSession(location.hash).pipe(
          Effect.catch((error) =>
            Effect.logWarning(`ignoring the URL hash: ${error.message}`).pipe(Effect.as(welcome)),
          ),
        ),
      );

render(() => <App initial={initial} runtime={runtime} />, document.getElementById("root")!);
