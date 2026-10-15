package emit

import (
	"encoding/json"
	"testing"
)

// An operator that resolves to a user implementation must call its dictionary
// whatever the result type says. Add<Box, int, int> returning int used to lower
// as object + 2, and Box { value: 7 } + 2 evaluated to "[object Object]2".
func TestMixedOperatorNumericResultUsesSelectedImplementation(t *testing.T) {
	program := checkSource(t, "mixed-operator.quill", `
type Box = { value: int }
implement Add<Box, int, int> { add = (a, b) -> a.value + b }
main = ok(Box { value: 7 } + 2)
`)
	out, err := runNodeOn(t, Emit(program, absRuntime(t)), `import { $run } from './program.mjs';
const [value, ok] = (await $run()).value();
if (!ok) throw new Error('mixed operator program failed');
process.stdout.write(JSON.stringify(value));`)
	if err != nil {
		t.Fatalf("node: %v\n%s", err, out)
	}
	var got any
	if err := json.Unmarshal(out, &got); err != nil {
		t.Fatalf("invalid node output %q: %v", out, err)
	}
	if got != float64(9) {
		t.Fatalf("Box { value: 7 } + 2 = %v, want 9", got)
	}
}
