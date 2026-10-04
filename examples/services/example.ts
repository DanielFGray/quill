import { defineExample, outcome, trace } from "../../playground/src/examples/define.ts";

export default defineExample({
  title: "Services and capability rows",
  summary: "Declare host services and let Quill infer the capabilities a program uses.",
  order: 30,
  checks: [
    outcome({ exit: "success", printed: ["in.txt: 5", "notes.txt: 4", "total: 13"] }),
    trace([
      { label: "file", fn: "readFile" },
      { label: "count", fn: "countChars" },
      { label: "file", fn: "readFile" },
      { label: "count", fn: "countChars" },
      { label: "file", fn: "readFile" },
      { label: "count", fn: "countChars" },
      { label: "out", fn: "printLine" },
      { label: "out", fn: "printLine" },
      { label: "out", fn: "printLine" },
    ]),
  ],
});
