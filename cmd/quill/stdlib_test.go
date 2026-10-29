package main

import (
	"bytes"
	"strings"
	"testing"
)

// The standard library's Quill modules are tested by Quill test files beside them.
// Each runs under node through runTests, as quill test does, and every test in the
// file must print an ok line.
func TestStdlibQuillTests(t *testing.T) {
	requireNode(t)
	suites := map[string][]string{
		"../../stdlib/semaphore_test.quill": {
			"waiters get the permit in the order they arrived",
			"an interrupted waiter leaves the queue, so the next release is not lost",
			"a holder that is interrupted releases its permit",
		},
		"../../stdlib/test_clock_test.quill": {
			"a sleeper wakes at its deadline and not a millisecond before",
			"sleepers wake in deadline order, then registration order",
			"a fiber forked by a woken sleeper is woken by the same adjust",
			"two concurrent adjusts wake the sleepers in one order and end at the later time",
			"setTime wakes the sleepers due by that time",
			"a sleep of zero or less completes without an adjust",
		},
	}
	for entry, names := range suites {
		t.Run(entry, func(t *testing.T) {
			var out bytes.Buffer
			status, err := runTests([]string{entry}, runtimePath, &out)
			if err != nil {
				t.Fatal(err)
			}
			if status != 0 {
				t.Fatalf("status %d; output:\n%s", status, out.String())
			}
			for _, name := range names {
				if !strings.Contains(out.String(), ": "+name+"\n") {
					t.Errorf("no ok line for %q; output:\n%s", name, out.String())
				}
			}
			if strings.Contains(out.String(), "FAIL") {
				t.Errorf("a test failed; output:\n%s", out.String())
			}
		})
	}
}
