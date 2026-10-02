import { Effect } from "effect";
import { describe, expect, it } from "vitest";
import { decodeSession, encodeSession, type Session } from "./session";

describe("session hash codec", () => {
  it("round-trips several files and the active tab", async () => {
    const session: Session = {
      files: [
        { name: "main.quill", source: 'import { f } from "./lib"\nmain = f("héllo 😀")\n' },
        { name: "lib.quill", source: "pub f = x -> x\n".repeat(200) },
      ],
      active: "lib.quill",
    };
    const decoded = await Effect.runPromise(
      encodeSession(session).pipe(Effect.flatMap((hash) => decodeSession(`#${hash}`))),
    );
    expect(decoded).toEqual(session);
  });

  it("compresses repetitive source", async () => {
    const source = "pub f = x -> x\n".repeat(200);
    const hash = await Effect.runPromise(
      encodeSession({ files: [{ name: "a", source }], active: "a" }),
    );
    expect(hash.length).toBeLessThan(source.length / 4);
  });

  it("rejects a hash that is not a session", async () => {
    const error = await Effect.runPromise(Effect.flip(decodeSession("not-a-session")));
    expect(error._tag).toBe("SessionError");
  });
});
