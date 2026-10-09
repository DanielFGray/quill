package checker

import "testing"

// A test body is an expression root like a binding, so the range rule applies to
// it: a range is a loop form only as the first argument of Seq.fold.
func TestRangeInATestBodyIsRefused(t *testing.T) {
	_, diagnostics := checkSource(t, `
test "range" = let r = 0..5 in ok(())
main = ok(())
`)
	if !hasDiagnosticContaining(diagnostics, "a range is a loop form") {
		t.Fatalf("a range bound in a test body was not refused: %v", diagnostics)
	}
}

// A production binding whose type is not fixed must be reported even when a test
// would fix it: the tests are checked after the production audits, so a test
// body cannot decide a production type the audit should have reported.
func TestTestBodyDoesNotDecideAProductionType(t *testing.T) {
	_, diagnostics := checkSource(t, `
table = Map.new(())
test "reads" = expect(Map.get(table, 1, "x") == "x")
main = ok(())
`)
	if !hasDiagnosticContaining(diagnostics, "the type of table is not fully determined") {
		t.Fatalf("a test body decided the production type of table: %v", diagnostics)
	}
}
