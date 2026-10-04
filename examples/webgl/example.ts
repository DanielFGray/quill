import { defineExample, probes } from "../../playground/src/examples/define.ts";

export default defineExample({
  title: "WebGL triangle",
  summary: "Upload a triangle and draw it repeatedly in a sandboxed WebGL frame.",
  order: 70,
  draws: true,
  checks: [
    probes([
      { name: "triangle", x: 192, y: 64, rgba: [21, 186, 52, 255], tolerance: 12 },
      { name: "background", x: 8, y: 8, rgba: [5, 8, 15, 255], tolerance: 2 },
    ]),
  ],
});
