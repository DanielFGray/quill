import { defineExample, outcome, trace } from "../../playground/src/examples/define.ts";

export default defineExample({
  title: "Checked facts: one access rule",
  summary:
    "A user may read a file only if it is public or they own it. Proof values carry the check that ran, and the do step makes the fact known.",
  order: 30,
  checks: [
    outcome({
      exit: "success",
      printed: ["ana in.txt: 5", "ana notes.txt: 4", "bo notes.txt: denied"],
    }),
    trace([
      { label: "policy", fn: "isPublic" },
      { label: "file", fn: "readFile" },
      { label: "count", fn: "countChars" },
      { label: "out", fn: "printLine" },
      { label: "policy", fn: "isPublic" },
      { label: "policy", fn: "owns" },
      { label: "file", fn: "readFile" },
      { label: "count", fn: "countChars" },
      { label: "out", fn: "printLine" },
      { label: "policy", fn: "isPublic" },
      { label: "policy", fn: "owns" },
      { label: "out", fn: "printLine" },
    ]),
  ],
});
