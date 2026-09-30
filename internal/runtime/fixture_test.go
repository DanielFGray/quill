package runtime

import (
	"strings"
	"testing"
)

// testErr is the typed error channel for the tests that have one error. It is a
// struct, so its zero value is visible: a test that meant to fail and did not
// cannot pass by accident, which a nilable error type would let happen.
type testErr struct{ why string }

func (e testErr) String() string { return e.why }

// notFound and invalid are the two cases of the error union the CatchTag tests
// pick from. A union of struct types is an interface in Go, and the method the
// cases share is what names them.
type notFound struct{ key string }

type invalid struct{ why string }

func (e notFound) Tag() string { return "NotFound" }
func (e invalid) Tag() string  { return "Invalid" }

type appError interface {
	Tag() string
}

// Go cannot infer an error channel from a value alone, so a constructor that
// reports no failure has to spell it out. These keep that out of the test bodies.
func pure[A any](a A) Effect[A, testErr] { return Succeed[A, testErr](a) }

func tagged[A any](a A) Effect[A, appError] { return Succeed[A, appError](a) }

func ok[A any](a A) Result[A, testErr] { return Ok[A, testErr](a) }

func failing[A any](e testErr) Result[A, testErr] { return Err[A, testErr](e) }

// untyped is Succeed with an open error channel, which is what a program that
// reads a host primitive has: a missing primitive is a defect, not a typed failure
// the program could handle.
func untyped[A any](a A) Effect[A, any] { return Succeed[A, any](a) }

// value is the value of a successful exit, and it fails the test if the exit is a
// failure: a test that wanted a value must not read one out of a failure.
func value[A, E any](t *testing.T, exit Exit[A, E]) A {
	t.Helper()
	v, ok := exit.Value()
	if !ok {
		c, _ := exit.Cause()
		t.Fatalf("want a value, got the failure %v", c)
	}
	return v
}

// causeOf requires a failure and returns its cause, so a test that wanted a cause
// cannot read one out of a success.
func causeOf[A, E any](t *testing.T, exit Exit[A, E]) Cause[E] {
	t.Helper()
	c, ok := exit.Cause()
	if !ok {
		v, _ := exit.Value()
		t.Fatalf("want a failure, got the value %v", v)
	}
	return c
}

// eventLog records the order things happened in. Tests assert the order with it
// instead of waiting, so nothing in this package depends on time passing.
type eventLog struct{ entries []string }

func (l *eventLog) note(name string) { l.entries = append(l.entries, name) }

func (l *eventLog) count(name string) int {
	total := 0
	for _, entry := range l.entries {
		if entry == name {
			total++
		}
	}
	return total
}

func (l *eventLog) order() string { return strings.Join(l.entries, ",") }
