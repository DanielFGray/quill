// Quill highlighting for CodeMirror. The vocabulary mirrors internal/syntax/token.go and the
// lexer rules mirror internal/syntax/lex.go: `--` comments, letter-then-letters-or-digits
// words, decimal numbers, double-quoted strings with backslash escapes.
import { StreamLanguage } from "@codemirror/language";

const declarations = new Set([
  "foreign",
  "type",
  "error",
  "main",
  "let",
  "rec",
  "import",
  "pub",
  "do",
  "match",
]);
const atoms = new Set(["true", "false"]);
const builtinTypes = new Set([
  "Effect",
  "never",
  "int",
  "string",
  "bool",
  "float",
  "unit",
  "bytes",
]);

export const quillLanguage = StreamLanguage.define({
  name: "quill",
  languageData: { commentTokens: { line: "--" } },
  token(stream) {
    if (stream.eatSpace()) return null;
    if (stream.match("--")) {
      stream.skipToEnd();
      return "comment";
    }
    if (stream.match('"')) {
      while (!stream.eol()) {
        const ch = stream.next();
        if (ch === "\\") stream.next();
        else if (ch === '"') break;
      }
      return "string";
    }
    if (stream.match(/^\d+(\.\d+)?/)) return "number";
    if (stream.match(/^\p{L}[\p{L}\p{N}]*/u)) {
      const word = stream.current();
      if (declarations.has(word)) return "keyword";
      if (atoms.has(word)) return "atom";
      if (builtinTypes.has(word)) return "typeName";
      return /^\p{Lu}/u.test(word) ? "className" : "variableName";
    }
    if (stream.match(/^(<-|->|\+\+|==|!=|<=|>=|\|>)/) || stream.match(/^[*/+\-<>=|:]/))
      return "operator";
    stream.next();
    return "punctuation";
  },
});
