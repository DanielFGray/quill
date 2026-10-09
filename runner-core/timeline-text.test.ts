import { describe, expect, it } from "vitest";
import { exitText } from "./timeline-text";

describe("exitText", () => {
  it("names the value on success and each failure channel", () => {
    expect(exitText({ kind: "success", value: { _tag: "number", value: 3 } })).toBe("result: 3");
    expect(
      exitText({ kind: "failure", channel: "fail", error: { _tag: "string", value: "gone" } }),
    ).toBe('failure: "gone"');
    expect(exitText({ kind: "failure", channel: "die", defect: { _tag: "unit" } })).toBe(
      "defect: ()",
    );
    expect(
      exitText({
        kind: "failure",
        channel: "interrupt",
        interruptedBy: { _tag: "bool", value: true },
      }),
    ).toBe("interrupted by: true");
  });
});
