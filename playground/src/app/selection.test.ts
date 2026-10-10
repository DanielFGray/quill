import { describe, expect, it } from "vitest";
import { createSelections } from "./selection";

// deferred is a promise that its caller settles, so a test decides the order loads finish in.
function deferred<T>() {
  let resolve!: (value: T) => void;
  const promise = new Promise<T>((done) => {
    resolve = done;
  });
  return { promise, resolve };
}

type Loaded = { workspace: string; readme: string };

describe("createSelections", () => {
  it("writes the later selection when its load finishes first", async () => {
    const writes: Loaded[] = [];
    const select = createSelections<Loaded>((loaded) => writes.push(loaded));
    const first = deferred<Loaded>();
    const second = deferred<Loaded>();
    select(() => first.promise);
    select(() => second.promise);

    second.resolve({ workspace: "second", readme: "second readme" });
    await Promise.resolve();
    first.resolve({ workspace: "first", readme: "first readme" });
    await new Promise((done) => setTimeout(done, 0));

    expect(writes).toEqual([{ workspace: "second", readme: "second readme" }]);
  });

  it("writes an earlier selection that finishes before a later one starts", async () => {
    const writes: Loaded[] = [];
    const select = createSelections<Loaded>((loaded) => writes.push(loaded));
    const first = deferred<Loaded>();
    const second = deferred<Loaded>();
    select(() => first.promise);
    first.resolve({ workspace: "first", readme: "first readme" });
    await new Promise((done) => setTimeout(done, 0));

    select(() => second.promise);
    second.resolve({ workspace: "second", readme: "second readme" });
    await new Promise((done) => setTimeout(done, 0));

    expect(writes.map((loaded) => loaded.workspace)).toEqual(["first", "second"]);
  });
});
