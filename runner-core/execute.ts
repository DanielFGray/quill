// What the Worker does for one run: load the host stub, build the host Map the program
// reads capabilities from, wrap every host function so each call is recorded, run the
// chosen binding, and read its Exit as data.
//
// Everything is reported as it happens (a call, a printed line, a host fault), so a run
// that is cut off still leaves what it did. This file is the Worker's whole program minus
// the message plumbing, so a test can drive it under node. It imports the runtime and the
// program by URL, which is how their relative imports resolve for real.
import { Predicate } from "effect";
import ErrorStackParser from "error-stack-parser";
import { displayValue, type RefIdentity } from "./display";
import type { Display, HostFault, RunExit, Site, TimelineEvent, TraceEvent } from "./protocol";

type EncodedExit = typeof RunExit.Encoded;
export type ExecutionRequest = {
  readonly entryUrl: string;
  readonly runtimeUrl: string;
  readonly hostSource: string;
  readonly binding: string;
};
export type ExecutionResult =
  | { readonly kind: "completed"; readonly exit: EncodedExit; readonly durationMs: number }
  | {
      readonly kind: "loadFailed";
      readonly what: Reason["what"];
      readonly message: string;
      readonly site?: Site;
    };
type Send = (event: TimelineEvent) => void;

export const execute = async (request: ExecutionRequest, send: Send): Promise<ExecutionResult> => {
  try {
    return { kind: "completed", ...(await executeRun(request, send)) };
  } catch (thrown) {
    if (thrown instanceof Unloadable) return { kind: "loadFailed", ...thrown.reason };
    throw thrown;
  }
};

interface Reason {
  readonly what: "module" | "host" | "runtime";
  readonly message: string;
  readonly site?: Site;
}

// A load step that cannot continue throws its reason, so the steps below read as a
// straight line.
class Unloadable {
  readonly reason: Reason;
  constructor(what: Reason["what"], message: string, site?: Site) {
    this.reason = site === undefined ? { what, message } : { what, message, site };
  }
}

const executeRun = async (
  request: ExecutionRequest,
  send: Send,
): Promise<{ readonly exit: EncodedExit; readonly durationMs: number }> => {
  const runtime = await loadRuntime(request.runtimeUrl);
  const stub = await loadStub(request.hostSource, (text) => send({ _tag: "Print", text }));
  const row = recordingRow(stub, runtime.refIdentity, send);
  const restore = runtime.observe({
    report: (event) => {
      send(toTraceEvent(event, runtime.refIdentity, request.entryUrl));
    },
  });
  try {
    const effect = await loadEntry(request.entryUrl, request.binding);
    const started = performance.now();
    const exit = await runtime.run(effect, row);
    return {
      exit: readExit(exit, runtime.refIdentity),
      durationMs: performance.now() - started,
    };
  } finally {
    restore();
  }
};

// Run answers with a promise for the exit, so the worker waits for the run rather than
// reading an exit that is not there yet. The observer stays installed until the run has
// answered, because a host operation that wakes on a later turn of the event loop reports
// events after the first drain.
interface Runtime {
  readonly refIdentity: RefIdentity;
  readonly run: (effect: unknown, host: Map<string, object>) => Promise<unknown>;
  readonly observe: (observer: {
    readonly report: (event: RuntimeTraceEvent) => void;
  }) => () => void;
}

type RuntimeTraceEvent =
  | {
      readonly kind: "raised";
      readonly value: unknown;
      readonly defect?: true;
      readonly site: string;
    }
  | {
      readonly kind: "caught";
      readonly tag: string;
      readonly site: string;
    }
  | {
      readonly kind: "passed";
      readonly tag: string;
      readonly handles: ReadonlyArray<string>;
      readonly site: string;
    }
  | { readonly kind: "lookup"; readonly label: string | symbol; readonly site: string };

// The runtime's Ref identity table is private to ref.js, so both modules are imported
// from the URLs the program imports them from: one module instance, one table.
const loadRuntime = async (runtimeUrl: string): Promise<Runtime> => {
  try {
    const index: unknown = await import(/* @vite-ignore */ runtimeUrl);
    const ref: unknown = await import(/* @vite-ignore */ new URL("./ref.js", runtimeUrl).href);
    if (!Predicate.hasProperty(index, "Run") || !Predicate.isFunction(index.Run)) {
      throw new Unloadable("runtime", "the runtime does not export Run");
    }
    if (!Predicate.hasProperty(index, "Observe") || !Predicate.isFunction(index.Observe)) {
      throw new Unloadable("runtime", "the runtime does not export Observe");
    }
    if (!Predicate.hasProperty(ref, "refIdentity") || !Predicate.isFunction(ref.refIdentity)) {
      throw new Unloadable("runtime", "the runtime's ref.js does not export refIdentity");
    }
    const { Run } = index;
    const { Observe } = index;
    const identity = ref.refIdentity;
    return {
      refIdentity: (value) => numberOrUndefined(identity(value)),
      run: (effect, host) => Reflect.apply(Run, undefined, [effect, host]),
      observe: (observer) => {
        const restore: unknown = Reflect.apply(Observe, undefined, [observer]);
        if (!Predicate.isFunction(restore)) {
          throw new Unloadable(
            "runtime",
            "the runtime's Observe did not return a restore function",
          );
        }
        return () => Reflect.apply(restore, undefined, []);
      },
    };
  } catch (thrown) {
    throw asUnloadable("runtime", thrown);
  }
};

/** Parse a raw stack with ErrorStackParser, then keep the frame in this run's published tree. */
export const parseStackSite = (stack: string, entryUrl: string): Site | undefined => {
  // ErrorStackParser throws on an empty stack instead of finding no frames.
  if (stack === "") return undefined;
  const error = new Error();
  error.stack = stack;
  const root = new URL(".", entryUrl);
  // A stack in a shape the parser does not know means no site, not a failed report.
  const frames = (() => {
    try {
      return ErrorStackParser.parse(error);
    } catch {
      return [];
    }
  })();
  for (const frame of frames) {
    if (
      frame.fileName === undefined ||
      frame.lineNumber === undefined ||
      frame.columnNumber === undefined
    ) {
      continue;
    }
    try {
      // V8 marks an awaited frame with an "async " prefix that is not part of the location.
      // Left in, the name resolves as a relative path, which can land inside the tree.
      const url = new URL(frame.fileName.replace(/^async /, ""), entryUrl);
      if (url.origin !== root.origin || !url.pathname.startsWith(root.pathname)) continue;
      return {
        module: decodeURIComponent(url.pathname.slice(root.pathname.length)),
        line: frame.lineNumber - 1,
        column: frame.columnNumber - 1,
      };
    } catch {
      continue;
    }
  }
  return undefined;
};

const toTraceEvent = (
  event: RuntimeTraceEvent,
  refIdentity: RefIdentity,
  entryUrl: string,
): TraceEvent => {
  const site = parseStackSite(event.site, entryUrl);
  const located = site === undefined ? {} : { site };
  switch (event.kind) {
    case "raised":
      return {
        _tag: "raised",
        defect: event.defect === true,
        value: displayValue(event.value, refIdentity),
        ...located,
      };
    case "caught":
      return { _tag: "caught", tag: event.tag, ...located };
    case "passed":
      return { _tag: "passed", tag: event.tag, handles: event.handles, ...located };
    case "lookup":
      return { _tag: "lookup", label: String(event.label), ...located };
    default: {
      const exhaustive: never = event;
      return exhaustive;
    }
  }
};

// Importing the entry both links the program and runs its top-level code, and the import
// reports either failure the same way. So any rejection is a failure to start the program,
// and it carries the site the stack gives when there is one. A throw from a Run step is
// different: it reaches the run as a defect.
// The module's $entry gives the binding with the defaults its run reads built, as $run
// does for main (design.md#run-entry). It gives nothing for a name that is not an Effect
// of the module: a function, or a pure value, has nothing to hand to Run.
const loadEntry = async (entryUrl: string, binding: string): Promise<unknown> => {
  let module: unknown;
  try {
    module = await import(/* @vite-ignore */ entryUrl);
  } catch (thrown) {
    throw new Unloadable("module", describe(thrown), parseStackSite(stackText(thrown), entryUrl));
  }
  if (!Predicate.hasProperty(module, "$entry") || !Predicate.isFunction(module.$entry)) {
    throw new Unloadable("module", "the module exports no $entry, so it was not built to be run");
  }
  const effect: unknown = Reflect.apply(module.$entry, undefined, [binding]);
  if (effect === undefined) {
    throw new Unloadable(
      "module",
      `"${binding}" is not an Effect of the module, so it cannot be run`,
    );
  }
  return effect;
};

const stackText = (thrown: unknown): string =>
  thrown instanceof Error && typeof thrown.stack === "string" ? thrown.stack : "";

type Stub = ReadonlyMap<string, Readonly<Record<string, (...args: Array<unknown>) => unknown>>>;

// The host source is a module whose default export is `(io) => ({ label: { fn() {} } })`.
// A data: URL imports it with no relative imports to resolve and no file to publish.
const loadStub = async (hostSource: string, print: (text: string) => void): Promise<Stub> => {
  if (hostSource.trim() === "") return new Map();
  try {
    const module: unknown = await import(/* @vite-ignore */ dataUrl(hostSource));
    if (!Predicate.hasProperty(module, "default") || !Predicate.isFunction(module.default)) {
      throw new Unloadable("host", "the host source must `export default` a function of `io`");
    }
    const made: unknown = Reflect.apply(module.default, undefined, [{ print }]);
    if (!Predicate.isObject(made)) {
      throw new Unloadable("host", "the host function must return an object of capabilities");
    }
    const capabilities = new Map<string, Record<string, (...args: Array<unknown>) => unknown>>();
    for (const [label, capability] of Object.entries(made)) {
      if (!Predicate.isObject(capability)) {
        throw new Unloadable("host", `capability "${label}" must be an object of functions`);
      }
      const fns: Record<string, (...args: Array<unknown>) => unknown> = {};
      for (const [name, fn] of Object.entries(capability)) {
        if (!Predicate.isFunction(fn)) {
          throw new Unloadable("host", `capability "${label}": "${name}" must be a function`);
        }
        fns[name] = (...args) => Reflect.apply(fn, capability, args);
      }
      capabilities.set(label, fns);
    }
    return capabilities;
  } catch (thrown) {
    throw asUnloadable("host", thrown);
  }
};

// Builds the Map the program reads capabilities from. Each call, and each host fault,
// is sent as it happens.
const recordingRow = (stub: Stub, refIdentity: RefIdentity, send: Send): Map<string, object> => {
  const show = (value: unknown): Display => displayValue(value, refIdentity);
  const fault = (fault: HostFault) => send({ _tag: "Fault", fault });

  const record =
    (label: string, fn: string, impl: (...args: Array<unknown>) => unknown) =>
    (...args: Array<unknown>): unknown => {
      const shown = args.map(show);
      try {
        const result = impl(...args);
        send({ _tag: "Call", call: { label, fn, args: shown, result: show(result) } });
        return result;
      } catch (thrown) {
        const message = describe(thrown);
        send({ _tag: "Call", call: { label, fn, args: shown, thrown: message } });
        fault({ _tag: "HostThrew", label, fn, message });
        throw thrown;
      }
    };

  // The runtime asks `has` before `get`, and a miss there is the only moment the
  // missing label is known, so a subclass of Map is how it is caught.
  const row = new (class extends Map<string, object> {
    override has(key: string): boolean {
      if (super.has(key)) return true;
      fault({ _tag: "MissingCapability", label: key });
      return false;
    }
  })();

  for (const [label, fns] of stub) {
    const wrapped = new Map(Object.entries(fns).map(([fn, impl]) => [fn, record(label, fn, impl)]));
    row.set(
      label,
      new Proxy(
        {},
        {
          get: (_target, name) => {
            if (!Predicate.isString(name)) return undefined;
            const found = wrapped.get(name);
            if (found) return found;
            fault({ _tag: "MissingCapability", label, fn: name });
            return () => {
              throw new Error(`the host stub has no function "${name}" in "${label}"`);
            };
          },
        },
      ),
    );
  }
  return row;
};

// An Exit is an object with value() -> [value, ok] and cause() -> [cause, ok]; a
// Cause names its channel with isFailure/isDefect/isInterrupted and hands the payload
// out of typed()/defect()/interruptedBy(), each [payload, ok]. See runtime/js/cause.js.
const readExit = (exit: unknown, refIdentity: RefIdentity): EncodedExit => {
  const show = (value: unknown): Display => displayValue(value, refIdentity);
  const [value, succeeded] = pair(callMethod(exit, "value"));
  if (succeeded) return { kind: "success", value: show(value) };
  const [cause] = pair(callMethod(exit, "cause"));
  if (callMethod(cause, "isFailure") === true) {
    return { kind: "failure", channel: "fail", error: show(pair(callMethod(cause, "typed"))[0]) };
  }
  if (callMethod(cause, "isInterrupted") === true) {
    const [by] = pair(callMethod(cause, "interruptedBy"));
    return { kind: "failure", channel: "interrupt", interruptedBy: show(by) };
  }
  return {
    kind: "failure",
    channel: "die",
    defect: show(pair(callMethod(cause, "defect"))[0]),
  };
};

const callMethod = (target: unknown, name: string): unknown =>
  Predicate.hasProperty(target, name) && Predicate.isFunction(target[name])
    ? Reflect.apply(target[name], target, [])
    : undefined;

const pair = (value: unknown): readonly [unknown, boolean] =>
  Array.isArray(value) ? [value[0], value[1] === true] : [undefined, false];

const numberOrUndefined = (value: unknown): number | undefined =>
  Predicate.isNumber(value) ? value : undefined;

// An Unloadable thrown inside a load step passes through the step's own catch unchanged.
const asUnloadable = (what: Reason["what"], thrown: unknown): Unloadable =>
  thrown instanceof Unloadable ? thrown : new Unloadable(what, describe(thrown));

const describe = (thrown: unknown): string =>
  thrown instanceof Error ? `${thrown.name}: ${thrown.message}` : String(thrown);

const dataUrl = (source: string): string => {
  const bytes = new TextEncoder().encode(source);
  let binary = "";
  for (const byte of bytes) binary += String.fromCharCode(byte);
  return `data:text/javascript;base64,${btoa(binary)}`;
};
