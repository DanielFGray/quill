package checker

import (
	"strings"
	"testing"
)

// ExpectFailed is the core error that a false expect fails with. A program that
// declares its own error of that name is refused as a duplicate declaration, as
// it is for JsError: the core names are not shadowable by a declaration.
func TestUserErrorNamedExpectFailedIsRefused(t *testing.T) {
	_, diagnostics := checkSource(t, `
error ExpectFailed { message: string }
main = ok(())
`)
	for _, d := range diagnostics {
		if strings.Contains(d.Message, "duplicate declaration") {
			return
		}
	}
	t.Fatalf("a user error named ExpectFailed was not refused as a duplicate: %v", diagnostics)
}
