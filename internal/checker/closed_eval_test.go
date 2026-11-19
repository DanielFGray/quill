package checker

import (
	"strings"
	"testing"
	"time"

	"quill/internal/syntax"
)

// calendarDay is program/tasks isCalendarDay, the program that needs closed evaluation.
const calendarDay = `
import "quill/prelude"

pub isCalendarDay = s -> match String.split(s, "-") {
  [y, m, d] ->
    String.length(y) == 4 and String.length(m) == 2 and String.length(d) == 2 and
    (match (Int.parse(y), Int.parse(m), Int.parse(d)) {
      (Some { value: year }, Some { value: month }, Some { value: day }) ->
        month >= 1 and month <= 12 and day >= 1 and day <= daysInMonth(year, month),
      _ -> false
    }),
  _ -> false
}

daysInMonth = (year, month) ->
  if month == 2 then (if isLeap(year) then 29 else 28)
  else Array.get([31, 28, 31, 30, 31, 30, 31, 31, 30, 31, 30, 31], month - 1) |> Option.getOrElse(31)

isLeap = year -> year % 4 == 0 and (year % 100 != 0 or year % 400 == 0)

pub type IsoDate = string where s -> isCalendarDay(s)
`

// The six cases of program/tasks entry.quill's "a calendar date is a real day" test, and
// the dates its fixtures use: each literal is accepted or refused as the function says.
func TestClosedEvaluationAgreesWithCalendarDay(t *testing.T) {
	cases := []struct {
		day    string
		accept bool
	}{
		{"2026-10-15", true}, {"2028-02-29", true}, {"2026-12-31", true}, {"2000-02-29", true},
		{"2027-02-29", false}, {"2026-02-30", false}, {"2026-13-01", false}, {"11/1", false},
		{"2026-1-1", false}, {"1900-02-29", false}, {"2026-04-31", false}, {"2026-00-10", false},
		{"+026-10-15", false}, {"2026-10-1x", false},
	}
	for _, tc := range cases {
		source := calendarDay + "\nvalue : IsoDate = \"" + tc.day + "\"\n"
		_, diagnostics := checkSource(t, source)
		if got := len(diagnostics) == 0; got != tc.accept {
			t.Errorf("%q: accepted = %v, want %v (%v)", tc.day, got, tc.accept, diagnostics)
		}
		if !tc.accept && len(diagnostics) > 0 && strings.Contains(diagnostics[0].Message, "is false") != strings.Contains(diagnostics[0].Message, "isCalendarDay(\""+tc.day+"\") is false") {
			t.Errorf("%q: the refusal names the wrong call: %s", tc.day, diagnostics[0].Message)
		}
	}
}

// A call in a `requires` demand folds the same way, so the rule is one rule for every demand
// and not a refinement special case. The String.length fold is its kernel case.
func TestClosedEvaluationFoldsRequiresAndStringLength(t *testing.T) {
	const source = `
isSmall : int -> bool
isSmall = n -> n < 10

needsSmall : (n: int) -> int requires isSmall(n)
needsSmall = n -> n

type Body = string where s -> String.length(s) >= 1

ok : int = needsSmall(3)
body : Body = "hello"
`
	if _, diagnostics := checkSource(t, source); len(diagnostics) != 0 {
		t.Fatalf("diagnostics: %v", diagnostics)
	}
	_, diagnostics := checkSource(t, strings.Replace(source, "needsSmall(3)", "needsSmall(30)", 1))
	if len(diagnostics) == 0 {
		t.Fatal("needsSmall(30) was accepted, and isSmall(30) is false")
	}
	_, diagnostics = checkSource(t, strings.Replace(source, `"hello"`, `""`, 1))
	if len(diagnostics) == 0 {
		t.Fatal(`"" was accepted as a Body`)
	}
}

// A call that runs out of budget is unproved and returns at the budget, not after the
// time the whole computation would take.
func TestClosedEvaluationStopsAtItsBudget(t *testing.T) {
	const source = `
fib : (n: int) -> int
let rec fib = n -> if n <= 1 then n else fib(n - 1) + fib(n - 2)

type Slow = int where n -> fib(n) >= 0

small : Slow = 5
`
	if _, diagnostics := checkSource(t, source); len(diagnostics) != 0 {
		t.Fatalf("fib(5) is within budget and was refused: %v", diagnostics)
	}
	start := time.Now()
	_, diagnostics := checkSource(t, source+"big : Slow = 90\n")
	if elapsed := time.Since(start); elapsed > 5*time.Second {
		t.Fatalf("a call far past the budget took %v", elapsed)
	}
	if len(diagnostics) != 1 || !strings.Contains(diagnostics[0].Message, "Slow.check(90)") || strings.Contains(diagnostics[0].Message, "is false") {
		t.Fatalf("want the ordinary check-it refusal, got %v", diagnostics)
	}
}

// What the evaluator does not reproduce exactly ends the run unproved.
func TestClosedEvaluationRefusesWhatItCannotReproduce(t *testing.T) {
	cases := map[string]string{
		"float":          `type T = bool where b -> half(2.0) > 0.0` + "\nhalf : float -> float\nhalf = x -> x / 2.0\nv : T = true\n",
		"int past range": "big : int -> int\nbig = n -> n * 9007199254740991\ntype T = int where n -> big(n) > 0\nv : T = 9007199254740991\n",
		"zero divisor":   "div : int -> int\ndiv = n -> 1 / n\ntype T = int where n -> div(n) >= 0\nv : T = 0\n",
		"negative count": "cut : string -> string\ncut = s -> String.take(s, 0 - 1)\ntype T = string where s -> cut(s) == \"\"\nv : T = \"a\"\n",
	}
	for name, source := range cases {
		_, diagnostics := checkSource(t, source)
		found := false
		for _, d := range diagnostics {
			found = found || strings.Contains(d.Message, "needs") && !strings.Contains(d.Message, "is false")
		}
		if !found {
			t.Errorf("%s: want an unproved refusal, got %v", name, diagnostics)
		}
	}
}

// The predicate's function is the declaring module's, whatever the importer has under the
// same name: the importer's literal runs the declaring module's body.
func TestClosedEvaluationAcrossModules(t *testing.T) {
	library := parseModule(t, "dates.quill", calendarDay)
	for _, tc := range []struct {
		day    string
		accept bool
	}{{"2026-10-15", true}, {"2026-02-30", false}} {
		app := parseModule(t, "app.quill", `
import "dates.quill" { IsoDate }

isCalendarDay : (s: string) -> bool
isCalendarDay = s -> true

value : IsoDate = "`+tc.day+`"
`)
		_, diagnostics := CheckAll([]*syntax.File{library, app})
		if got := len(diagnostics) == 0; got != tc.accept {
			t.Errorf("%q across modules: accepted = %v, want %v (%v)", tc.day, got, tc.accept, diagnostics)
		}
	}
}
