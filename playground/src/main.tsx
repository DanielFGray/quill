import { render } from "@solidjs/web";
import { Effect, Layer, ManagedRuntime } from "effect";
import { App } from "./app/App";
import { examples, loadExample } from "./app/examples";
import { decodeSession, type Session } from "./app/session";
import { browserCompiler } from "./compiler/browser";
import { BrowserLayer, RUNTIME_SPECIFIER } from "./runner/browser";

const runtime = ManagedRuntime.make(
  Layer.mergeAll(browserCompiler(RUNTIME_SPECIFIER), BrowserLayer),
);

// A link with no hash opens the first example, and so does one with a bad hash, with a warning.
const first = async (): Promise<{ session: Session; readme: string }> => {
  const example = examples[0]!;
  const loaded = await loadExample(example);
  return {
    session: {
      files: loaded.files as Session["files"],
      active: loaded.files[0]!.name,
      host: loaded.host,
      modules: loaded.modules,
      draws: example.draws === true,
    },
    readme: loaded.readme,
  };
};

const opening =
  location.hash === ""
    ? await first()
    : await Effect.runPromise(
        decodeSession(location.hash).pipe(
          Effect.map((session) => ({ session, readme: "" })),
          Effect.catch((error) =>
            Effect.logWarning(`ignoring the URL hash: ${error.message}`).pipe(
              Effect.flatMap(() => Effect.promise(first)),
            ),
          ),
        ),
      );

render(
  () => <App initial={opening.session} initialReadme={opening.readme} runtime={runtime} />,
  document.getElementById("root")!,
);
