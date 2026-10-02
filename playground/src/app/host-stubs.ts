// The host source: the JavaScript module that supplies the capabilities a program asks for.
//
//   export default (io) => ({ <label>: { <fn>(...args) { ... } } })
//
// It is generated from an R row and then belongs to the user. Two operations work on it
// without running it: `staticGaps` says which labels and functions of a row it lacks, and
// `mergeStubs` adds those, and only those. Both read the text with a real JavaScript parser
// (acorn) and edit it by position, so what the user wrote stays byte for byte as it was.
// A source whose default export is not a function returning an object literal cannot be
// read this way; both operations then say so instead of guessing.
import {
  parse,
  type ArrowFunctionExpression,
  type FunctionDeclaration,
  type FunctionExpression,
  type ObjectExpression,
  type Property,
} from "acorn";
import { Option, Predicate, Result, Schema } from "effect";
import type { Capability, CapabilityRow, Field } from "../compiler/contract";

export class HostError extends Schema.TaggedError<HostError>()("HostError", {
  reason: Schema.Literals(["syntax", "shape"]),
  message: Schema.String,
}) {}

/** A label of the row, or one function of it, that the host source does not supply. */
export interface Gap {
  readonly label: string;
  /** Absent when the whole label is missing. */
  readonly fn?: string;
}

/** What `mergeStubs` starts from when there is no host source yet. */
export const emptyHost = "export default (io) => ({});\n";

// A blank source is a host that supplies nothing, so it has the gaps of an empty module.
const orEmptyHost = (source: string): string => (source.trim() === "" ? emptyHost : source);

/** What the host source lacks of `row`. Fails when the source cannot be read. */
export const staticGaps = (
  source: string,
  row: CapabilityRow,
): Result.Result<ReadonlyArray<Gap>, HostError> =>
  Result.map(readHost(orEmptyHost(source)), (host) => {
    const { labels, functions } = plan(host, row);
    return [
      ...labels.map((capability): Gap => ({ label: capability.label })),
      ...functions.flatMap(({ label, fields }) =>
        fields.map((field): Gap => ({ label, fn: field.name })),
      ),
    ];
  });

/**
 * Adds the stubs `row` needs and `source` lacks, and nothing else. An empty source becomes a
 * fresh host module. Fails when the source cannot be read, and then changes nothing.
 */
export const mergeStubs = (
  source: string,
  row: CapabilityRow,
): Result.Result<string, HostError> => {
  const text = orEmptyHost(source);
  return Result.map(readHost(text), (host) => {
    const { labels, functions } = plan(host, row);
    const edits = [
      ...(labels.length === 0
        ? []
        : [
            insertion(
              text,
              host.object,
              labels.map((capability) => labelStub(capability)),
            ),
          ]),
      ...functions.map(({ object, label, fields }) =>
        insertion(
          text,
          object,
          fields.map((field) => fieldStub(label, field)),
        ),
      ),
    ];
    // Last position first, so an insertion does not move the ones before it.
    return edits
      .toSorted((a, b) => b.at - a.at)
      .reduce((out, edit) => out.slice(0, edit.at) + edit.text + out.slice(edit.at), text);
  });
};

// ---- reading

// What the parser found. `object` is the object literal the default export returns.
interface Host {
  readonly object: ObjectExpression;
  /** False when the object has a spread or a computed key: it may hold labels this reader cannot see. */
  readonly closed: boolean;
  readonly labels: ReadonlyMap<string, HostLabel>;
}

interface HostLabel {
  /** The label's own object literal, when its value is one. */
  readonly object: Option.Option<ObjectExpression>;
  readonly functions: ReadonlySet<string>;
  /** False when the value is not an object literal, or has a spread or a computed key: its functions are unknown. */
  readonly closed: boolean;
}

const readHost = (source: string): Result.Result<Host, HostError> =>
  Result.flatMap(
    Result.try({
      try: () => parse(source, { ecmaVersion: "latest", sourceType: "module" }),
      catch: (cause) =>
        new HostError({
          reason: "syntax",
          message: cause instanceof Error ? cause.message : String(cause),
        }),
    }),
    (program) =>
      Option.match(
        Option.flatMap(
          Option.fromNullishOr(
            program.body.find((statement) => statement.type === "ExportDefaultDeclaration"),
          ),
          (statement) =>
            statement.type === "ExportDefaultDeclaration"
              ? returnedObject(statement.declaration)
              : Option.none(),
        ),
        {
          onNone: () =>
            Result.fail(
              new HostError({
                reason: "shape",
                message: "the default export is not a function that returns an object literal",
              }),
            ),
          onSome: (object) => Result.succeed(hostOf(object)),
        },
      ),
  );

type Callable = ArrowFunctionExpression | FunctionExpression | FunctionDeclaration;

// The object literal a default-exported function returns: an arrow's expression body, or the
// last top-level `return` of a block body.
const returnedObject = (declaration: {
  readonly type: string;
}): Option.Option<ObjectExpression> => {
  if (!isCallable(declaration)) return Option.none();
  const body = declaration.body;
  if (body.type === "ObjectExpression") return Option.some(body);
  if (body.type !== "BlockStatement") return Option.none();
  const returns = body.body.flatMap((statement) =>
    statement.type === "ReturnStatement" && statement.argument?.type === "ObjectExpression"
      ? [statement.argument]
      : [],
  );
  return Option.fromNullishOr(returns.at(-1));
};

const isCallable = (node: { readonly type: string }): node is Callable =>
  node.type === "ArrowFunctionExpression" ||
  node.type === "FunctionExpression" ||
  node.type === "FunctionDeclaration";

const hostOf = (object: ObjectExpression): Host => {
  const labels = new Map<string, HostLabel>();
  let closed = true;
  for (const property of object.properties) {
    const name = property.type === "Property" ? keyName(property) : Option.none<string>();
    if (Option.isNone(name) || property.type !== "Property") {
      closed = false;
      continue;
    }
    labels.set(name.value, labelOf(property.value));
  }
  return { object, closed, labels };
};

const labelOf = (value: Property["value"]): HostLabel => {
  if (value.type !== "ObjectExpression") {
    return { object: Option.none(), functions: new Set(), closed: false };
  }
  const functions = new Set<string>();
  let closed = true;
  for (const property of value.properties) {
    const name = property.type === "Property" ? keyName(property) : Option.none<string>();
    if (Option.isSome(name)) functions.add(name.value);
    else closed = false;
  }
  return { object: Option.some(value), functions, closed };
};

// A property written with a plain name or a string key; a computed key is not one.
const keyName = (property: Property): Option.Option<string> => {
  if (property.computed) return Option.none();
  if (property.key.type === "Identifier") return Option.some(property.key.name);
  if (property.key.type === "Literal" && Predicate.isString(property.key.value)) {
    return Option.some(property.key.value);
  }
  return Option.none();
};

// What `row` needs that `host` lacks. A label or function the reader cannot account for (an
// open object, a value that is not a literal) is neither missing nor addable.
interface Plan {
  readonly labels: ReadonlyArray<Capability>;
  readonly functions: ReadonlyArray<{
    readonly object: ObjectExpression;
    readonly label: string;
    readonly fields: ReadonlyArray<Field>;
  }>;
}

const plan = (host: Host, row: CapabilityRow): Plan => ({
  labels: host.closed
    ? row.capabilities.filter((capability) => !host.labels.has(capability.label))
    : [],
  functions: row.capabilities.flatMap((capability) => {
    const label = host.labels.get(capability.label);
    if (label === undefined || !label.closed) return [];
    const fields = capability.fields.filter((field) => !label.functions.has(field.name));
    return Option.match(label.object, {
      onNone: () => [],
      onSome: (object) =>
        fields.length === 0 ? [] : [{ object, label: capability.label, fields }],
    });
  }),
});

// ---- editing

interface Insertion {
  readonly at: number;
  readonly text: string;
}

// Puts property blocks into an object literal, ahead of what is already there, so no comma
// of the user's has to be found or moved. Each block is its lines, relative to the object's
// own property indent, and ends in a comma.
const insertion = (
  source: string,
  object: ObjectExpression,
  blocks: ReadonlyArray<ReadonlyArray<string>>,
): Insertion => {
  const first = object.properties[0];
  const lineStart = (at: number) => source.lastIndexOf("\n", at - 1) + 1;
  const lineIndent = (at: number) => /^[ \t]*/.exec(source.slice(lineStart(at)))?.[0] ?? "";
  const render = (indent: string) =>
    blocks.map((block) => block.join(`\n${indent}`)).join(`\n${indent}`);
  if (first === undefined) {
    const base = lineIndent(object.start);
    return { at: object.start + 1, text: `\n${base}  ${render(`${base}  `)}\n${base}` };
  }
  const before = source.slice(lineStart(first.start), first.start);
  const indent = /^[ \t]*$/.test(before) ? before : `${lineIndent(first.start)}  `;
  return { at: first.start, text: `${render(indent)}\n${indent}` };
};

// ---- generating

const labelStub = (capability: Capability): ReadonlyArray<string> => [
  `${key(capability.label)}: {`,
  ...capability.fields.flatMap((field) =>
    fieldStub(capability.label, field).map((line) => `  ${line}`),
  ),
  "},",
];

// One host function. The field's printed type is the comment above it. The body returns a
// value when the result type is one the stub can make up, and says it is not implemented
// otherwise. A function that takes a string and returns unit is a sink, so it prints.
const fieldStub = (label: string, field: Field): ReadonlyArray<string> => {
  const { params, result } = field;
  const names = params.map((_, index) => `arg${index + 1}`);
  const body =
    result === "unit"
      ? [...(params[0] === "string" ? ["io.print(arg1);"] : []), "return null;"]
      : Option.match(plausible(result), {
          onNone: () => [
            `throw new Error(${JSON.stringify(`not implemented: ${label}.${field.name}`)});`,
          ],
          onSome: (value) => [`return ${value};`],
        });
  return [
    `// ${field.type}`,
    `${key(field.name)}(${names.join(", ")}) {`,
    ...body.map((line) => `  ${line}`),
    "},",
  ];
};

const plausible = (type: string): Option.Option<string> => {
  if (type === "string") return Option.some('""');
  if (type === "int" || type === "float") return Option.some("0");
  if (type === "bool") return Option.some("false");
  if (type === "bytes") return Option.some("new Uint8Array()");
  return Option.none();
};

const key = (name: string): string =>
  /^[A-Za-z_$][\w$]*$/.test(name) ? name : JSON.stringify(name);
