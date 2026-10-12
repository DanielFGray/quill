package emit

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"quill/internal/checker"
	"quill/internal/syntax"
)

// A derived body names a declared type of another module. Its dictionary is an import,
// so the derived decoder and encoder call it across the module boundary.
func TestDerivedDecodeAndEncodeReachAnImportedType(t *testing.T) {
	sources := map[string]string{
		"types.quill": `import "quill/prelude"
pub type Inner = { n: int } derive (Decode, Encode)`,
		"app.quill": `import "quill/prelude"
import "types.quill" { Inner }
type Outer = { inner: Inner } derive (Decode, Encode)
pub readOuter : Unknown -> Result<DecodeError, Outer>
readOuter = u -> Decode.decode(u)
pub writeOuter : Outer -> Unknown
writeOuter = o -> Encode.encode(o)`,
	}
	var files []*syntax.File
	for name, source := range sources {
		file, errors := syntax.Parse(name, source)
		if len(errors) != 0 {
			t.Fatal(errors)
		}
		files = append(files, file)
	}
	programs, errors := checker.CheckAll(files)
	if len(errors) != 0 {
		t.Fatal(errors)
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "package.json"), []byte(`{"type":"module"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	for name, program := range programs {
		if _, ours := sources[name]; !ours {
			continue
		}
		if err := os.WriteFile(filepath.Join(dir, strings.TrimSuffix(name, ".quill")+".js"), []byte(Emit(program, absRuntime(t))), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	runner := `import { readOuter, writeOuter } from './app.js';
const decoded = readOuter({ inner: { n: 1 } });
process.stdout.write(JSON.stringify([decoded, readOuter(writeOuter(decoded.value)), readOuter({ inner: { n: "x" } })]));`
	if err := os.WriteFile(filepath.Join(dir, "run.mjs"), []byte(runner), 0o600); err != nil {
		t.Fatal(err)
	}
	output, err := runNode(t, dir)
	want := `[{"_tag":"Ok","value":{"inner":{"n":1}}},{"_tag":"Ok","value":{"inner":{"n":1}}},` +
		`{"_tag":"Err","cause":{"failures":[{"path":"$.inner.n","expected":"int","found":"\"x\""}]}}]`
	if err != nil || output != want {
		t.Fatalf("result = %q, error = %v, want %s", output, err, want)
	}
}
