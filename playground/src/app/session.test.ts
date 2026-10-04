import { Effect, Schema } from "effect";
import { describe, expect, it } from "vitest";
import { decodeSession, encodeSession, Session, type Session as SessionType } from "./session";

describe("session hash codec", () => {
  it("opens a session written before local modules were supported", () => {
    const decoded = Schema.decodeSync(Session)({
      files: [{ name: "main.quill", source: "main = succeed(1)" }],
      active: "main.quill",
      host: "",
    });
    expect(decoded.modules).toEqual([]);
    expect(decoded.draws).toBe(false);
  });

  it("round-trips several files, the active tab, and the host source", async () => {
    const session: SessionType = {
      files: [
        { name: "main.quill", source: 'import { f } from "./lib"\nmain = f("héllo 😀")\n' },
        { name: "lib.quill", source: "pub f = x -> x\n".repeat(200) },
      ],
      active: "lib.quill",
      host: "export default (io) => ({ out: { printLine(s) { io.print(s); return null } } })\n",
      modules: [{ name: "math.js", js: "export const add = (a, b) => a + b" }],
      draws: true,
    };
    const decoded = await Effect.runPromise(
      encodeSession(session).pipe(Effect.flatMap((hash) => decodeSession(`#${hash}`))),
    );
    expect(decoded).toEqual(session);
  });

  it("compresses repetitive source", async () => {
    const source = "pub f = x -> x\n".repeat(200);
    const hash = await Effect.runPromise(
      encodeSession({
        files: [{ name: "a", source }],
        active: "a",
        host: "",
        modules: [],
        draws: false,
      }),
    );
    expect(hash.length).toBeLessThan(source.length / 4);
  });

  it("rejects a hash that is not a session", async () => {
    const error = await Effect.runPromise(Effect.flip(decodeSession("not-a-session")));
    expect(error._tag).toBe("SessionError");
  });
});
