// The workspace is the page's state: the files, the active tab, and the compile result of the
// files as they were when the user last paused typing. The URL hash mirrors the first two.
import { Array as Arr, Effect, type ManagedRuntime } from "effect";
import { createMemo, createSignal } from "solid-js";
import { Compiler, type CompilerError } from "../compiler/compiler";
import type { SourceFile } from "../compiler/contract";
import { encodeSession, type Session } from "./session";

const debounceMs = 250;

export type AppRuntime = ManagedRuntime.ManagedRuntime<Compiler, CompilerError>;

export function createWorkspace(initial: Session, runtime: AppRuntime) {
  const [files, setFiles] = createSignal<ReadonlyArray<SourceFile>>(initial.files);
  const [activeName, setActiveName] = createSignal(initial.active);
  // What the compiler sees. It trails `files` while the user types.
  const [compiled, setCompiled] = createSignal<ReadonlyArray<SourceFile>>(initial.files);
  let latest: ReadonlyArray<SourceFile> = initial.files;
  let active = initial.active;
  let timer: ReturnType<typeof setTimeout> | undefined;

  // A Promise-returning memo: Solid holds the previous result on screen while the next
  // compile runs, and routes a CompilerError to the nearest <Errored>.
  const result = createMemo(() => {
    const files = compiled(); // read here: the Effect below runs outside Solid's tracking scope
    return runtime.runPromise(Compiler.use((compiler) => compiler.compile(files)));
  });

  const persist = () => {
    if (!Arr.isReadonlyArrayNonEmpty(latest)) return;
    runtime.runFork(
      encodeSession({ files: latest, active }).pipe(
        Effect.tap((hash) => Effect.sync(() => history.replaceState(null, "", `#${hash}`))),
        Effect.catch((error) =>
          Effect.logWarning(`could not write the URL hash: ${error.message}`),
        ),
      ),
    );
  };

  const commit = () => {
    clearTimeout(timer);
    setCompiled(latest);
    persist();
  };
  const replaceFiles = (next: ReadonlyArray<SourceFile>, nextActive: string) => {
    latest = next;
    active = nextActive;
    setFiles(next);
    setActiveName(nextActive);
  };

  return {
    files,
    activeName,
    activeFile: createMemo(() => files().find((f) => f.name === activeName())),
    result,
    compiledSource: (name: string) => compiled().find((f) => f.name === name)?.source,

    edit(name: string, source: string) {
      latest = latest.map((f) => (f.name === name ? { name, source } : f));
      setFiles(latest);
      clearTimeout(timer);
      timer = setTimeout(commit, debounceMs);
    },
    select(name: string) {
      active = name;
      setActiveName(name);
      persist();
    },
    add() {
      let n = latest.length + 1;
      while (latest.some((f) => f.name === `untitled${n}.quill`)) n++;
      const name = `untitled${n}.quill`;
      replaceFiles([...latest, { name, source: "" }], name);
      commit();
    },
    /** Returns false when the new name is empty or taken. Imports of the old name are not rewritten. */
    rename(from: string, to: string) {
      if (to === "" || (to !== from && latest.some((f) => f.name === to))) return false;
      replaceFiles(
        latest.map((f) => (f.name === from ? { ...f, name: to } : f)),
        active === from ? to : active,
      );
      commit();
      return true;
    },
    close(name: string) {
      if (latest.length === 1) return;
      const next = latest.filter((f) => f.name !== name);
      replaceFiles(next, active === name ? (next[0]?.name ?? active) : active);
      commit();
    },
    load(next: ReadonlyArray<SourceFile>) {
      replaceFiles(next, next[0]?.name ?? "");
      commit();
    },
  };
}

export type Workspace = ReturnType<typeof createWorkspace>;
