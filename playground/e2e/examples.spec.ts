import { readdirSync } from "node:fs";
import { join } from "node:path";
import { pathToFileURL, fileURLToPath } from "node:url";
import { expect, test } from "@playwright/test";
import { checkExample, skipWithoutWebgl } from "./checks";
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
    // The WebGL example can only draw where the browser gives it a context.
    if (key === "webgl") await skipWithoutWebgl(page);
    await checkExample(page, definition, async () => {
      await page.goto("/");
      await page.getByRole("combobox", { name: "Load an example" }).selectOption(key);
    });
    if (key === "pure-values") {
      await expect(
        page
          .getByRole("region", { name: "Example readme" })
          .getByRole("heading", { name: "Pure values and calls" }),
      ).toBeVisible();
    }
    if (key === "do-block") {
      await expect(page.getByRole("region", { name: "Example readme" })).toHaveCount(0);
    }
  });
}

// A link with no hash opens the first example by order, which is Launch control.
test("the playground opens on the first example", async ({ page }) => {
  const [first] = examples.toSorted(
    (left, right) => left.definition.order - right.definition.order,
  );
  expect(first?.key).toBe("launch");
  await checkExample(page, first!.definition, async () => {
    await page.goto("/");
    await expect(
      page
        .getByRole("region", { name: "Example readme" })
        .getByRole("heading", { name: "Launch control" }),
    ).toBeVisible();
  });
});

test("switching to an example without a README removes the previous README", async ({ page }) => {
  await page.goto("/");
  const select = page.getByRole("combobox", { name: "Load an example" });
  const readme = page.getByRole("region", { name: "Example readme" });
  await select.selectOption("pure-values");
  await expect(readme).toBeVisible();
  await select.selectOption("do-block");
  await expect(readme).toHaveCount(0);
});
