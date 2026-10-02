import solid from "@solidjs/vite-plugin"
import { defineConfig } from "vite"

export default defineConfig({
  plugins: [solid()],
  worker: { format: "es" },
  // examples/ and regress/ live in the repository root and load through the example picker.
  server: { fs: { allow: [".."] } },
})
