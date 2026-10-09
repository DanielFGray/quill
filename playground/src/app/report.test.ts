import { describe, expect, it } from "vitest";
import type { Call, Display, TimelineEvent } from "@quill/runner-core/protocol";
import { callText, faultText, preview } from "@quill/runner-core/timeline-text";
import { callLog, children, endingView } from "./report";

const text = (value: string): Display => ({ _tag: "string", value });
const ok = (fn: string, arg: string): Call => ({
  label: "out",
  fn,
  args: [text(arg)],
  result: { _tag: "unit" },
});

describe("callLog", () => {
  it("keeps calls and faults in the order of the one event log", () => {
    const threw: Call = { label: "out", fn: "printLine", args: [text("b")], thrown: "Error: boom" };
    const fault = {
      _tag: "HostThrew",
      label: "out",
      fn: "printLine",
      message: "Error: boom",
    } as const;
    const missing = { _tag: "MissingCapability", label: "out" } as const;
    const events: ReadonlyArray<TimelineEvent> = [
      { _tag: "Call", call: ok("printLine", "a") },
      { _tag: "Fault", fault: missing },
      { _tag: "Call", call: threw },
      { _tag: "Fault", fault },
      { _tag: "Print", text: "ignored by call log" },
    ];
    expect(callLog(events).map((entry) => entry.kind)).toEqual(["call", "fault", "call", "fault"]);
  });
});

describe("faultText", () => {
  it("names the label, the function, and the message", () => {
    expect(faultText({ _tag: "MissingCapability", label: "out" })).toContain('"out"');
    expect(faultText({ _tag: "MissingCapability", label: "out", fn: "printLine" })).toContain(
      '"printLine"',
    );
    expect(faultText({ _tag: "HostThrew", label: "out", fn: "printLine", message: "boom" })).toBe(
      "out.printLine threw: boom",
    );
  });
});

describe("endingView", () => {
  it("keeps the three failure channels apart", () => {
    const error = { _tag: "tagged", tag: "Stop", fields: [] } as const;
    expect(endingView({ kind: "failure", channel: "fail", error })).toMatchObject({
      tone: "error",
      channel: "fail",
      value: error,
    });
    expect(endingView({ kind: "failure", channel: "die", defect: text("x") }).channel).toBe("die");
    expect(
      endingView({ kind: "failure", channel: "interrupt", interruptedBy: text("x") }).channel,
    ).toBe("interrupt");
  });

  it("says a cut-off run was cut off, with no value", () => {
    expect(endingView({ kind: "timeout", ms: 5000 })).toMatchObject({
      tone: "cut",
      headline: "timed out after 5000 ms",
    });
    expect(endingView({ kind: "crashed", message: "oom" })).toMatchObject({
      tone: "cut",
      detail: "oom",
    });
    expect(endingView({ kind: "success", value: text("v") }).tone).toBe("ok");
  });
});

describe("preview and children", () => {
  const stop: Display = {
    _tag: "tagged",
    tag: "Stop",
    fields: [{ name: "message", value: text("middle step") }],
  };

  it("shows a constructed value on one line", () => {
    expect(preview(stop)).toBe('Stop { message: "middle step" }');
    expect(callText(ok("printLine", "hi"))).toBe('out.printLine("hi")');
  });

  it("cuts a long value short", () => {
    expect(preview(text("x".repeat(100)), 20)).toHaveLength(20);
  });

  it("lists a tagged value's fields and a list's items as children", () => {
    expect(children(stop)).toEqual([{ label: "message", value: text("middle step") }]);
    expect(children({ _tag: "list", items: [text("a")] })).toEqual([
      { label: "0", value: text("a") },
    ]);
    expect(children(text("leaf"))).toEqual([]);
  });
});
