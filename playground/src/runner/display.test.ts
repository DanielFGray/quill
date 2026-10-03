import { pathToFileURL } from "node:url";
import { describe, expect, it } from "vitest";
import { displayValue } from "./display";

// The real runtime, so the Ref identity table and the Map layout are the shipped ones.
const runtimeUrl = pathToFileURL(
  new URL("../../../runtime/js/index.js", import.meta.url).pathname,
).href;
const runtime = await import(/* @vite-ignore */ runtimeUrl);
const refModule = await import(/* @vite-ignore */ new URL("./ref.js", runtimeUrl).href);

const show = (value: unknown) => displayValue(value, refModule.refIdentity);
const text = (value: string) => ({ _tag: "string", value });

describe("displayValue", () => {
  it("shows scalars and unit", () => {
    expect(show(null)).toEqual({ _tag: "unit" });
    expect(show("a")).toEqual(text("a"));
    expect(show(1.5)).toEqual({ _tag: "number", value: 1.5 });
    expect(show(true)).toEqual({ _tag: "bool", value: true });
  });

  it("shows a flat constructed value with its tag and fields", () => {
    const value = { _tag: "Stop", message: "x" };
    expect(show(value)).toEqual({
      _tag: "tagged",
      tag: "Stop",
      fields: [{ name: "message", value: text("x") }],
    });
  });

  it("shows a constructor of an all-nullary type as the string it is", () => {
    expect(show("Red")).toEqual(text("Red"));
  });

  it("shows a plain object as a record and an array as a list", () => {
    expect(show({ a: [1] })).toEqual({
      _tag: "record",
      fields: [{ name: "a", value: { _tag: "list", items: [{ _tag: "number", value: 1 }] } }],
    });
  });

  it("shows a function as opaque", () => {
    expect(show(function named() {})).toEqual({ _tag: "function", name: "named" });
  });

  it("shows a Ref with its identity and contents, and breaks a cycle through a Ref", () => {
    const ref = runtime.RefNew(1);
    expect(show(ref)).toMatchObject({ _tag: "ref", value: { _tag: "number", value: 1 } });
    runtime.RefSet(ref, { again: ref });
    expect(show(ref)).toMatchObject({
      _tag: "ref",
      value: { _tag: "record", fields: [{ name: "again", value: { _tag: "opaque" } }] },
    });
  });

  it("shows a Map with its keys read back from the stored tokens", () => {
    const map = runtime.MapNew();
    runtime.MapSet(map, "k", 1);
    runtime.MapSet(map, { x: 1, y: [true] }, 2);
    expect(show(map)).toEqual({
      _tag: "map",
      entries: [
        { key: text("k"), value: { _tag: "number", value: 1 } },
        {
          key: {
            _tag: "record",
            fields: [
              { name: "x", value: { _tag: "number", value: 1 } },
              { name: "y", value: { _tag: "list", items: [{ _tag: "bool", value: true }] } },
            ],
          },
          value: { _tag: "number", value: 2 },
        },
      ],
    });
  });
});
