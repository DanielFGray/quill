package gen

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// reportFinding with the directory set records a finding and does not fail the test.
// The unset path (t.Error) is covered by the checked-in seeds, which `go test` runs
// through the targets, so it has no test here.
func TestReportFindingRecords(t *testing.T) {
	root := t.TempDir()
	t.Setenv(findingsEnv, root)
	dir := filepath.Join(root, "FuzzX")
	input := corpusBody([]byte("abc"), []byte("d"), uint8(7))
	shrunk := 0
	record := func(input string) {
		reportFinding(t, "FuzzX", "Some Class (op)", input, func(shrink bool) string {
			if shrink {
				shrunk++
			}
			return "the message"
		})
	}

	record(input)
	files, _ := filepath.Glob(filepath.Join(dir, "some-class-op-*"))
	var inputFiles, messageFiles []string
	for _, f := range files {
		if strings.HasSuffix(f, ".txt") {
			messageFiles = append(messageFiles, f)
		} else if !strings.HasSuffix(f, ".count") {
			inputFiles = append(inputFiles, f)
		}
	}
	if len(inputFiles) != 1 || len(messageFiles) != 1 || messageFiles[0] != inputFiles[0]+".txt" {
		t.Fatalf("files %v, want one input and its .txt", files)
	}
	if got, _ := os.ReadFile(inputFiles[0]); string(got) != input {
		t.Fatalf("input file = %q, want %q", got, input)
	}
	if got, _ := os.ReadFile(messageFiles[0]); string(got) != "the message\n" {
		t.Fatalf("message file = %q", got)
	}
	wantSummary := func(want string) {
		t.Helper()
		if got, _ := os.ReadFile(filepath.Join(dir, "summary.txt")); string(got) != want {
			t.Fatalf("summary = %q, want %q", got, want)
		}
	}
	wantSummary("some-class-op 1\n")

	record(input) // the same input: one more count, no new file
	if again, _ := filepath.Glob(filepath.Join(dir, "some-class-op-*")); len(again) != len(files) {
		t.Fatalf("a repeat wrote files: %v", again)
	}
	wantSummary("some-class-op 2\n")
	if shrunk != 1 {
		t.Fatalf("a repeat described the finding again: shrunk %d, want 1", shrunk)
	}

	for i := 1; i < shrinkFirst+2; i++ { // distinct inputs of the class
		record(corpusBody([]byte{byte(i)}))
	}
	if shrunk != shrinkFirst {
		t.Fatalf("shrunk %d findings of one class, want %d", shrunk, shrinkFirst)
	}
}
