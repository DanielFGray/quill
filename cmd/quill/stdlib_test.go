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
		"../../stdlib/resource_test.quill": {
			"a scope closed by hand runs its finalizers last-in first-out",
			"a finalizer added to a closed scope runs at once",
			"inScope puts finalizers on the given scope and leaves it open",
			"the current scope is the scope a finalizer registers on",
			"a provide's finalizer runs when its body ends, and a borrow in the body lands on its scope",
			"usingScope closes its scope with the exit of its body",
			"a body interrupted inside usingScope still closes the scope with an interrupt exit",
			"a capture under one provide runs under that provide from a nested one",
		},
		"../../stdlib/stream_test.quill": {
			"map and filter transform every chunk, and collect keeps the order",
			"a pull runs once per step until it answers End",
			"collect joins many chunks in order",
			"mapEffect and runForEach run their effects in element order",
			"take ends after n elements and never pulls again",
			"take cuts a chunk that holds more than it wants",
			"concat emits the first stream, then the second",
			"splitLines ends a line at LF, CRLF and a lone CR, across chunk edges",
			"splitLines keeps empty lines and adds none for a final newline",
			"splitLines reads a CRLF split across chunks as one line end, and only one",
			"a stream's resource is released when the run succeeds",
			"a stream's resource is released when a pull fails",
			"a stream's resource is released when a stage downstream fails",
			"a stream's resource is released when the run is interrupted",
			"concat releases the first stream's resource before the second acquires",
			"take releases the resource of a stream it stops early",
		},
		"../../stdlib/test_clock_test.quill": {
			"a sleeper wakes at its deadline and not a millisecond before",
			"sleepers wake in deadline order, then registration order",
			"a fiber forked by a woken sleeper is woken by the same adjust",
			"two concurrent adjusts wake the sleepers in one order and end at the later time",
			"setTime wakes the sleepers due by that time",
			"a sleep of zero or less completes without an adjust",
		},
		"../../stdlib/time_test.quill": {
			"a date is a real day, not just three numbers",
			"a date is its count of days from 1970-01-01",
			"a day count reads back as the same real day across the calendar",
			"a Date renders as the calendar day it was read from, across the calendar",
			"plusDays rolls over months, years and leap days",
			"inZone names the local day an instant falls on",
			"inZone with the UTC zone is the UTC day of the instant",
			"a zone's offset follows its daylight-saving rules, to the millisecond",
			"zoneNamed accepts an identifier the host knows and refuses one it does not",
			"toIsoInstant writes an instant in UTC with its milliseconds",
			"the time-zone capability answers the zone a layer provides",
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
