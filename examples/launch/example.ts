import { defineExample, outcome, trace } from "../../playground/src/examples/define.ts";

const countdown = [10, 9, 8, 7, 6, 5, 4, 3, 2, 1, 0].map((t) => `T-${t}`);

export default defineExample({
  title: "Launch control",
  summary:
    "Refined types the checker proves, a launch rule the engine demands, and sensors read at once.",
  order: 35,
  checks: [
    outcome({
      exit: "success",
      printed: ["tanks 97% and 94%", ...countdown, "ignition on 39A", "liftoff"],
    }),
    trace([
      { label: "sensors", fn: "fuel" },
      { label: "sensors", fn: "oxidiser" },
      { label: "out", fn: "printLine" },
      { label: "range", fn: "clear" },
      { label: "weather", fn: "calm" },
      ...countdown.map(() => ({ label: "out", fn: "printLine" })),
      { label: "engine", fn: "ignite" },
      { label: "out", fn: "printLine" },
    ]),
  ],
});
