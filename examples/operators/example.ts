import { defineExample, outcome, trace } from "../../playground/src/examples/define.ts";

export default defineExample({
  title: "Geometry and operators",
  summary: "Use arithmetic, comparisons, negation, and string concatenation in one report.",
  order: 80,
  checks: [
    outcome({
      exit: "success",
      printed: [
        "sum=3 diff=-1",
        "area=12.566370614359172 ratio=1.5707963267948966",
        "neg=-5 offset=1",
        "checks: yes yes yes yes yes yes",
        "quill\nlang",
        "positive",
      ],
    }),
    trace([
      { label: "out", fn: "printLine" },
      { label: "out", fn: "printLine" },
      { label: "out", fn: "printLine" },
      { label: "out", fn: "printLine" },
      { label: "out", fn: "printLine" },
      { label: "out", fn: "printLine" },
    ]),
  ],
});
