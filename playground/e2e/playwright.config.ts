import { defineConfig, devices } from "@playwright/test";

export default defineConfig({
  testDir: ".",
  testMatch: "**/*.spec.ts",
  fullyParallel: false,
  reporter: "list",
  // Both browsers wait past the 5 s default when the machine is loaded: the page
  // compiles the example before Run enables. A wait that passes returns as soon as
  // its element appears, so a longer limit costs nothing at idle.
  expect: { timeout: 15_000 },
  use: { baseURL: "http://127.0.0.1:4173" },
  projects: [
    {
      name: "chromium",
      use: {
        ...devices["Desktop Chrome"],
        // Phase A measured that a sandboxed frame earns its own renderer process
        // in full Chromium by default, but Playwright's headless shell keeps it
        // in-process unless site isolation is forced: without this flag a runaway
        // drawing program would freeze the e2e page itself instead of its frame.
        launchOptions: { args: ["--site-per-process"] },
      },
    },
    // The frame runner leans on import maps and blob modules, where the engines
    // differ; Firefox is what a reader of the deployed playground may use.
    // Firefox loads a sandboxed frame with an opaque origin in its creator's
    // process, so a runaway drawing program freezes the whole tab and the
    // frame watchdog never runs. That limit is accepted: the browser's own
    // slow-script prompt is the way out, and the runaway case runs in Chromium
    // only. Site isolation is set to the desktop default (Playwright turns it
    // off) so the other frame cases see what a reader's Firefox does.
    {
      name: "firefox",
      testIgnore: "runaway.spec.ts",
      use: {
        ...devices["Desktop Firefox"],
        launchOptions: { firefoxUserPrefs: { "fission.webContentIsolationStrategy": 1 } },
      },
    },
  ],
  webServer: {
    command: "bun run build && bun run preview --host 127.0.0.1 --port 4173 --strictPort",
    cwd: "..",
    url: "http://127.0.0.1:4173",
    reuseExistingServer: !process.env.CI,
    timeout: 120_000,
  },
});
