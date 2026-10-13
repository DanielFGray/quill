import { readFileSync, readdirSync } from "node:fs";
import { Option, Result } from "effect";
import { describe, expect, it } from "vitest";
import { resolveSpecifier, rewriteImports } from "./rewrite";

const runId = "abc";

const rewritten = (source: string, kind: "runtime" | "run" = "run"): string => {
  const out = rewriteImports(source, runId, kind, "main.js");
  if (Result.isFailure(out)) throw new Error(out.failure.message);
  return out.success;
};

describe("rewriteImports", () => {
  it("maps a relative sibling to the run's synthetic URL", () => {
    expect(rewritten(`import { area } from "./d-adt-match.js";\n`)).toBe(
      `import { area } from "https://quill.invalid/quill-run/abc/d-adt-match.js";\n`,
    );
  });
  it("maps a runtime sibling to the runtime's synthetic URL", () => {
    expect(rewritten(`import { refIdentity } from './ref.js';\n`, "runtime")).toBe(
      `import { refIdentity } from "https://quill.invalid/quill-runtime/ref.js";\n`,
    );
  });
  it("maps the absolute runtime specifiers the emitter writes", () => {
    expect(
      rewritten(
        `import { Run } from "/quill-runtime/index.js";\nimport { option } from "/quill-runtime/emitter.js";\n`,
      ),
    ).toBe(
      `import { Run } from "https://quill.invalid/quill-runtime/index.js";\nimport { option } from "https://quill.invalid/quill-runtime/emitter.js";\n`,
    );
  });
  it("rewrites both sides of a sibling cycle independently", () => {
    expect(rewritten(`import { b } from "./b.js";\nexport const a = b;\n`)).toContain(
      `"https://quill.invalid/quill-run/abc/b.js"`,
    );
    expect(rewritten(`import { a } from "./a.js";\nexport const b = a;\n`)).toContain(
      `"https://quill.invalid/quill-run/abc/a.js"`,
    );
  });
  it("rewrites export-from and dynamic import of a literal", () => {
    expect(rewritten(`export { area } from "./d-adt-match.js";\n`)).toBe(
      `export { area } from "https://quill.invalid/quill-run/abc/d-adt-match.js";\n`,
    );
    expect(rewritten(`export * from "./d-adt-match.js";\n`)).toBe(
      `export * from "https://quill.invalid/quill-run/abc/d-adt-match.js";\n`,
    );
    expect(rewritten(`const lib = await import("./lib.js");\n`)).toBe(
      `const lib = await import("https://quill.invalid/quill-run/abc/lib.js");\n`,
    );
  });
  it("leaves a bare specifier for the browser to fail as the Worker would", () => {
    const source = `import greet from "host-kit";\n`;
    expect(rewritten(source)).toBe(source);
  });
  it("keeps every line where it was, so stacks still map", () => {
    const source = `import { a } from "./a.js";\nimport {\n  b,\n  c,\n} from "./b.js";\nconst x = 1;\n`;
    const out = rewritten(source);
    expect(out.split("\n")).toHaveLength(source.split("\n").length);
    expect(out).toContain(`} from "https://quill.invalid/quill-run/abc/b.js";`);
  });
  it("fails a source no module system can load", () => {
    const out = rewriteImports(`import { a from "./a.js";`, runId, "run", "main.js");
    expect(Result.isFailure(out)).toBe(true);
    if (Result.isFailure(out)) expect(out.failure.reason).toBe("syntax");
  });
  it("rewrites the real runtime graph inside the runtime namespace", () => {
    const dir = new URL("../runtime/js/", import.meta.url);
    const shipped = readdirSync(dir).filter(
      (file) => file.endsWith(".js") && !file.endsWith(".test.js") && file !== "fixture.js",
    );
    expect(shipped.length).toBeGreaterThan(10);
    for (const name of shipped) {
      const source = readFileSync(new URL(name, dir), "utf8");
      const out = rewritten(source, "runtime");
      expect(out).not.toContain(`quill-run/${runId}/`);
      for (const match of out.matchAll(/from\s*(['"])(.*?)\1/g)) {
        expect(match[2]?.startsWith("https://quill.invalid/quill-runtime/")).toBe(true);
      }
    }
  });
});

describe("resolveSpecifier", () => {
  it("maps relative module paths within their namespace", () => {
    expect(resolveSpecifier(runId, "run", "main.js", "/quill-runtime/index.js")).toEqual(
      Option.some("https://quill.invalid/quill-runtime/index.js"),
    );
    expect(resolveSpecifier(runId, "run", "main.js", "./lib.js")).toEqual(
      Option.some("https://quill.invalid/quill-run/abc/lib.js"),
    );
    expect(resolveSpecifier(runId, "runtime", "index.js", "./ref.js")).toEqual(
      Option.some("https://quill.invalid/quill-runtime/ref.js"),
    );
    expect(Option.isNone(resolveSpecifier(runId, "run", "main.js", "../lib.js"))).toBe(true);
    expect(Option.isNone(resolveSpecifier(runId, "run", "main.js", "host-kit"))).toBe(true);
    expect(resolveSpecifier(runId, "run", "main.js", "./nested/lib.js")).toEqual(
      Option.some("https://quill.invalid/quill-run/abc/nested/lib.js"),
    );
    expect(resolveSpecifier(runId, "run", "nested/main.js", "../quill/prelude.js")).toEqual(
      Option.some("https://quill.invalid/quill-run/abc/quill/prelude.js"),
    );
  });
});
