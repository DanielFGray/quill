import { readFile } from "node:fs/promises";
import { fileURLToPath } from "node:url";
import { dirname, resolve } from "node:path";

const demoDir = dirname(fileURLToPath(import.meta.url));
const quill = await readFile(resolve(demoDir, "webgl.quill"), "utf8");
const glSource = await readFile("/home/dan/build/gametests/noneuclid/src/engine/gl.ts", "utf8");
const loopSource = await readFile("/home/dan/build/gametests/noneuclid/src/shell/frame-loop.ts", "utf8");

function skipQuoted(source, start) {
  const quote = source[start];
  let index = start + 1;
  while (index < source.length) {
    if (source[index] === "\\") index += 2;
    else if (source[index++] === quote) break;
  }
  return index;
}

function matchingBrace(source, open) {
  let depth = 0;
  for (let index = open; index < source.length;) {
    const char = source[index];
    if (char === "\"" || char === "'" || char === "`") {
      index = skipQuoted(source, index);
    } else if (source.startsWith("//", index)) {
      const end = source.indexOf("\n", index);
      index = end < 0 ? source.length : end + 1;
    } else if (source.startsWith("/*", index)) {
      const end = source.indexOf("*/", index + 2);
      index = end < 0 ? source.length : end + 2;
    } else {
      if (char === "{") depth++;
      if (char === "}" && --depth === 0) return index;
      index++;
    }
  }
  throw new Error("unclosed source block");
}

function blockAt(source, start) {
  let quote = null;
  for (let index = start; index < source.length; index++) {
    if (quote !== null) {
      if (source[index] === "\\") index++;
      else if (source[index] === quote) quote = null;
    } else if (source[index] === "\"" || source[index] === "'" || source[index] === "`") {
      quote = source[index];
    } else if (source.startsWith("//", index)) {
      const end = source.indexOf("\n", index);
      index = end < 0 ? source.length : end;
    } else if (source[index] === "{") {
      return source.slice(start, matchingBrace(source, index) + 1);
    }
  }
  throw new Error("source block not found");
}

function namedBlock(source, marker) {
  const start = source.indexOf(marker);
  if (start < 0) throw new Error(`missing source marker: ${marker}`);
  return blockAt(source, start);
}

function memberBlock(classBlock, marker) {
  const start = classBlock.indexOf(marker);
  if (start < 0) throw new Error(`missing class member: ${marker}`);
  return blockAt(classBlock, start);
}

function stripComments(source, quillMode = false) {
  let output = "";
  for (let index = 0; index < source.length;) {
    const char = source[index];
    if (char === "\"" || char === "'" || char === "`") {
      const end = skipQuoted(source, index);
      output += source.slice(index, end);
      index = end;
    } else if ((!quillMode && source.startsWith("//", index))
        || (quillMode && source.startsWith("--", index))) {
      const end = source.indexOf("\n", index);
      output += "\n";
      index = end < 0 ? source.length : end + 1;
    } else if (!quillMode && source.startsWith("/*", index)) {
      const end = source.indexOf("*/", index + 2);
      const stop = end < 0 ? source.length : end + 2;
      output += source.slice(index, stop).replace(/[^\n]/g, " ");
      index = stop;
    } else {
      output += char;
      index++;
    }
  }
  return output;
}

function counts(source, quillMode = false) {
  const code = stripComments(source, quillMode);
  const lines = code.split("\n").filter((line) => line.trim() !== "").length;
  const tokenPattern = /"(?:\\.|[^"\\])*"|'(?:\\.|[^'\\])*'|`(?:\\.|[^`\\])*`|(?:===|!==|=>|->|\.\.\.|==|!=|<=|>=|&&|\|\|)|[A-Za-z_$][\w$]*|\d+(?:\.\d+)?|[^\s]/g;
  const tokens = code.match(tokenPattern)?.length ?? 0;
  return { lines, tokens };
}

function annotationCount(source) {
  const foreignBlocks = [...source.matchAll(/import foreign js[\s\S]*?\n\}/g)].map(([block]) => block);
  const withoutForeign = source.replace(/import foreign js[\s\S]*?\n\}/g, "");
  const foreignSites = foreignBlocks.flatMap((block) => block.split("\n")).filter((line) =>
    /^\s*(?:(?:method|property|effect)\s+)?[a-z][A-Za-z0-9]*\s*:/.test(line),
  ).length;
  const declarationSites = withoutForeign.split("\n").filter((line) =>
    /^[a-z][A-Za-z0-9]*\s*:\s*[^=]/.test(line),
  ).length;
  const fields = [...source.matchAll(/\b(?:program|vao|vbo|ibo|vertices|indices|indexCount)\s*:\s*[A-Z][A-Za-z0-9]*/g)].length;
  return foreignSites + declarationSites + fields;
}

const shaderClass = namedBlock(glSource, "export class Shader");
const meshClass = namedBlock(glSource, "export class Mesh");
const shaderCode = [
  "readonly program: WebGLProgram",
  memberBlock(shaderClass, "constructor("),
  memberBlock(shaderClass, "use(): this"),
].join("\n");
const meshHeader = meshClass.slice(0, meshClass.indexOf("constructor("));
const meshFields = meshHeader.split("\n").filter((line) =>
  /^\s*(?:private\s+)?readonly\s+/.test(line),
).join("\n");
const meshCode = [
  meshFields,
  memberBlock(meshClass, "constructor("),
  memberBlock(meshClass, "draw(): void"),
  memberBlock(meshClass, "dispose(): void"),
].join("\n");
const loopFrame = namedBlock(loopSource, "const frame = (now: number): void =>");
const loopStart = namedBlock(loopSource, "const start = (): void =>");
const typescript = [
  namedBlock(glSource, "export function createContext("),
  namedBlock(glSource, "function compile("),
  namedBlock(glSource, "function bindStandardAttribs("),
  shaderCode,
  meshCode,
  loopFrame,
  loopStart,
].join("\n");

const typeNames = "HTMLCanvasElement|GL|number|string|WebGLShader|this|WebGLProgram|WebGLVertexArrayObject|WebGLBuffer|Float32Array|Uint32Array|void";
const typescriptAnnotations = [...typescript.matchAll(new RegExp(`:\\s*(?:${typeNames})\\b`, "g"))].length;
const quillCounts = counts(quill, true);
const typescriptCounts = counts(typescript);
const result = {
  quill: { ...quillCounts, writtenTypeAnnotations: annotationCount(quill) },
  typescript: { ...typescriptCounts, writtenTypeAnnotations: typescriptAnnotations },
};
process.stdout.write(`${JSON.stringify(result, null, 2)}\n`);
