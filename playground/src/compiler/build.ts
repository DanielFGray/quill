// Builds cmd/quill-wasm from the Go source. Shared by the Vite plugin and the tests, so both
// run the compiler the repository holds now rather than a checked-in binary.
import { execFileSync } from "node:child_process";
import { mkdtempSync, readFileSync, rmSync } from "node:fs";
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
  const dir = mkdtempSync(join(tmpdir(), "quill-wasm-"));
  const out = join(dir, "quill.wasm");
  const env = { ...process.env, GOOS: "js", GOARCH: "wasm" };
  try {
    execFileSync("go", ["build", "-o", out, "./cmd/quill-wasm"], { cwd: repoRoot, env });
    const goroot = execFileSync("go", ["env", "GOROOT"], { cwd: repoRoot }).toString().trim();
    return {
      wasm: readFileSync(out),
      glue: readFileSync(join(goroot, "lib", "wasm", "wasm_exec.js"), "utf8"),
    };
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }
}
