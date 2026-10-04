import { defineConfig, devices } from "@playwright/test";

export default defineConfig({
  testDir: ".",
  testMatch: "**/*.spec.ts",
  fullyParallel: false,
  reporter: "list",
  use: {
    ...devices["Desktop Chrome"],
    baseURL: "http://127.0.0.1:4173",
    browserName: "chromium",
    // Phase A measured that a sandboxed frame earns its own renderer process
    // in full Chromium by default, but Playwright's headless shell keeps it
    // in-process unless site isolation is forced: without this flag a runaway
    // drawing program would freeze the e2e page itself instead of its frame.
    launchOptions: { args: ["--site-per-process"] },
  },
  webServer: {
    command: "bun run build && bun run preview --host 127.0.0.1 --port 4173 --strictPort",
    cwd: "..",
    url: "http://127.0.0.1:4173",
    reuseExistingServer: !process.env.CI,
    timeout: 120_000,
  },
});
