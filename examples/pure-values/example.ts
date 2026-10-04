import { defineExample, outcome, trace } from "../../playground/src/examples/define.ts";

export default defineExample({
  title: "Pure values and calls",
  summary: "Build reusable functions with partial application and print a guest list.",
  order: 10,
  checks: [
    outcome({
      exit: "success",
      printed: ["Welcome, Ada!", "Welcome, Grace!", "Goodbye, Ada!", "party size: 3"],
    }),
    trace([
      { label: "out", fn: "printLine" },
      { label: "out", fn: "printLine" },
      { label: "out", fn: "printLine" },
      { label: "out", fn: "printLine" },
    ]),
  ],
});
