package inspect

// Gaps counts the places where the checker accepted a static claim it did not prove
// (design.md#proof-gap-ledger). A program's counts cover its own module and every
// module it imports, the set a build compiles.
type Gaps struct {
	// Assume counts the `assume` declarations, foreign `assume` members and
	// `assume(value, P)` expressions.
	Assume int
	// OpaqueApplication counts the applications of a function value in the functions a
	// lemma reaches. The totality check does not follow one.
	OpaqueApplication int
	// ForeignTrust counts the host functions a program declares without `assume`. The
	// checker takes a call's purity from the declared type alone.
	ForeignTrust int
	// CheckedRefused counts the demands and result guards a checked build cannot test.
	CheckedRefused int
}

// CountGaps compiles files as one program in checked mode and counts its gaps. It
// reports false when the program has a diagnostic: a rejected program has no gaps to
// count. A checked refusal is a count here, not a failure.
func CountGaps(files []SourceFile) (Gaps, bool) {
	result, gaps, _ := assemble(Input{Files: files, Checked: true})
	return gaps, len(result.Diagnostics) == 0
}
