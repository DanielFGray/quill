import { defineExample, outcome, trace } from "../../playground/src/examples/define.ts";

export default defineExample({
  title: "Shape reports",
  summary: "Match every shape constructor and print its area.",
  order: 40,
  checks: [
    outcome({
      exit: "success",
      printed: ["circle area=3.141592653589793", "square area=4", "rect area=6"],
    }),
    trace([
      { label: "out", fn: "printLine" },
      { label: "out", fn: "printLine" },
      { label: "out", fn: "printLine" },
    ]),
  ],
});
