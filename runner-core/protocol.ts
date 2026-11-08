import { Schema } from "effect";

export type Display =
  | { readonly _tag: "unit" }
  | { readonly _tag: "string"; readonly value: string }
  | { readonly _tag: "number"; readonly value: number }
  | { readonly _tag: "bool"; readonly value: boolean }
  | { readonly _tag: "bytes"; readonly value: ReadonlyArray<number> }
  | { readonly _tag: "tagged"; readonly tag: string; readonly fields: ReadonlyArray<DisplayField> }
  | { readonly _tag: "record"; readonly fields: ReadonlyArray<DisplayField> }
  | { readonly _tag: "list"; readonly items: ReadonlyArray<Display> }
  | { readonly _tag: "map"; readonly entries: ReadonlyArray<DisplayEntry> }
  | { readonly _tag: "ref"; readonly id: number; readonly value: Display }
  | { readonly _tag: "function"; readonly name: string }
  | { readonly _tag: "opaque"; readonly description: string };

export interface DisplayField {
  readonly name: string;
  readonly value: Display;
}

export interface DisplayEntry {
  readonly key: Display;
  readonly value: Display;
}

const display = Schema.suspend((): Schema.Codec<Display> => Display);
const DisplayField: Schema.Codec<DisplayField> = Schema.Struct({
  name: Schema.String,
  value: display,
});
const DisplayEntry: Schema.Codec<DisplayEntry> = Schema.Struct({ key: display, value: display });

export const Display: Schema.Codec<Display> = Schema.Union([
  Schema.TaggedStruct("unit", {}),
  Schema.TaggedStruct("string", { value: Schema.String }),
  // Quill numbers may be NaN or infinite.
  // @effect-diagnostics-next-line schemaNumber:off
  Schema.TaggedStruct("number", { value: Schema.Number }),
  Schema.TaggedStruct("bool", { value: Schema.Boolean }),
  Schema.TaggedStruct("bytes", { value: Schema.Array(Schema.Finite) }),
  Schema.TaggedStruct("tagged", { tag: Schema.String, fields: Schema.Array(DisplayField) }),
  Schema.TaggedStruct("record", { fields: Schema.Array(DisplayField) }),
  Schema.TaggedStruct("list", { items: Schema.Array(display) }),
  Schema.TaggedStruct("map", { entries: Schema.Array(DisplayEntry) }),
  Schema.TaggedStruct("ref", { id: Schema.Finite, value: display }),
  Schema.TaggedStruct("function", { name: Schema.String }),
  Schema.TaggedStruct("opaque", { description: Schema.String }),
]);

export const Call = Schema.Union([
  Schema.Struct({
    label: Schema.String,
    fn: Schema.String,
    args: Schema.Array(Display),
    result: Display,
  }),
  Schema.Struct({
    label: Schema.String,
    fn: Schema.String,
    args: Schema.Array(Display),
    thrown: Schema.String,
  }),
]);
export type Call = typeof Call.Type;

export const HostFault = Schema.Union([
  Schema.TaggedStruct("MissingCapability", {
    label: Schema.String,
    fn: Schema.optionalKey(Schema.String),
  }),
  Schema.TaggedStruct("HostThrew", {
    label: Schema.String,
    fn: Schema.String,
    message: Schema.String,
  }),
]);
export type HostFault = typeof HostFault.Type;

export const Site = Schema.Struct({
  module: Schema.String,
  line: Schema.Finite,
  column: Schema.Finite,
});
export type Site = typeof Site.Type;

export const TraceEvent = Schema.Union([
  Schema.TaggedStruct("raised", {
    defect: Schema.Boolean,
    value: Display,
    site: Schema.optionalKey(Site),
  }),
  Schema.TaggedStruct("caught", { tag: Schema.String, site: Schema.optionalKey(Site) }),
  Schema.TaggedStruct("passed", {
    tag: Schema.String,
    handles: Schema.Array(Schema.String),
    site: Schema.optionalKey(Site),
  }),
  Schema.TaggedStruct("lookup", { label: Schema.String, site: Schema.optionalKey(Site) }),
]);
export type TraceEvent = typeof TraceEvent.Type;

export const TimelineEvent = Schema.Union([
  Schema.TaggedStruct("Call", { call: Call }),
  Schema.TaggedStruct("Print", { text: Schema.String }),
  Schema.TaggedStruct("Fault", { fault: HostFault }),
  TraceEvent,
]);
export type TimelineEvent = typeof TimelineEvent.Type;

export const RunExit = Schema.Union([
  Schema.Struct({ kind: Schema.Literal("success"), value: Display }),
  Schema.Struct({
    kind: Schema.Literal("failure"),
    channel: Schema.Literal("fail"),
    error: Display,
  }),
  Schema.Struct({
    kind: Schema.Literal("failure"),
    channel: Schema.Literal("die"),
    defect: Display,
  }),
  Schema.Struct({
    kind: Schema.Literal("failure"),
    channel: Schema.Literal("interrupt"),
    interruptedBy: Display,
  }),
]);
export type RunExit = typeof RunExit.Type;
