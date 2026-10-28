package checker

import (
	"strings"
	"testing"
)

// The verdict of a rejects form is the diagnostic the braced code causes, matched
// by the form's diagnostic string. Code the checker rejects with that string
// passes, and the module's own check reports nothing for the braces.
func TestRejectsPassesWhenTheBracesFailWithItsDiagnostic(t *testing.T) {
	program, diagnostics := checkSource(t, `
add : (left: int, right: int) -> int = (a, b) -> a + b
rejects "missing argument right" { add(1) }
`)
	if len(diagnostics) != 0 {
		t.Fatalf("the braces leaked into the module's diagnostics: %v", diagnostics)
	}
	test := rejectsTestNamed(t, program, `rejects "missing argument right"`)
	if test.Failure != "" {
		t.Fatalf("a matching rejection failed: %s", test.Failure)
	}
	if test.Value != nil {
		t.Fatal("a rejects form carries a checked body; its braced code must not be emitted")
	}
}

// When the checker rejects the braces with another diagnostic, the form fails and
// the message lists the diagnostics it got.
func TestRejectsFailsWithTheDiagnosticsItGot(t *testing.T) {
	program, _ := checkSource(t, `
add : (left: int, right: int) -> int = (a, b) -> a + b
rejects "wrong text" { add(1) }
`)
	test := rejectsTestNamed(t, program, `rejects "wrong text"`)
	if !strings.HasPrefix(test.Failure, "got ") {
		t.Fatalf("failure %q does not list the diagnostics the checker gave", test.Failure)
	}
	if !strings.Contains(test.Failure, "missing argument right") {
		t.Fatalf("failure %q does not carry the diagnostic the checker gave", test.Failure)
	}
}

// Code the checker accepts fails the form, with the message that says so.
func TestRejectsFailsWhenTheCodeIsAccepted(t *testing.T) {
	program, diagnostics := checkSource(t, `
add : (left: int, right: int) -> int = (a, b) -> a + b
rejects "anything" { add(1, 2) }
`)
	if len(diagnostics) != 0 {
		t.Fatalf("unexpected module diagnostics: %v", diagnostics)
	}
	test := rejectsTestNamed(t, program, `rejects "anything"`)
	if test.Failure != "the code was accepted" {
		t.Fatalf("failure is %q, want the accepted message", test.Failure)
	}
}

// A name bound inside the braces does not reach the module. The module declares
// its own value, and its use of value must still be the int, so a leaked string
// binding would make result a diagnostic.
func TestRejectsBindingDoesNotShadowTheModule(t *testing.T) {
	_, diagnostics := checkSource(t, `
value = 1
rejects "no such" { let value = "text" in value + 1 }
result = value + 1
`)
	if len(diagnostics) != 0 {
		t.Fatalf("a binding inside the braces reached the module: %v", diagnostics)
	}
}

// A constraint that fails inside the braces, at a call to a generic callee, is the
// form's diagnostic: the form passes, and the module reports nothing.
func TestRejectsPassesWhenAGenericCalleesConstraintFails(t *testing.T) {
	program, diagnostics := checkSource(t, `
protocol Show<a> { show: a -> string }
implement Show<int> { show = x -> "n" }
viaShow : Show<a> => (a) -> string
viaShow = x -> Show.show(x)
rejects "no implementation" { viaShow("text") }
`)
	if len(diagnostics) != 0 {
		t.Fatalf("module diagnostics: %v", diagnostics)
	}
	if failure := rejectsTestNamed(t, program, `rejects "no implementation"`).Failure; failure != "" {
		t.Fatalf("a constraint the braces break did not satisfy the form: %s", failure)
	}
}

// A module with its own error still gets a verdict for each form, and the form's
// diagnostic is decided apart from the module's own.
func TestRejectsIsDecidedInAModuleWithItsOwnErrors(t *testing.T) {
	program, diagnostics := checkSource(t, `
broken = missing
rejects "unbound name" { nowhere }
`)
	if len(diagnostics) == 0 {
		t.Fatal("the module's own unbound name was not reported")
	}
	if failure := rejectsTestNamed(t, program, `rejects "unbound name"`).Failure; failure != "" {
		t.Fatalf("the form did not see its own unbound name: %s", failure)
	}
}

// A call that needs a fact from a function's own requires clause is valid in the
// function body, and the same call in the braces of a form has no such fact. The
// module accepts the function, and the form sees the call as unproven.
func TestRejectsBracesHaveNoRequiresClauseInScope(t *testing.T) {
	program, diagnostics := checkSource(t, `
service policy : { isPublic: (path: string) -> bool, owns: (user: string, path: string) -> bool }
alias mayRead(user, path) = policy.isPublic(path) or policy.owns(user, path)
service file : { readFile: (user: string, path: string) -> string requires mayRead(user, path) }
read : (user: string, path: string) -> Effect<{ file: { readFile: (user: string, path: string) -> string requires mayRead(user, path) } | r }, never, string> requires mayRead(user, path)
read = (user, path) -> do {
  text <- file.readFile(user, path),
  ok(text)
}
rejects "not known here" { (user, path) -> file.readFile(user, path) }
`)
	if len(diagnostics) != 0 {
		t.Fatalf("the function with its own requires clause was rejected: %v", diagnostics)
	}
	if failure := rejectsTestNamed(t, program, `rejects "not known here"`).Failure; failure != "" {
		t.Fatalf("the braces did not see the call as unproven: %s", failure)
	}
}

// rejectsTestNamed returns the rejects test with the given name, or fails.
func rejectsTestNamed(t *testing.T, program *Program, name string) Test {
	t.Helper()
	for _, test := range program.Tests {
		if test.Name == name {
			return test
		}
	}
	t.Fatalf("no test named %s; tests: %v", name, program.Tests)
	return Test{}
}
