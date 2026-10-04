import { defineExample, outcome, trace } from "../../playground/src/examples/define.ts";

export default defineExample({
  title: "A badge printer",
  summary: "Sequence host capabilities in a do block to print a guest badge.",
  order: 20,
  checks: [
    outcome({ exit: "success", printed: ["Ada has 3 chars"] }),
    trace([
      { label: "io", fn: "getName" },
      { label: "count", fn: "countChars" },
      { label: "render", fn: "describe" },
      { label: "out", fn: "printLine" },
    ]),
  ],
  test: async ({ page }) => {
    const timeline = await page.getByRole("region", { name: "Run output" }).innerText();
    if (!timeline.includes("render.describe(")) throw new Error("the badge render call is missing");
  },
});
