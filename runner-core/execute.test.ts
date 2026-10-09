import { describe, expect, it } from "vitest";
import { parseStackSite } from "./execute";

describe("parseStackSite", () => {
  it("maps Chromium and Firefox frames to a published module position", () => {
    const entry = "https://quill.test/quill-run/abc/main.js";
    expect(
      parseStackSite("Error\n    at Fail (https://quill.test/quill-run/abc/main.js:12:7)", entry),
    ).toEqual({ module: "main.js", line: 11, column: 6 });
    expect(parseStackSite("Fail@https://quill.test/quill-run/abc/main.js:12:7", entry)).toEqual({
      module: "main.js",
      line: 11,
      column: 6,
    });
  });
});
