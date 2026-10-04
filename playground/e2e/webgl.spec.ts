import { expect, test, type Page } from "@playwright/test";

const openWebgl = async (page: Page): Promise<void> => {
  await page.goto("/");
  await page.getByRole("combobox", { name: "Load an example" }).selectOption("webgl");
  await expect(page.getByRole("button", { name: "Run" })).toBeEnabled();
  await page.getByRole("button", { name: "Run" }).click();
  await expect(page.getByRole("button", { name: "Stop" })).toBeEnabled();
};

test("WebGL animation stays running beyond the old five second limit", async ({ page }) => {
  await openWebgl(page);
  await page.waitForTimeout(5200);
  await expect(page.getByText("Running…")).toBeVisible();
  await expect(page.getByRole("button", { name: "Stop" })).toBeEnabled();
  await page.getByRole("button", { name: "Stop" }).click();
  await expect(page.getByRole("heading", { name: /was interrupted/ })).toBeVisible();
});

test("Stop ends the WebGL animation", async ({ page }) => {
  await openWebgl(page);
  await page.getByRole("button", { name: "Stop" }).click();
  await expect(page.getByRole("heading", { name: /was interrupted/ })).toBeVisible();
  await expect(page.locator('iframe[title="Program canvas"]')).toHaveCount(0);
});
