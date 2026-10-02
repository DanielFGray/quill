import { describe, expect, it } from "vitest";
import type { Call, Display } from "../runner/protocol";
import { callLog, callText, children, endingView, faultText, preview } from "./report";

const text = (value: string): Display => ({ _tag: "string", value });
const ok = (fn: string, arg: string): Call => ({
  label: "out",
  fn,
  args: [text(arg)],
  result: { _tag: "unit" },
});

describe("callLog", () => {
  it("draws a fault about a call that threw after that call", () => {
    const threw: Call = { label: "out", fn: "printLine", args: [text("b")], thrown: "Error: boom" };
    const fault = {
      _tag: "HostThrew",
      label: "out",
      fn: "printLine",
      message: "Error: boom",
    } as const;
    const log = callLog({ calls: [ok("printLine", "a"), threw], faults: [{ at: 1, fault }] });
    expect(log.map((e) => e.kind)).toEqual(["call", "call", "fault"]);
  });

  it("draws a missing capability before the call at its position, or at the end", () => {
    const missing = { _tag: "MissingCapability", label: "net" } as const;
    const log = callLog({
      calls: [ok("a", "1"), ok("b", "2")],
      faults: [
        { at: 1, fault: missing },
        { at: 2, fault: missing },
      ],
    });
    expect(log.map((e) => e.kind)).toEqual(["call", "fault", "call", "fault"]);
  });

  it("is only the fault when no call completed", () => {
    const missing = { _tag: "MissingCapability", label: "out" } as const;
    expect(callLog({ calls: [], faults: [{ at: 0, fault: missing }] })).toEqual([
      { kind: "fault", fault: missing },
    ]);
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
