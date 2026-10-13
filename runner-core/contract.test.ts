// A result for a compiler that crashed. No test can make the real compiler panic, so this is
// the JSON Go produces for one, dumped from internal/inspect; internal/inspect/recover_test.go
// pins the same shape there, so a change to either side of the contract that the other does
// not follow fails a test.
import { Effect, Schema } from "effect";
import { describe, expect, it } from "vitest";
import { Response } from "./contract";

const crashMessage =
  "the compiler crashed: the emitter fell over\n\ngoroutine 1 [running]:\n" +
  "inspect.compile()\n\tquill/internal/inspect/inspect.go:103 +0x1e2\n";

const crashed = {
  files: [
    { name: "lib.quill", module: "", bindings: [] },
    { name: "app.quill", module: "", bindings: [] },
  ],
  diagnostics: [
    {
      phase: "internal",
      file: "",
      span: { start: { line: 0, col: 0, offset: 0 }, end: { line: 0, col: 0, offset: 0 } },
      message: crashMessage,
      text: `:0:0: ${crashMessage}`,
    },
  ],
};

const decode = Schema.decodeUnknownEffect(Schema.fromJsonString(Response));

describe("contract", () => {
  it("decodes a result whose diagnostic is a recovered compiler crash", async () => {
    const response = await Effect.runPromise(decode(JSON.stringify(crashed)));

    if ("error" in response) {
      throw new Error(`decoded a Failure, not a Result: ${response.error}`);
    }
    const [crash] = response.diagnostics;
    expect(response.diagnostics).toHaveLength(1);
    expect(crash?.phase).toBe("internal");
    expect(crash?.file).toBe("");
    expect(crash?.span.start).toEqual({ line: 0, col: 0, offset: 0 });
    expect(crash?.message).toContain("the compiler crashed:");
    expect(crash?.text).toBe(`:0:0: ${crashMessage}`);
    expect(response.files.map((f) => f.name)).toEqual(["lib.quill", "app.quill"]);
    for (const file of response.files) {
      expect(file.bindings).toEqual([]);
      expect(file.checked).toBeUndefined();
      expect(file.emitted).toBeUndefined();
    }
  });
});
