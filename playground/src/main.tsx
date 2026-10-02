import { render } from "@solidjs/web"
import { createSignal } from "solid-js"
import { Effect } from "effect"

const App = () => {
  const [greeting] = createSignal(Effect.runSync(Effect.succeed("Quill playground")))
  return <h1>{greeting()}</h1>
}

render(() => <App />, document.getElementById("root")!)
