import { defineExample, outcome } from "../../../src/examples/define.ts";

export default defineExample({
  title: "Local JavaScript module",
  summary: "An emitted module imports a local file served beside it.",
  order: 0,
  checks: [outcome({ exit: "success", printed: ["served from the local module"] })],
});
