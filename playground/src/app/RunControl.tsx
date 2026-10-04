import { For } from "solid-js";
import type { Runner } from "./run";

/** Chooses which Effect binding of the active file to run, and runs it. */
export function RunControl(props: { runner: Runner; onRun: () => void }) {
  const stoppable = props.runner.stoppable;
  return (
    <div class="run-control">
      <select
        aria-label="Binding to run"
        disabled={props.runner.options().length === 0}
        value={props.runner.target()?.name ?? ""}
        onChange={(e) => props.runner.choose(e.currentTarget.value)}
      >
        <For each={props.runner.options()} fallback={<option value="">no runnable binding</option>}>
          {(binding) => <option value={binding.name}>{binding.name}</option>}
        </For>
      </select>
      <button
        class="action primary"
        aria-label={stoppable() ? "Stop" : "Run"}
        disabled={!stoppable() && props.runner.blocked() !== undefined}
        title={
          stoppable() ? "Stop the drawing program" : (props.runner.blocked() ?? "Run the binding")
        }
        onClick={() => (stoppable() ? props.runner.stop() : props.onRun())}
      >
        {stoppable() ? "■ Stop" : "▶ Run"}
      </button>
    </div>
  );
}
