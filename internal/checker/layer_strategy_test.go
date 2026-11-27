package checker

import "testing"

// lazy builds a layer at a read, where a build failure has no place to go, so it takes
// only a layer whose E is never. The refusal names the idiom that keeps a setup that
// may fail in the module: a build step holds it with cached, and each member runs it
// (design.md#build-failure).
func TestLazyRefusesAFallibleBuildAndNamesTheCachedIdiom(t *testing.T) {
	_, diagnostics := checkSource(t, `import "quill/layer" { lazy, effect }

error Oops { why: string }

risky : Layer<never, (Oops), { port: int }>
risky = effect(err(Oops { why: "down" }))

held = lazy(risky)
`)
	for _, part := range []string{
		"at E: row labels differ",
		"lazy builds a module at its first read, so it takes only a module whose build cannot fail",
		"setup <- cached(connect(url)), with cached from quill/resource",
	} {
		if !hasDiagnosticContaining(diagnostics, part) {
			t.Fatalf("no diagnostic holds %q: %v", part, diagnostics)
		}
	}

	_, diagnostics = checkSource(t, `import "quill/layer" { lazy, succeed }

safe : Layer<never, never, { port: int }>
safe = succeed({ port: 80 })

held = lazy(safe)
`)
	if len(diagnostics) != 0 {
		t.Fatalf("lazy refused a layer whose build cannot fail: %v", diagnostics)
	}
}
