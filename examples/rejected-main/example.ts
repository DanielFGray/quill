import { defineExample, rejected } from "../../playground/src/examples/define.ts";

export default defineExample({
  title: "Handle errors at main",
  summary: "The checker rejects a main effect that leaves typed errors unhandled.",
  order: 50,
  checks: [rejected({ code: "S4" })],
});
