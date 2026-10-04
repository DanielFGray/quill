import { readFileSync } from "node:fs";
import { join } from "node:path";
import { fileURLToPath, pathToFileURL } from "node:url";
import { test } from "@playwright/test";
import { checkExample, openFixture } from "./checks";
import type { ExampleDefinition } from "../src/examples/define";

const fixture = new URL("./fixtures/local-module/", import.meta.url);
const definition: ExampleDefinition = (
  await import(pathToFileURL(join(fileURLToPath(fixture), "example.ts")).href)
).default;

test("example-local JavaScript module is served beside emitted modules", async ({ page }) => {
  await checkExample(page, definition, () =>
    openFixture(page, {
      files: [{ name: "main.quill", source: readFileSync(new URL("main.quill", fixture), "utf8") }],
      active: "main.quill",
      host: readFileSync(new URL("host.js", fixture), "utf8"),
      modules: [{ name: "fs.js", js: readFileSync(new URL("fs.js", fixture), "utf8") }],
      draws: false,
    }),
  );
});
