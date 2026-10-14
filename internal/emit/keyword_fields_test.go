package emit

import (
	"os"
	"testing"
)

// The executable contract covers field operations the catalog does not use:
// updates, explicit pattern bindings and a keyword-named pipe callee.
func TestKeywordFieldsRunInNode(t *testing.T) {
	source, err := os.ReadFile("../../regress/keyword-fields.quill")
	if err != nil {
		t.Fatal(err)
	}
	js := emitSource(t, string(source))
	out, err := runNodeOn(t, js, `import * as m from "./program.mjs";
import assert from "node:assert/strict";
assert.deepEqual([
  m.calculate(m.literal),
  m.plain,
  m.updated,
  m.piped,
  m.readWords(m.writeWords(m.literal)),
  m.readWords({ type: "bad", if: 1, true: true }).cause.failures.map(f => f.path),
], [7, { type: 5, if: 6, true: false }, { type: 5, if: 7, true: false }, 4,
  { _tag: "Ok", value: { type: 3, if: 4, true: true } }, ["$.type"]]);
`)
	if err != nil {
		t.Fatalf("node: %v\n%s", err, out)
	}
}
