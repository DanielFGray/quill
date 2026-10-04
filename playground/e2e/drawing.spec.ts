import { readFileSync } from "node:fs";
import { join } from "node:path";
import { fileURLToPath, pathToFileURL } from "node:url";
import { test } from "@playwright/test";
import { checkExample, openFixture } from "./checks";
import type { ExampleDefinition } from "../src/examples/define";

const fixture = new URL("./fixtures/drawing/", import.meta.url);
const definition: ExampleDefinition = (
  await import(pathToFileURL(join(fileURLToPath(fixture), "example.ts")).href)
).default;

test("drawing example draws in the frame and its probes pass", async ({ page }) => {
  await checkExample(page, definition, () =>
    openFixture(page, {
      files: [{ name: "main.quill", source: readFileSync(new URL("main.quill", fixture), "utf8") }],
      active: "main.quill",
      host: readFileSync(new URL("host.js", fixture), "utf8"),
      modules: [],
      draws: true,
    }),
  );
});
