package emit

import (
	"strings"
	"testing"
)

const factProtocolSource = `
protocol Quotient<a> {
  fact nonzero(y: a),
  quot: (x: a, y: a) -> a%s
}
implement Quotient<float> {
  fact nonzero(y) = true,
  quot = (x, y) -> x / y
}
wrap : Quotient<a> => (x: a, y: a) -> a%s
wrap = (x, y) -> Quotient.quot(x, y)
total = wrap(1.0, 2.0)
main = ok(total)
`

// A protocol fact is erased in emission (design.md#protocol-facts): a protocol with a fact
// and a method that requires it emits the same dictionary and the same dictionary
// parameters as the protocol without them.
func TestProtocolFactsAddNothingToTheEmittedProgram(t *testing.T) {
	source := func(method, wrapper string) string {
		out := strings.Replace(factProtocolSource, "%s", method, 1)
		return strings.Replace(out, "%s", wrapper, 1)
	}
	with := emitSource(t, source(" requires nonzero(y)", " requires Quotient.nonzero(y)"))
	if strings.Contains(with, "nonzero") {
		t.Errorf("a fact reached the emitted program:\n%s", with)
	}
	without := emitSource(t, strings.Replace(strings.Replace(source("", ""), "  fact nonzero(y: a),\n", "", 1), "  fact nonzero(y) = true,\n", "", 1))
	if with != without {
		t.Errorf("a fact changed the emitted program\nwith a fact:\n%s\nwithout:\n%s", with, without)
	}
}
