package runtime

import "testing"

func TestDieIsADefectAndNotATypedFailure(t *testing.T) {
	exit := Run(Die[any, testErr]("index out of range"), nil, NewDefaults())
	if exit.IsSuccess() {
		t.Fatal("a defect reported a value")
	}
	c := causeOf[any, testErr](t, exit)
	if !c.IsDefect() {
		t.Errorf("want a defect, got %v", c)
	}
	if c.IsFailure() {
		t.Error("a defect reported itself as a typed failure")
	}
	if c.IsInterrupted() {
		t.Error("a defect reported itself as an interruption")
	}
	if _, isTyped := c.Typed(); isTyped {
		t.Error("a defect carried a typed error value")
	}
	got, isDefect := c.Defect()
	if !isDefect || got != "index out of range" {
		t.Errorf("want the defect value %q, got %v", "index out of range", got)
	}
}

func TestFailIsATypedFailureAndNotADefect(t *testing.T) {
	exit := Run(Fail[any, testErr](testErr{"no such key"}), nil, NewDefaults())
	if exit.IsSuccess() {
		t.Fatal("a typed failure reported a value")
	}
	c := causeOf[any, testErr](t, exit)
	if !c.IsFailure() {
		t.Errorf("want a typed failure, got %v", c)
	}
	if c.IsDefect() {
		t.Error("a typed failure reported itself as a defect")
	}
	if c.IsInterrupted() {
		t.Error("a typed failure reported itself as an interruption")
	}
	got, isTyped := c.Typed()
	if !isTyped || got != (testErr{"no such key"}) {
		t.Errorf("want the typed error %q, got %v", "no such key", got)
	}
	if _, isDefect := c.Defect(); isDefect {
		t.Error("a typed failure carried a defect value")
	}
}

// An unhandled typed failure is still a typed failure after it has travelled
// through a scope and past a catchTag for a tag it does not carry. Nothing in the
// runtime may quietly promote it to a defect, because a defect is not obliged to
// be handled by anything.
func TestAnUnhandledTypedFailureStaysATypedFailure(t *testing.T) {
	inner := AcquireUseRelease(tagged("resource"),
		func(string) Effect[any, appError] { return Fail[any, appError](invalid{why: "boom"}) },
		func(string, Exit[any, any]) Effect[any, appError] { return tagged[any](nil) },
	)
	exit := Run(CatchTag(inner, "NotFound", func(appError) Effect[any, appError] {
		t.Error("a catchTag for another tag handled this failure")
		return tagged[any](nil)
	}), nil, NewDefaults())

	c := causeOf[any, appError](t, exit)
	if !c.IsFailure() {
		t.Fatalf("want a typed failure, got %v", c)
	}
	if c.IsDefect() {
		t.Error("an unhandled typed failure became a defect")
	}
	if got, _ := c.Typed(); got != (invalid{why: "boom"}) {
		t.Errorf("want the Invalid failure to survive unchanged, got %v", got)
	}
}
