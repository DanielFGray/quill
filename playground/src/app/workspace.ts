// The workspace is the page's state: the files, the active tab, the host source, and the compile
// result of the files as they were when the user last paused typing. The URL hash mirrors the
// first three. It also holds where the user is looking: the focus that the editor and the trees
// share, and the request to move the editor's cursor.
import { Array as Arr, Effect, type ManagedRuntime } from "effect";
import { createMemo, createSignal } from "solid-js";
import { Compiler, type CompilerError } from "../compiler/compiler";
import type { Node, Result, SourceFile, Span } from "@quill/runner-core/contract";
import { indexToByte } from "@quill/runner-core/offsets";
import type { FrameHost } from "../runner/frame-host";
import type { ModuleHost, WorkerHost } from "../runner/client";
import { encodeSession, type Session } from "./session";
import { spanToRange, type IndexRange } from "./spans";

const debounceMs = 250;

export type AppRuntime = ManagedRuntime.ManagedRuntime<
  Compiler | FrameHost | ModuleHost | WorkerHost,
  CompilerError
>;

/**
 * Where the user is looking, as byte offsets into the file's compiled text. A tree highlights
 * the innermost node that covers it. `node` is set when the focus came from clicking that node,
 * so a node that shares its span with a child stays the one that was clicked.
 */
export interface Focus {
  readonly file: string;
  readonly start: number;
  readonly end: number;
  readonly node?: Node;
}

/** The result of compiling exactly `input`. */
export interface Compiled {
  readonly input: ReadonlyArray<SourceFile>;
  readonly result: Result;
}

/**
 * `onProgramChange` runs on every change to what would run — an edit, a host edit, a file
 * added, renamed, or closed, and a load — so the caller can retire anything that describes
 * the previous program, such as a run report. Switching tabs is not a program change: a
 * trace click switches files to show the code a report came from.
 */
export function createWorkspace(
  initial: Session,
  runtime: AppRuntime,
  onProgramChange: () => void = () => {},
) {
  const [files, setFiles] = createSignal<ReadonlyArray<SourceFile>>(initial.files);
  const [activeName, setActiveName] = createSignal(initial.active);
  const [host, setHost] = createSignal(initial.host);
  const [modules, setModules] = createSignal(initial.modules);
  const [draws, setDraws] = createSignal(initial.draws);
  // What the compiler sees. It trails `files` while the user types.
  const [compiled, setCompiled] = createSignal<ReadonlyArray<SourceFile>>(initial.files);
  // Written by the compile effect below, which runs inside the `result` memo and may finish
  // before the memo returns, so the write is made from an owned scope on purpose.
  const [settled, setSettled] = createSignal<Compiled | undefined>(undefined, { ownedWrite: true });
  const [focus, setFocus] = createSignal<Focus | undefined>(undefined);
  const [reveal, setReveal] = createSignal<IndexRange | undefined>(undefined);
  let latest: ReadonlyArray<SourceFile> = initial.files;
  let latestHost = initial.host;
  let latestModules = initial.modules;
  let latestDraws = initial.draws;
  let active = initial.active;
  let timer: ReturnType<typeof setTimeout> | undefined;

  // A Promise-returning memo: Solid holds the previous result on screen while the next
  // compile runs, and routes a CompilerError to the nearest <Errored>.
  const result = createMemo(() => {
    const input = compiled(); // read here: the Effect below runs outside Solid's tracking scope
    return runtime.runPromise(
      Compiler.use((compiler) => compiler.compile(input)).pipe(
        Effect.tap((compiledResult) =>
          Effect.sync(() => setSettled({ input, result: compiledResult })),
        ),
      ),
    );
  });

  const persist = () => {
    if (!Arr.isReadonlyArrayNonEmpty(latest)) return;
    runtime.runFork(
      encodeSession({
        files: latest,
        active,
        host: latestHost,
        modules: latestModules,
        draws: latestDraws,
      }).pipe(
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
  const settleSoon = () => {
    clearTimeout(timer);
    timer = setTimeout(commit, debounceMs);
  };
  const replaceFiles = (next: ReadonlyArray<SourceFile>, nextActive: string) => {
    latest = next;
    active = nextActive;
    setFiles(next);
    setActiveName(nextActive);
    onProgramChange();
  };
  const select = (name: string) => {
    active = name;
    setActiveName(name);
    persist();
  };
  const compiledSource = (name: string) => compiled().find((f) => f.name === name)?.source;

  return {
    files,
    activeName,
    activeFile: createMemo(() => files().find((f) => f.name === activeName())),
    result,
    /**
     * The latest compile result, readable anywhere: unlike `result`, it does not wait. It is
     * `undefined` until the first compile ends, and `input` says which files it is the result of.
     */
    settled,
    /** True when `settled` is the result of the files as they are now, with no edit waiting. */
    current: () => settled()?.input === files(),
    compiledSource,
    host,
    modules,
    draws,
    focus,
    reveal,

    edit(name: string, source: string) {
      latest = latest.map((f) => (f.name === name ? { name, source } : f));
      setFiles(latest);
      onProgramChange();
      settleSoon();
    },
    editHost(source: string) {
      latestHost = source;
      setHost(source);
      onProgramChange();
      settleSoon();
    },
    select,
    /** The editor's selection moved: `range` is in UTF-16 indexes of the text it shows. */
    focusFromEditor(name: string, range: IndexRange) {
      const source = compiledSource(name);
      if (source === undefined) return;
      setFocus({
        file: name,
        start: indexToByte(source, range.from),
        end: indexToByte(source, range.to),
      });
    },
    /** Selects `span` in the editor, opening the file's tab, and focuses the trees on it. */
    show(name: string, span: Span, node?: Node) {
      const source = compiledSource(name);
      if (source === undefined) return;
      if (name !== active) select(name);
      setFocus(
        node === undefined
          ? { file: name, start: span.start.offset, end: span.end.offset }
          : { file: name, start: span.start.offset, end: span.end.offset, node },
      );
      setReveal(spanToRange(source, span));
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
    /** Opens a program by replacing its files, host source, and local JavaScript modules. */
    load(
      next: ReadonlyArray<SourceFile>,
      host: string,
      modules: Session["modules"],
      draws: boolean,
    ) {
      latestHost = host;
      latestModules = modules;
      latestDraws = draws;
      setHost(host);
      setModules(modules);
      setDraws(draws);
      // The focus and reveal point into the previous program's text; they do not carry over.
      setFocus(undefined);
      setReveal(undefined);
      replaceFiles(next, next[0]?.name ?? "");
      commit();
    },
  };
}

export type Workspace = ReturnType<typeof createWorkspace>;
