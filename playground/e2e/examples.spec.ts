import { readdirSync } from "node:fs";
import { join } from "node:path";
import { pathToFileURL, fileURLToPath } from "node:url";
import { test } from "@playwright/test";
import { checkExample } from "./checks";
import type { ExampleDefinition } from "../src/examples/define";

const examplesDirectory = fileURLToPath(new URL("../../examples/", import.meta.url));
const exampleDirectories = readdirSync(examplesDirectory, { withFileTypes: true })
  .filter((entry) => entry.isDirectory())
  .map((entry) => entry.name)
  .filter((directory) => readdirSync(join(examplesDirectory, directory)).includes("example.ts"));
const examples = await Promise.all(
  exampleDirectories.map(async (key) => {
    const descriptor: { readonly default: ExampleDefinition } = await import(
      pathToFileURL(join(examplesDirectory, key, "example.ts")).href
    );
    return { key, definition: descriptor.default };
  }),
);

for (const { key, definition } of examples.toSorted(
  (left, right) => left.definition.order - right.definition.order,
)) {
  test(`example: ${definition.title}`, async ({ page }) => {
    await checkExample(page, definition, async () => {
      await page.goto("/");
      await page.getByRole("combobox", { name: "Load an example" }).selectOption(key);
    });
  });
}
