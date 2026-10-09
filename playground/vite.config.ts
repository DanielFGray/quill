import solid from "@solidjs/vite-plugin";
import { defineConfig } from "vitest/config";
import { quillCompiler } from "./src/compiler/plugin";
import { quillRunner } from "./src/runner/plugin";

export default defineConfig({
  plugins: [solid(), quillCompiler(), quillRunner()],
  worker: { format: "es" },
  // The curated examples live in the repository root and load through the example picker.
  server: { fs: { allow: [".."] } },
  // The tests exercise the compiler and the runner, not the DOM.
  test: {
    environment: "node",
    exclude: ["e2e/**", "node_modules/**"],
    include: ["src/**/*.test.ts", "../runner-core/**/*.test.ts"],
  },
});
