package emit

import (
	"os"
	"path/filepath"
	"quill/internal/testutil"
	"strings"
	"testing"
)

// A boolean literal is an expression atom (doc/grammar.md P44c): the checker
// assigns it type bool and the emitter writes the JavaScript boolean verbatim.
// The parse and check layers pin this separately; this test runs it, so the
// value the emitter writes and the value the host executes must agree.
func TestBooleanLiteralUnderNode(t *testing.T) {
	for _, literal := range []string{"true", "false"} {
		t.Run(literal, func(t *testing.T) {
			program := checkSource(t, "boolean-literal.quill", "main = ok("+literal+")\n")
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, "program.mjs"), []byte(Emit(program, absRuntime(t))), 0o600); err != nil {
				t.Fatal(err)
			}
			runner := filepath.Join(dir, "run.mjs")
			if err := os.WriteFile(runner, []byte(`import { $run } from './program.mjs';
const [value, ok] = (await $run()).value();
if (!ok) throw new Error('boolean literal program failed');
process.stdout.write(JSON.stringify(value));`), 0o600); err != nil {
				t.Fatal(err)
			}
			out, err := testutil.NodeCommand(nil, "node", runner).CombinedOutput()
			if err != nil {
				t.Fatalf("node: %v\n%s", err, out)
			}
			if got := strings.TrimSpace(string(out)); got != literal {
				t.Fatalf("boolean literal %s checked, emitted and ran as %s", literal, got)
			}
		})
	}
}
