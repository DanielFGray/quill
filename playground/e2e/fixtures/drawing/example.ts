import { defineExample, outcome, probes, trace } from "../../../src/examples/define.ts";

export default defineExample({
  title: "Drawing fixture",
  summary: "Two black 2D rects on the frame canvas; probes read the pixels.",
  order: 0,
  draws: true,
  checks: [
    outcome({ exit: "success", printed: ["drew two rects"] }),
    trace([{ label: "out", fn: "printLine" }]),
    probes([
      { name: "inside first rect", x: 20, y: 20, rgba: [0, 0, 0, 255], tolerance: 0 },
      { name: "inside second rect", x: 80, y: 30, rgba: [0, 0, 0, 255], tolerance: 0 },
      { name: "background", x: 200, y: 100, rgba: [255, 255, 255, 255], tolerance: 0 },
    ]),
  ],
});
