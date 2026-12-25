import { expect, test } from "@playwright/test";

// Switching examples retires everything the previous program left on screen: its run
// report, its README, its host.js, and its compiler panels. A rejected example must not
// sit beside the previous example's success, and a clean example after a rejected one
// must show its emitted JavaScript instead of the rejected one's empty pane (or a
// "Stale read from <Show>" compiler failure).
test("switching examples leaves no stale output, readme, host, or emitted JS", async ({ page }) => {
  const consoleErrors: Array<string> = [];
  page.on("console", (message) => {
    if (message.type() === "error") consoleErrors.push(message.text());
  });
  page.on("pageerror", (error) => consoleErrors.push(error.message));

  await page.addInitScript(() => {
    localStorage.setItem(
      "quill.sections",
      JSON.stringify({ output: true, bindings: true, js: true, ast: true }),
    );
  });
  await page.goto("/");
  const select = page.getByRole("combobox", { name: "Load an example" });
  const output = page.getByRole("region", { name: "Run output" });
  const run = page.getByRole("button", { name: "Run" });

  // Launch control opens first; run it so there is a report to retire.
  await expect(run).toBeEnabled();
  await run.click();
  await expect(page.getByRole("region", { name: "Printed output" })).toContainText("liftoff");
  await expect(page.locator("#section-js .section-body")).toContainText("main.js");

  // A rejected example: no trace of the launch report, readme, or host, and no emitted JS.
  await select.selectOption("rejected-main");
  await expect(output).toContainText("Press Run to run a binding");
  await expect(output).not.toContainText("liftoff");
  await expect(page.getByRole("region", { name: "Example readme" })).toHaveCount(0);
  await expect(page.getByRole("list", { name: "Compile diagnostics" })).toBeVisible();
  await expect(page.locator("#section-js .section-body")).toContainText("No JavaScript yet");
  await expect(page.locator(".host")).not.toContainText("sensors");

  // Back to a clean example: its emitted JS and host return, with no compiler failure and
  // no resurrected report.
  await select.selectOption("launch");
  await expect(page.locator("#section-js .section-body")).toContainText("main.js");
  await expect(page.locator("#section-js .section-body")).not.toContainText("No JavaScript yet");
  await expect(page.getByText("The compiler failed")).toHaveCount(0);
  await expect(output).toContainText("Press Run to run a binding");
  await expect(page.locator(".host")).toContainText("sensors");

  // Another clean example runs against its own host, not launch control's.
  await select.selectOption("do-block");
  await expect(output).toContainText("Press Run to run a binding");
  await expect(page.locator(".host")).toContainText("getName");
  await expect(run).toBeEnabled();
  await run.click();
  await expect(page.getByRole("region", { name: "Printed output" })).toContainText(
    "Ada has 3 chars",
  );

  expect(consoleErrors).toEqual([]);
});
