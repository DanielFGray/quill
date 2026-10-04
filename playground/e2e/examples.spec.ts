import { readFileSync } from "node:fs";
import { readdirSync } from "node:fs";
import { join } from "node:path";
import { pathToFileURL, fileURLToPath } from "node:url";
import { test, expect, type Page } from "@playwright/test";
import { Effect } from "effect";
import { encodeSession } from "../src/app/session";
import type { ExampleCheck, ExampleDefinition } from "../src/examples/define";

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
    const consoleErrors: Array<string> = [];
    page.on("console", (message) => {
      if (message.type() === "error") consoleErrors.push(message.text());
    });
    page.on("pageerror", (error) => consoleErrors.push(error.message));

    await page.goto("/");
    await page.getByRole("combobox", { name: "Load an example" }).selectOption(key);
    const run = () => runExample(page);

    const rejection = definition.checks.find(
      (check): check is Extract<ExampleCheck, { readonly kind: "rejected" }> =>
        check.kind === "rejected",
    );
    if (rejection) {
      await expect(
        page
          .getByRole("list", { name: "Compile diagnostics" })
          .getByText(new RegExp(`^${rejection.code}`)),
      ).toBeVisible();
      await expect(page.getByRole("button", { name: "Run" })).toBeDisabled();
    } else {
      await run();
      await assertChecks(page, definition.checks);
    }

    if (definition.test) await definition.test({ page, run });
    expect(consoleErrors).toEqual([]);
  });
}

test("example-local JavaScript module is served beside emitted modules", async ({ page }) => {
  const consoleErrors: Array<string> = [];
  page.on("console", (message) => {
    if (message.type() === "error") consoleErrors.push(message.text());
  });
  page.on("pageerror", (error) => consoleErrors.push(error.message));
  const fixture = new URL("./fixtures/local-module/", import.meta.url);
  const hash = await Effect.runPromise(
    encodeSession({
      files: [{ name: "main.quill", source: readFileSync(new URL("main.quill", fixture), "utf8") }],
      active: "main.quill",
      host: readFileSync(new URL("host.js", fixture), "utf8"),
      modules: [{ name: "fs.js", js: readFileSync(new URL("fs.js", fixture), "utf8") }],
    }),
  );
  await page.goto(`/#${hash}`);
  await runExample(page);
  await expect(page.getByRole("region", { name: "Printed output" })).toHaveText(
    "served from the local module",
  );
  await expect(page.getByRole("heading", { name: /succeeded/ })).toBeVisible();
  expect(consoleErrors).toEqual([]);
});

const runExample = async (page: Page): Promise<void> => {
  await expect(page.getByRole("button", { name: "Run" })).toBeEnabled();
  await page.getByRole("button", { name: "Run" }).click();
  await expect(
    page.getByRole("heading", {
      name: /succeeded|failed with a typed error|died with a defect|was interrupted|timed out|Worker crashed/,
    }),
  ).toBeVisible();
};

const assertChecks = async (page: Page, checks: ReadonlyArray<ExampleCheck>): Promise<void> => {
  const output = page.getByRole("region", { name: "Run output" });
  for (const check of checks) {
    if (check.kind === "outcome") {
      const headline = {
        success: "succeeded",
        fail: "failed with a typed error",
        die: "died with a defect",
        interrupt: "was interrupted",
      }[check.exit];
      await expect(output.getByRole("heading", { name: new RegExp(headline) })).toBeVisible();
      if (check.printed !== undefined) {
        await expect(page.getByRole("region", { name: "Printed output" })).toHaveText(
          check.printed.join("\n"),
        );
      }
    } else if (check.kind === "trace") {
      const timeline = await output.innerText();
      let previous = -1;
      for (const call of check.calls) {
        const position = timeline.indexOf(`${call.label}.${call.fn}(`, previous + 1);
        expect(position).toBeGreaterThan(previous);
        previous = position;
      }
    }
  }
};
