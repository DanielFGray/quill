import { Context } from "effect";
import type { RunnerHandle } from "./protocol";

/** Starts a fresh sandboxed frame in the page's drawing mount. */
export class FrameHost extends Context.Service<
  FrameHost,
  { readonly start: (mountId: string) => RunnerHandle }
>()("quill/runner/FrameHost") {}
