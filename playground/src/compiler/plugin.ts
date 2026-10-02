// Vite plugin: builds quill.wasm from the Go source and exposes it as the module
// `virtual:quill-wasm`, which loads Go's wasm_exec.js glue and default-exports the URL of the
// binary. In dev the binary is served from memory and rebuilt when Go source changes. In a
// production build it is emitted as a hashed asset. The .wasm is never checked in.
import type { Plugin } from "vite";
import { buildQuillWasm, repoRoot, type WasmBuild } from "./build";

const virtualId = "virtual:quill-wasm";
const resolvedId = `\0${virtualId}`;
const devPath = "/@quill/quill.wasm";

export function quillCompiler(): Plugin {
  let cached: WasmBuild | undefined;
  const build = () => (cached ??= buildQuillWasm());

  return {
    name: "quill-compiler",
    resolveId: (id) => (id === virtualId ? resolvedId : undefined),

    load(id) {
      if (id !== resolvedId) return undefined;
      const { glue, wasm } = build();
      if (this.environment.mode === "dev")
        return `${glue}\nexport default ${JSON.stringify(devPath)}`;
      const ref = this.emitFile({ type: "asset", name: "quill.wasm", source: wasm });
      return `${glue}\nexport default import.meta.ROLLUP_FILE_URL_${ref}`;
    },

    configureServer(server) {
      server.watcher.add([`${repoRoot}cmd/quill-wasm`, `${repoRoot}internal`]);
      server.watcher.on("change", (file) => {
        if (!file.endsWith(".go") || !file.startsWith(repoRoot)) return;
        cached = undefined;
        const module = server.environments.client.moduleGraph.getModuleById(resolvedId);
        if (module) server.environments.client.moduleGraph.invalidateModule(module);
        server.ws.send({ type: "full-reload" });
      });
      server.middlewares.use(devPath, (_request, response) => {
        response.setHeader("Content-Type", "application/wasm");
        response.setHeader("Cache-Control", "no-store");
        response.end(build().wasm);
      });
    },
  };
}
