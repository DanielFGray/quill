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
	dir := emitModules(t, map[string]string{
		"types.quill": `import "quill/prelude"
pub type Inner = { n: int } derive (Decode, Encode)`,
		"app.quill": `import "quill/prelude"
import "types.quill" { Inner }
type Outer = { inner: Inner } derive (Decode, Encode)
pub readOuter : Unknown -> Result<DecodeError, Outer>
readOuter = u -> Decode.decode(u)
pub writeOuter : Outer -> Unknown
writeOuter = o -> Encode.encode(o)`,
	})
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

// A derived Decode over a refinement declared in another module reads its predicate through
// the imported namespace, so the predicate is emitted once, in its declaring module.
func TestDerivedDecodeChecksAnImportedRefinement(t *testing.T) {
	dir := emitModules(t, map[string]string{
		"types.quill": `import "quill/prelude"
pub type Port = int where p -> p >= 0 and p < 65536`,
		"app.quill": `import "quill/prelude"
import "types.quill" { Port }
type Listener = { port: Port } derive (Decode)
pub readListener : Unknown -> Result<DecodeError, Listener>
readListener = u -> Decode.decode(u)`,
	})
	runner := `import { readListener } from './app.js';
process.stdout.write(JSON.stringify([readListener({ port: 80 }), readListener({ port: 70000 })]));`
	if err := os.WriteFile(filepath.Join(dir, "run.mjs"), []byte(runner), 0o600); err != nil {
		t.Fatal(err)
	}
	output, err := runNode(t, dir)
	want := `[{"_tag":"Ok","value":{"port":80}},` +
		`{"_tag":"Err","cause":{"failures":[{"path":"$.port","expected":"Port (p >= 0 and p < 65536)","found":"70000"}]}}]`
	if err != nil || output != want {
		t.Fatalf("result = %q, error = %v, want %s", output, err, want)
	}
}

// emitModules checks the named sources as one program and writes each module's JavaScript
// into a fresh directory, which it returns. A module is written under its source name
// without the .quill extension, so an import between them resolves.
func emitModules(t *testing.T, sources map[string]string) string {
	t.Helper()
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
	return dir
}
