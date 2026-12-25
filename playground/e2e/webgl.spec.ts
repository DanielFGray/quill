import { expect, test, type Frame, type Page } from "@playwright/test";
import { skipWithoutWebgl } from "./checks";

const openWebgl = async (page: Page): Promise<void> => {
  await skipWithoutWebgl(page);
  await page.goto("/");
  await page.getByRole("combobox", { name: "Load an example" }).selectOption("webgl");
  await expect(page.getByRole("button", { name: "Run" })).toBeEnabled();
  await page.getByRole("button", { name: "Run" }).click();
  await expect(page.getByRole("button", { name: "Stop" })).toBeEnabled();
};

const programFrame = async (page: Page): Promise<Frame> => {
  const handle = await page.locator('iframe[title="Program canvas"]').elementHandle();
  const frame = await handle?.contentFrame();
  if (frame == null) throw new Error("the program frame has no content frame");
  return frame;
};

// Resolves with the frame's own clock once the animation has delivered `frames`
// animation frames and `ms` of the frame's time has passed since it was first
// asked. Each count is a frame the page drew, so a slow machine waits longer
// instead of failing, and a stalled frame never resolves.
const drawn = (frame: Frame, frames: number, ms: number): Promise<number> =>
  frame.evaluate(
    ([wantedFrames, wantedMs]) =>
      new Promise<number>((resolve) => {
        const start = performance.now();
        let count = 0;
        const tick = (now: number): void => {
          count += 1;
          if (count >= wantedFrames && now - start >= wantedMs) resolve(now - start);
          else requestAnimationFrame(tick);
        };
        requestAnimationFrame(tick);
      }),
    [frames, ms] as const,
  );

test("WebGL animation stays running beyond the old five second limit", async ({ page }) => {
  await openWebgl(page);
  // The old limit was 5 s from the start of the run. Frames still arriving
  // after it, with the run unfinished, show the heartbeat keeps the run alive.
  await drawn(await programFrame(page), 2, 5200);
  await expect(page.getByText("Running…")).toBeVisible();
  await expect(page.getByRole("button", { name: "Stop" })).toBeEnabled();
  await page.getByRole("button", { name: "Stop" }).click();
  await expect(page.getByRole("heading", { name: /was interrupted/ })).toBeVisible();
});

test("Stop ends the WebGL animation", async ({ page }) => {
  await openWebgl(page);
  await drawn(await programFrame(page), 2, 0);
  await page.getByRole("button", { name: "Stop" }).click();
  await expect(page.getByRole("heading", { name: /was interrupted/ })).toBeVisible();
  await expect(page.locator('iframe[title="Program canvas"]')).toHaveCount(0);
});
