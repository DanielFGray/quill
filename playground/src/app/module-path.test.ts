import { describe, expect, it } from "vitest";
import { moduleStem } from "./module-path";

describe("moduleStem", () => {
  it("removes the Quill source extensions", () => {
    expect(moduleStem("lib.quill")).toBe("lib");
    expect(moduleStem("lib.quill.md")).toBe("lib");
  });

  it("keeps names without a Quill source extension", () => {
    expect(moduleStem("lib")).toBe("lib");
  });
});
