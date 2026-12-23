package testutil

import (
	"os"
	"testing"
)

// SweepEnv names the environment variable that turns on the tests too slow to run
// on every change.
const SweepEnv = "QUILL_SWEEP"

// RequireSweep skips t unless SweepEnv is set. It is for a test whose fault may
// wait a day to be found; a test that must hold on every change does not call it.
func RequireSweep(t testing.TB) {
	t.Helper()
	if os.Getenv(SweepEnv) == "" {
		t.Skipf("slow sweep: set %s=1 to run it", SweepEnv)
	}
}
