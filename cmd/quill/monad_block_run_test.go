package main

import (
	"path/filepath"
	"quill/internal/testutil"
	"strings"
	"testing"
)

// A do block over Option or Result runs through the prelude's Monad instances:
// the first None or Err ends the block, and no later step runs.
func TestBuildDoBlocksOverOptionAndResultStopAtTheFirstFailure(t *testing.T) {
	src := t.TempDir()
	writeFixture(t, filepath.Join(src, "main.quill"), `import "quill/prelude"

pick = (xs, i) -> do {
  x <- Array.get(xs, i),
  y <- Array.get(xs, x),
  Some { value: x + y }
} |> Option.getOrElse(0)

first : int -> Result<string, int>
first = n -> if n == 0 then Err { cause: "first" } else Ok { value: n }

second : int -> Result<string, int>
second = n -> if n <= 0 then Err { cause: "second" } else Ok { value: n }

both : int -> Result<string, int>
both = n -> do {
  a <- first(n),
  b <- second(a),
  Ok { value: a + b }
}

main = ok({
  hit: pick([1, 2, 3], 0),
  miss: pick([1, 2, 3], 2),
  present: Option.isSome(Array.get([1], 0)),
  absent: Option.isNone(Array.get([1], 0)),
  both: [both(0), both(-1), both(5)]
})`)
	out := buildChecked(t, filepath.Join(src, "main.quill"))
	writeDriveModule(t, out)
	writeFixture(t, filepath.Join(out, "drive.mjs"), `import { $run } from './main.js';
const [value, ok] = (await $run()).value();
if (!ok) throw new Error('program failed');
console.log(JSON.stringify(value));`)
	output, err := testutil.NodeCommand(nil, "node", filepath.Join(out, "drive.mjs")).CombinedOutput()
	if err != nil {
		t.Fatalf("node: %v, output %s", err, output)
	}
	const want = `{"absent":false,"both":[{"_tag":"Err","cause":"first"},{"_tag":"Err","cause":"second"},{"_tag":"Ok","value":10}],"hit":3,"miss":0,"present":true}`
	if got := strings.TrimSpace(string(output)); got != want {
		t.Fatalf("do block results = %s, want %s", got, want)
	}
}
