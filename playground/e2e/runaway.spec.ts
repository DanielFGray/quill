import { readFileSync } from "node:fs";
import { test, expect } from "@playwright/test";
import { Effect } from "effect";
import { encodeSession } from "../src/app/session";

const fixture = new URL("./fixtures/runaway/", import.meta.url);

test("runaway drawing program is stopped while the page stays responsive", async ({ page }) => {
  const consoleErrors: Array<string> = [];
  page.on("console", (message) => {
    if (message.type() === "error") consoleErrors.push(message.text());
  });
  page.on("pageerror", (error) => consoleErrors.push(error.message));
  const hash = await Effect.runPromise(
    encodeSession({
      files: [{ name: "main.quill", source: readFileSync(new URL("main.quill", fixture), "utf8") }],
      active: "main.quill",
      host: readFileSync(new URL("host.js", fixture), "utf8"),
      modules: [{ name: "spin.js", js: readFileSync(new URL("spin.js", fixture), "utf8") }],
      draws: true,
    }),
  );
  await page.goto(`/#${hash}`);
  await expect(page.getByRole("button", { name: "Run" })).toBeEnabled();
  await page.getByRole("button", { name: "Run" }).click();
  // The frame spins; the parent-side timeout ends the run by removing it.
  await expect(page.getByRole("heading", { name: /timed out after/ })).toBeVisible({
    timeout: 20_000,
  });
  // The page answers: Run is offered again, and a second run starts.
  await expect(page.getByRole("button", { name: "Run" })).toBeEnabled();
  await page.getByRole("button", { name: "Run" }).click();
  await expect(page.getByText("Running…")).toBeVisible();
  expect(consoleErrors).toEqual([]);
});
