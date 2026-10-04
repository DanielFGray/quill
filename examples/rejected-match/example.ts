import { defineExample, rejected } from "../../playground/src/examples/define.ts";

export default defineExample({
  title: "Exhaustive matches",
  summary: "The checker rejects a match that omits a shape constructor.",
  order: 60,
  checks: [rejected({ code: "non-exhaustive match" })],
});
