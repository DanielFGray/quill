import { describe, expect, it } from "vitest";
import { loadSections, saveSections, sectionDefaults } from "./sections";

const throwing = () => {
  throw new Error("storage blocked");
};

describe("section open state", () => {
  it("falls back to the defaults when storage throws", () => {
    expect(loadSections(throwing)).toEqual(sectionDefaults);
    expect(() => saveSections(throwing, sectionDefaults)).not.toThrow();
  });

  it("falls back to the defaults for malformed or foreign content", () => {
    for (const raw of ["{not json", "42", "null", '{"js":"yes"}']) {
      expect(loadSections(() => ({ getItem: () => raw }))).toEqual(sectionDefaults);
    }
  });

  it("round-trips what was saved", () => {
    const store = new Map<string, string>();
    const storage = {
      getItem: (k: string) => store.get(k) ?? null,
      setItem: (k: string, v: string) => void store.set(k, v),
    };
    saveSections(() => storage, {
      ...sectionDefaults,
      js: true,
      output: false,
    });
    expect(loadSections(() => storage)).toEqual({
      ...sectionDefaults,
      js: true,
      output: false,
    });
  });
});
