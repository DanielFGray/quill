package conformance_test

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"reflect"
	"testing"

	"quill/runtime/conformance"
)

// The corpus is one description of a set of programs, and this test runs it through
// both runtimes: the Go runtime that specifies the semantics and the JavaScript
// port that ships. Every case is checked three ways: against what the corpus says
// it should be, on each side, and against what the other side did. The third
// comparison is the one that cannot be written any other way, because it is the
// only thing that can say whether the two runtimes agree.

// The JavaScript side is run by hand here, once, over the same bytes the Go side
// read. It is not a second implementation of the comparison and it makes no
// judgement: it runs the corpus and reports what happened, and this test does the
// comparing. A harness that checked its own homework could report agreement it
// invented.

func TestTheGoRuntimeAndTheJavaScriptRuntimeAgreeOnEveryCase(t *testing.T) {
	corpus := readCorpus(t)
	outcomes := runGo(t, corpus)
	reported := runJavaScript(t, corpus)

	if len(reported) != len(outcomes) {
		t.Fatalf("the JavaScript side reported %d cases and the Go runtime ran %d, so there is nothing to compare case by case", len(reported), len(outcomes))
	}

	for i, outcome := range outcomes {
		spec := outcome.Spec
		goResult, jsResult := asTree(t, outcome.Result), asTree(t, reported[i])
		if reported[i]["name"] != spec.Name {
			t.Fatalf("case %d is %q on the Go side and %v on the JavaScript side, so the two sides are not running the same case", i, spec.Name, reported[i]["name"])
		}
		// The corpus's own account, per runtime. A defect the runtime raised is the
		// one value the corpus states twice, because it is the one value the two
		// languages cannot produce alike.
		same(t, "the Go runtime does not do what the corpus says", spec, "corpus", asTree(t, spec.ExpectedFor("go")), "go", goResult)
		same(t, "the JavaScript runtime does not do what the corpus says", spec, "corpus", asTree(t, spec.ExpectedFor("js")), "js", jsResult)
		// The two runtimes against each other, with that one value left out, because
		// asking them to match it would be asking them to write the same words about
		// a row they look up in different ways.
		goShared, jsShared := goResult, jsResult
		if spec.Expected.Message != nil {
			goShared, jsShared = withoutPayload(goShared), withoutPayload(jsShared)
		}
		// A lookup event's label is the same kind of value: a Go type on one side
		// and a key on the other. Each is held to the corpus above, and the rest of
		// the event sequence is held to the other runtime here.
		if spec.Observed {
			goShared, jsShared = withoutLabels(goShared), withoutLabels(jsShared)
		}
		same(t, "the JavaScript runtime does not do what the Go runtime does", spec, "go", goShared, "js", jsShared)
	}
}

// The three channels are the reason Cause exists, so the corpus has to tell them
// apart and both runtimes have to report the channel the corpus expected. A port
// that collapsed the typed and defect channels would pass every case that checked
// one channel and fail this one.
func TestTheCorpusDistinguishesTheThreeCauseChannels(t *testing.T) {
	outcomes := runGo(t, readCorpus(t))
	reported := runJavaScript(t, readCorpus(t))
	seen := map[string]bool{}

	for i, outcome := range outcomes {
		spec, want := outcome.Spec, outcome.Spec.Expected.Kind
		if want == "success" {
			continue
		}
		seen[want] = true
		jsResult := reported[i]
		if got, _ := jsResult["kind"].(string); got != want {
			t.Errorf("case %q ends in a %s and the JavaScript runtime says %v: a %s is not a %s", spec.Name, want, got, got, want)
		}
		if got, _ := outcome.Result["kind"].(string); got != want {
			t.Errorf("case %q ends in a %s and the Go runtime says %v: a %s is not a %s", spec.Name, want, got, got, want)
		}
	}
	for _, channel := range []string{"typed-failure", "defect", "interruption"} {
		if !seen[channel] {
			t.Errorf("no case in the corpus ends in a %s, so nothing in it says what a %s looks like", channel, channel)
		}
	}
}

// A release has to run exactly once on every way out, and the count is the
// assertion: running twice leaks nothing but a second release, and running zero
// times leaks the resource. The corpus has to keep all four paths with a count of
// one, and both runtimes have to report that count.
func TestEveryBracketPathAssertsAReleaseCountOfExactlyOne(t *testing.T) {
	outcomes := runGo(t, readCorpus(t))
	reported := runJavaScript(t, readCorpus(t))
	found := map[string]string{}

	for i, outcome := range outcomes {
		spec := outcome.Spec
		ending, isBracket := singleBracketEnding(spec.Program)
		if !isBracket {
			continue
		}
		found[ending] = spec.Name
		if len(spec.Expected.Releases) != 1 {
			t.Errorf("case %q is the %s path of a bracket and counts %d releases, and a count of one release is the assertion", spec.Name, ending, len(spec.Expected.Releases))
			continue
		}
		for name, want := range spec.Expected.Releases {
			if want != 1 {
				t.Errorf("case %q is the %s path of a bracket and counts the release %q as %d, and only a count of one settles it", spec.Name, ending, name, want)
			}
			if got := releaseCount(asTree(t, outcome.Result), name); got != int64(want) {
				t.Errorf("case %q: the Go runtime ran the release %q %d times, want %d", spec.Name, name, got, want)
			}
			if got := releaseCount(asTree(t, reported[i]), name); got != int64(want) {
				t.Errorf("case %q: the JavaScript runtime ran the release %q %d times, want %d", spec.Name, name, got, want)
			}
		}
	}
	for _, ending := range []string{"succeed", "fail", "die", "interrupt"} {
		if _, ok := found[ending]; !ok {
			t.Errorf("no case in the corpus is a bracket whose use ends in a %s, so nothing in it says a release runs on that path", ending)
		}
	}
}

// The two reports have to come from two runtimes, and the corpus is what says so
// rather than this test. A defect the runtime raised is the one value the corpus
// states per runtime, and the Go runtime cannot write the JavaScript side's words
// about a row it looks up by type: "the row has no service named clock" is not a
// sentence Go has anywhere in it. A report that carries it came from the other
// runtime, and this is the check that keeps the comparison honest about that.
func TestTheTwoReportsComeFromTwoRuntimes(t *testing.T) {
	corpus := readCorpus(t)
	outcomes := runGo(t, corpus)
	reported := runJavaScript(t, corpus)
	checked := 0

	for i, outcome := range outcomes {
		spec := outcome.Spec
		if spec.Expected.Message == nil {
			continue
		}
		checked++
		if got, _ := outcome.Result["payload"].(string); got != spec.Expected.Message.Go {
			t.Errorf("case %q: the Go runtime says %q, and the corpus says it says %q", spec.Name, got, spec.Expected.Message.Go)
		}
		if got, _ := reported[i]["payload"].(string); got != spec.Expected.Message.JS {
			t.Errorf("case %q: the JavaScript runtime says %q, and the corpus says it says %q", spec.Name, got, spec.Expected.Message.JS)
		}
	}
	if checked == 0 {
		t.Error("no case in the corpus states a message per runtime, so nothing in it shows the two reports come from two runtimes")
	}
}

func TestTheCorpusSaysWhatEveryCaseSettles(t *testing.T) {
	for _, outcome := range runGo(t, readCorpus(t)) {
		if outcome.Spec.Why == "" {
			t.Errorf("case %q has no why, and a case that does not say what it settles settles nothing", outcome.Spec.Name)
		}
	}
}

// singleBracketEnding is the way a bracket's use ends, when the case is one bracket
// whose use is a single ending effect. The corpus keeps one such case for each of
// the four ways out, and this is how the test finds them without naming them.
func singleBracketEnding(program conformance.Node) (string, bool) {
	if program.Tag != "bracket" || program.Use == nil || program.Then != nil {
		return "", false
	}
	switch program.Use.Tag {
	case "succeed":
		return "succeed", true
	case "fail":
		return "fail", true
	case "die":
		return "die", true
	case "interrupt":
		return "interrupt", true
	}
	return "", false
}

// releaseCount is how many times one named release ran, read out of a report that
// has been through asTree, so a count is an int64 on both sides.
func releaseCount(tree any, name string) int64 {
	releases, ok := tree.(map[string]any)["releases"].(map[string]any)
	if !ok {
		return -1
	}
	count, _ := releases[name].(int64)
	return count
}

// withoutPayload is a report without the one value the corpus states per runtime.
func withoutPayload(tree any) any {
	report, ok := tree.(map[string]any)
	if !ok {
		return tree
	}
	less := make(map[string]any, len(report))
	for key, value := range report {
		if key == "payload" {
			continue
		}
		less[key] = value
	}
	return less
}

// withoutLabels is a report with the label of every event left out.
func withoutLabels(tree any) any {
	report, ok := tree.(map[string]any)
	if !ok {
		return tree
	}
	events, _ := report["events"].([]any)
	less := make(map[string]any, len(report))
	for key, value := range report {
		less[key] = value
	}
	unlabelled := make([]any, len(events))
	for i, event := range events {
		fields, _ := event.(map[string]any)
		kept := make(map[string]any, len(fields))
		for key, value := range fields {
			if key != "label" {
				kept[key] = value
			}
		}
		unlabelled[i] = kept
	}
	less["events"] = unlabelled
	return less
}

// same is one comparison, with both sides written out when they differ, because a
// differential test that prints "mismatch" and nothing else is useless at three in
// the morning. Each side is named, because "want" and "got" would hide which
// runtime is which, and the case says what it settles, so a reader knows what the
// difference was for.
func same(t *testing.T, subject string, spec conformance.Spec, wantName string, want any, gotName string, got any) {
	t.Helper()
	if reflect.DeepEqual(want, got) {
		return
	}
	t.Errorf("%s\n  case: %s\n  why:  %s\n  %s %s\n  %s %s",
		subject, spec.Name, spec.Why,
		wantName+":", indented(t, want), gotName+":", indented(t, got))
}

// asTree is one report as a tree of values a comparison can walk: every number is
// an int64 and every object is a map, whichever runtime wrote it and whichever
// language decoded it. Without that, a number that crossed the process boundary as
// a float64 would look like a difference on its own.
func asTree(t *testing.T, report any) any {
	t.Helper()
	raw, err := json.Marshal(report)
	if err != nil {
		t.Fatalf("a report could not be written as JSON: %v", err)
	}
	return readTree(t, raw)
}

func readTree(t *testing.T, raw []byte) any {
	t.Helper()
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	var tree any
	if err := decoder.Decode(&tree); err != nil {
		t.Fatalf("a report is not JSON: %v\n%s", err, raw)
	}
	return wholeNumbers(t, tree)
}

// wholeNumbers turns every json.Number into an int64, so that a number written by
// one runtime and read back by the other is the same number and not a difference in
// how a float was printed.
func wholeNumbers(t *testing.T, tree any) any {
	t.Helper()
	switch value := tree.(type) {
	case json.Number:
		whole, err := value.Int64()
		if err != nil {
			t.Fatalf("a report has the number %s in it, and the reports are compared on whole numbers", value)
		}
		return whole
	case map[string]any:
		for key, nested := range value {
			value[key] = wholeNumbers(t, nested)
		}
		return value
	case []any:
		for i, nested := range value {
			value[i] = wholeNumbers(t, nested)
		}
		return value
	}
	return tree
}

func indented(t *testing.T, tree any) string {
	t.Helper()
	raw, err := json.MarshalIndent(tree, "        ", "  ")
	if err != nil {
		t.Fatalf("a report could not be written as JSON: %v", err)
	}
	return string(raw)
}

func readCorpus(t *testing.T) []byte {
	t.Helper()
	corpus, err := os.ReadFile("cases.json")
	if err != nil {
		t.Fatalf("the corpus is the input to both runtimes, and this test cannot read it: %v", err)
	}
	return corpus
}

// runGo runs every case through the Go runtime, which is the specification. A
// failure here is a report about the specification and not about the port.
func runGo(t *testing.T, corpus []byte) []conformance.Outcome {
	t.Helper()
	outcomes, err := conformance.Run(corpus)
	if err != nil {
		t.Fatalf("the Go runtime could not run the corpus: %v", err)
	}
	return outcomes
}

// runJavaScript runs the same bytes through the JavaScript port. The corpus goes in
// on stdin, so both sides read one file and the comparison is between two runtimes
// rather than between two readings of the corpus. A Go test runs in its own package
// directory, which is where differential.js is.
func runJavaScript(t *testing.T, corpus []byte) []map[string]any {
	t.Helper()
	command := exec.Command("node", "differential.js")
	command.Stdin = bytes.NewReader(corpus)
	var out, errors bytes.Buffer
	command.Stdout = &out
	command.Stderr = &errors
	if err := command.Run(); err != nil {
		t.Fatalf("the JavaScript side did not run: %v\n%s", err, errors.String())
	}
	if out.Len() == 0 {
		t.Fatalf("the JavaScript side reported nothing at all, so it did not run:\n%s", errors.String())
	}
	decoder := json.NewDecoder(bytes.NewReader(out.Bytes()))
	var report struct {
		Results []map[string]any `json:"results"`
	}
	if err := decoder.Decode(&report); err != nil {
		t.Fatalf("the JavaScript side did not report results: %v\n%s", err, out.String())
	}
	return report.Results
}
