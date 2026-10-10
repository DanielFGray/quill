package checker

import (
	"strings"
	"testing"
)

// A demand that fails inside a signature's predicate points at the failing read,
// by its source range, not at the start of the signature (design.md#predicate-demands).
func TestSignaturePredicateDemandPointsAtTheFailingRead(t *testing.T) {
	const read = "Array.at(xs, 0)"
	tests := []struct {
		name   string
		source string
	}{
		{
			name:   "requires clause",
			source: "first : (xs: Array<int>) -> int\n  requires " + read + " > 0\nfirst = xs -> 0",
		},
		{
			name:   "Proof goal",
			source: "firstAgrees : (xs: Array<int>) -> Proof<" + read + " == " + read + ">\nfirstAgrees = xs -> proof",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			_, diagnostics := checkSource(t, test.source)
			var found []Diagnostic
			for _, d := range diagnostics {
				if strings.Contains(d.Message, "Array.at requires") {
					found = append(found, d)
				}
			}
			if len(found) == 0 {
				t.Fatalf("no bounds demand reported: %v", diagnostics)
			}
			start := strings.Index(test.source, read)
			end := start + len(read)
			span := found[0].Span
			if span.Start.Offset != start || span.End.Offset != end {
				t.Fatalf("demand span is [%d,%d), want the read [%d,%d): %v", span.Start.Offset, span.End.Offset, start, end, found[0].Message)
			}
		})
	}
}
