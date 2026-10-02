// Builds cmd/quill-wasm from the Go source. Shared by the Vite plugin and the tests, so both
// run the compiler the repository holds now rather than a checked-in binary.
import { execFileSync } from "node:child_process";
import { mkdtempSync, readFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { fileURLToPath } from "node:url";

export const repoRoot = fileURLToPath(new URL("../../../", import.meta.url));

export interface WasmBuild {
  readonly wasm: Uint8Array;
  /** The Go runtime glue for the browser. It defines `globalThis.Go` and nothing else. */
  readonly glue: string;
}

export function buildQuillWasm(): WasmBuild {
  const out = join(mkdtempSync(join(tmpdir(), "quill-wasm-")), "quill.wasm");
  const env = { ...process.env, GOOS: "js", GOARCH: "wasm" };
  execFileSync("go", ["build", "-o", out, "./cmd/quill-wasm"], { cwd: repoRoot, env });
  const goroot = execFileSync("go", ["env", "GOROOT"], { cwd: repoRoot }).toString().trim();
  return {
    wasm: readFileSync(out),
    glue: readFileSync(join(goroot, "lib", "wasm", "wasm_exec.js"), "utf8"),
  };
}
