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
			"mapEffect and forEach run their effects in element order",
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
		"../../stdlib/process_test.quill": {
			"run collects both outputs and the exit code",
			"the script reads the command it answers",
			"the cap keeps the first bytes, across chunks, and counts the rest",
			"collect over one stream keeps a cap of zero as nothing",
			"a run that reaches its time limit is killed, and keeps what it wrote",
			"a process is killed when the scope that spawned it closes",
			"a spawn that fails ends the run with SpawnFailed",
		},
		"../../stdlib/process_host_test.quill": {
			"a real process: both outputs, the exit code, and no time-out",
			"the child sees only the environment the command names",
			"Inherit passes the host's environment",
			"stdin reaches the child, and cwd is where it runs",
			"a child that exits without reading its input does not end the host",
			"the cap keeps the first bytes of a real output and counts the rest",
			"a child that a signal ends reports the signal",
			"the time limit kills the whole group, a grandchild too, and keeps what was written",
			"a run that reaches its time limit lets go of its pipes",
			"a program that cannot run fails with SpawnFailed",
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
		"../../stdlib/console_test.quill": {
			"the test console keeps each line and the output it went to, in order",
			"a write that is built but never run writes nothing",
			"each provide starts with no lines",
		},
		"../../stdlib/env_test.quill": {
			"the test layer answers a listed name, and None for any other",
			"the host default reads the host's own variables",
		},
		"../../stdlib/json_test.quill": {
			"parse reads JSON text that a derived Decode turns into a typed value",
			"a value of the wrong shape parses, and Decode refuses it",
			"text that is not JSON fails with InvalidJson",
			"stringify writes what Encode made, and parse reads it back",
		},
		"../../stdlib/sse_test.quill": {
			"spec example: three data lines are one event, joined with newlines",
			"spec example: a comment fires nothing, an id persists, an empty id resets it, one space is dropped",
			"spec example: an empty data line is an empty event, and a block the stream ends inside is discarded",
			"spec example: the space after the colon is optional",
			"an event field names the type, which resets after each dispatch",
			"a block with no data dispatches nothing and drops its event type",
			"lines end at LF, CRLF and a lone CR, and a cut anywhere reads the same",
			"only the first colon ends the name, and a line with no colon is a name alone",
			"an id that holds NUL is ignored",
			"retry takes ASCII digits only, and every later event carries it",
			"a field the spec does not name is ignored, and names compare exactly",
			"one byte-order mark that opens the stream is dropped, and a later one is not",
			"decode pulls only as far as the consumer takes",
		},
		"../../stdlib/bytes_test.quill": {
			"encode writes UTF-8: one byte for ASCII, more for the rest",
			"a character cut across chunks decodes once, whole",
			"a character the stream ends inside decodes as U+FFFD",
			"each run of the stream decodes with a decoder of its own",
		},
		"../../stdlib/http_test.quill": {
			"the layer answers with the reply serve gives, and serve reads the request",
			"header compares names without case, and answers None for a missing one",
			"a stream of events reads through text and Sse.decode",
			"a request serve fails ends with RequestFailed",
		},
		"../../stdlib/http_host_test.quill": {
			"a request with headers and a body reaches a real server, and its response comes back",
			"a GET sends no body, and a 404 is a response, not a failure",
			"a refused connection fails with RequestFailed",
			"the end of the sending scope stops reading the body and closes the connection",
			"a stream of server-sent events is read from a real server to its end",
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
