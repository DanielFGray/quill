package emit

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"quill/internal/testutil"
)

func TestIntChecksUseDefectAndLeaveOtherNumbersAlone(t *testing.T) {
	source := `import foreign js global { outside : unit -> int as "unsafeInt.outside" }
test "overflow" = expect(9007199254740991 + 1 == 0)
test "negation overflow" = expect(-outside(()) == 0)
test "subtraction overflow" = expect(-9007199254740991 - 1 == 0)
test "multiplication overflow" = expect(9007199254740991 * 2 == 0)
test "in range" = do { expect(9007199254740990 + 1 == 9007199254740991) }
test "negation" = do { expect(-(-9007199254740991) == 9007199254740991) }
test "subtract and multiply" = do { expect(10 - 4 == 6), expect(3 * 4 == 12) }
test "float" = expect(9007199254740992.0 + 1.0 == 9007199254740992.0)
test "intermediate positive overflow" = expect((9007199254740991 + 2) - 9007199254740991 == 1)
test "intermediate negative overflow" = expect((-9007199254740991 - 2) + 9007199254740991 == -1)
`
	program := checkSource(t, "int-checks.quill", source)
	checked := EmitModule(program, absRuntime(t), Origin{Name: "int-checks.quill", Source: source}, Options{Tests: true, CheckInt: true})
	unchecked := EmitModule(program, absRuntime(t), Origin{Name: "int-checks.quill", Source: source}, Options{Tests: true})
	if strings.Contains(unchecked.JS, "$checkInt") {
		t.Fatalf("default test emission has int checks:\n%s", unchecked.JS)
	}
	if defaultJS := Emit(program, absRuntime(t)); strings.Contains(defaultJS, "$checkInt") {
		t.Fatalf("default build has int checks:\n%s", defaultJS)
	}

	dir := t.TempDir()
	programPath := filepath.Join(dir, "program.mjs")
	if err := os.WriteFile(programPath, []byte(checked.JS), 0o600); err != nil {
		t.Fatal(err)
	}
	runner := `import { Run } from ` + strconv.Quote(absRuntime(t)) + `;
globalThis.unsafeInt = { outside: () => 9007199254740992 };
const { $tests } = await import('./program.mjs');
const outcomes = [];
for (const test of $tests) {
  const exit = await Run(test.effect);
  const [cause] = exit.cause();
  outcomes.push({ success: exit.isSuccess(), defect: cause?.defect()[1] ?? false, cause: cause?.toString() });
}
process.stdout.write(JSON.stringify(outcomes));`
	runnerPath := filepath.Join(dir, "run.mjs")
	if err := os.WriteFile(runnerPath, []byte(runner), 0o600); err != nil {
		t.Fatal(err)
	}
	output, err := testutil.NodeCommand(nil, "node", runnerPath).CombinedOutput()
	if err != nil {
		t.Fatalf("node: %v\n%s", err, output)
	}
	var outcomes []struct {
		Success bool   `json:"success"`
		Defect  bool   `json:"defect"`
		Cause   string `json:"cause"`
	}
	if err := json.Unmarshal(output, &outcomes); err != nil {
		t.Fatalf("decode outcomes %q: %v", output, err)
	}
	if len(outcomes) != 10 {
		t.Fatalf("got %d outcomes, want 10: %s", len(outcomes), output)
	}
	if outcomes[0].Success || !outcomes[0].Defect || !strings.Contains(outcomes[0].Cause, "int + out of range: 9007199254740991 + 1") {
		t.Fatalf("overflow outcome = %+v, want defect naming the operation and operands", outcomes[0])
	}
	if outcomes[1].Success || !outcomes[1].Defect || !strings.Contains(outcomes[1].Cause, "int unary - out of range: 9007199254740992") {
		t.Fatalf("negation outcome = %+v, want defect naming the operation and operand", outcomes[1])
	}
	for i, operation := range []string{"int - out of range: -9007199254740991 - 1", "int * out of range: 9007199254740991 * 2"} {
		outcome := outcomes[i+2]
		if outcome.Success || !outcome.Defect || !strings.Contains(outcome.Cause, operation) {
			t.Fatalf("overflow outcome = %+v, want defect naming %s", outcome, operation)
		}
	}
	if !outcomes[4].Success || !outcomes[5].Success || !outcomes[6].Success || !outcomes[7].Success {
		t.Fatalf("in-range, negation, subtraction, multiplication, or float outcome failed: %+v", outcomes)
	}
	// The final result is in range, but the intermediate operation has already
	// lost integer precision and must fail before the outer operation runs.
	for i, operation := range []string{"int + out of range: 9007199254740991 + 2", "int - out of range: -9007199254740991 - 2"} {
		outcome := outcomes[i+8]
		if outcome.Success || !outcome.Defect || !strings.Contains(outcome.Cause, operation) {
			t.Fatalf("intermediate overflow outcome = %+v, want defect naming %s", outcome, operation)
		}
	}
}
