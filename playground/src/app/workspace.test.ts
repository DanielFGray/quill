import { describe, expect, it } from "vitest";
import type { Session } from "./session";
import { createWorkspace, type AppRuntime } from "./workspace";

// The compiler and the URL hash are not under test: the runtime answers every compile with
// an empty result and drops every fork.
const runtime = {
  runPromise: () => Promise.resolve({ files: [], diagnostics: [] }),
  runFork: () => {},
} as unknown as AppRuntime;

const initial: Session = {
  files: [{ name: "main.quill", source: "main = ok(())" }],
  active: "main.quill",
  host: "",
  modules: [],
  draws: false,
};

describe("createWorkspace program changes", () => {
  it("reports every change to what would run, and no tab switch", () => {
    let changes = 0;
    const workspace = createWorkspace(initial, runtime, () => {
      changes++;
    });

    workspace.edit("main.quill", "main = ok(1)");
    workspace.editHost("export default () => ({})");
    workspace.add();
    workspace.rename("untitled2.quill", "lib.quill");
    workspace.select("main.quill");
    workspace.show("lib.quill", {
      start: { offset: 0, line: 1, col: 1 },
      end: { offset: 0, line: 1, col: 1 },
    });
    expect(changes).toBe(4);

    workspace.close("lib.quill");
    workspace.load([{ name: "other.quill", source: "main = ok(2)" }], "", [], false);
    expect(changes).toBe(6);
  });

  it("a load drops the previous program's focus and reveal", () => {
    const workspace = createWorkspace(initial, runtime);
    workspace.show("main.quill", {
      start: { offset: 0, line: 1, col: 1 },
      end: { offset: 4, line: 1, col: 5 },
    });
    expect(workspace.focus()).toBeDefined();
    expect(workspace.reveal()).toBeDefined();

    workspace.load([{ name: "other.quill", source: "main = ok(2)" }], "", [], false);
    expect(workspace.focus()).toBeUndefined();
    expect(workspace.reveal()).toBeUndefined();
  });
});
