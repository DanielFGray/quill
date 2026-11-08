package gen

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// rejudgeEnv names a findings directory written by a long fuzz run
// (findingsEnv). TestRejudge skips without it.
const rejudgeEnv = "QUILL_REJUDGE"

// rejudgeTargets maps a findings subdirectory to the fuzz target function that
// recorded it, with the corpus arguments unpacked.
var rejudgeTargets = map[string]func(*testing.T, []any){
	"FuzzGeneratedProgramsRun": func(t *testing.T, a []any) { fuzzGeneratedProgramsRun(t, a[0].([]byte)) },
	"FuzzMutantsRejected": func(t *testing.T, a []any) {
		fuzzMutantsRejected(t, a[0].([]byte), a[1].([]byte), a[2].(uint8))
	},
}

// TestRejudge runs every input a long fuzz run recorded in $QUILL_REJUDGE through
// the current tree and reports which are still findings. Each input goes through its
// target with findingsEnv pointed at a fresh directory, so the recorder writes what
// is still a finding, under the class the tree gives it now. The directory
// $QUILL_REJUDGE is only read. Inputs run as parallel subtests, bounded by -parallel.
func TestRejudge(t *testing.T) {
	root := os.Getenv(rejudgeEnv)
	if root == "" {
		t.Skipf("%s names a findings directory", rejudgeEnv)
	}
	out := t.TempDir()
	t.Setenv(findingsEnv, out)

	type input struct {
		target, class, hash string
		args                []any
	}
	var inputs []input
	targets, err := os.ReadDir(root)
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range targets {
		run, ok := rejudgeTargets[d.Name()]
		if !ok || !d.IsDir() {
			t.Fatalf("%s: no fuzz target %q", root, d.Name())
		}
		files, err := os.ReadDir(filepath.Join(root, d.Name()))
		if err != nil {
			t.Fatal(err)
		}
		for _, f := range files {
			class, hash, ok := splitRecorded(f.Name())
			if !ok {
				continue
			}
			body, err := os.ReadFile(filepath.Join(root, d.Name(), f.Name()))
			if err != nil {
				t.Fatal(err)
			}
			args, err := parseCorpus(string(body))
			if err != nil {
				t.Fatalf("%s/%s: %v", d.Name(), f.Name(), err)
			}
			inputs = append(inputs, input{d.Name(), class, hash, args})
		}
		t.Run(d.Name(), func(t *testing.T) {
			for _, in := range inputs {
				if in.target != d.Name() {
					continue
				}
				t.Run(in.class+"-"+in.hash, func(t *testing.T) {
					t.Parallel()
					run(t, in.args)
				})
			}
		})
	}

	// Everything has run: the fresh directory holds the inputs that are still findings.
	var report strings.Builder
	for _, d := range targets {
		now := map[string]string{} // hash -> class slug it has now
		for _, name := range recordedNames(t, filepath.Join(out, d.Name())) {
			class, hash, _ := splitRecorded(name)
			now[hash] = class
		}
		type tally struct{ recorded, still int }
		byClass := map[string]*tally{}
		moved := map[string]int{}
		for _, in := range inputs {
			if in.target != d.Name() {
				continue
			}
			c := byClass[in.class]
			if c == nil {
				c = &tally{}
				byClass[in.class] = c
			}
			c.recorded++
			if nowClass, ok := now[in.hash]; ok {
				c.still++
				if nowClass != in.class {
					moved[in.class+" -> "+nowClass]++
				}
			}
		}
		fmt.Fprintf(&report, "\n%s\n  %-28s %9s %9s %9s\n", d.Name(), "class", "recorded", "still", "passing")
		for _, class := range sortedKeys(byClass) {
			c := byClass[class]
			fmt.Fprintf(&report, "  %-28s %9d %9d %9d\n", class, c.recorded, c.still, c.recorded-c.still)
		}
		for _, m := range sortedKeys(moved) {
			fmt.Fprintf(&report, "  moved class: %s (%d)\n", m, moved[m])
		}
		for _, class := range sortedClasses(t, filepath.Join(out, d.Name())) {
			msgs, _ := filepath.Glob(filepath.Join(out, d.Name(), class+"-*.txt"))
			slices.Sort(msgs)
			message, err := os.ReadFile(msgs[0])
			if err != nil {
				t.Fatal(err)
			}
			hashes := make([]string, len(msgs))
			for i, m := range msgs {
				hashes[i] = strings.TrimSuffix(filepath.Base(m), ".txt")
			}
			fmt.Fprintf(&report, "\n  still present: %s (%d inputs: %s). First message:\n%s", class, len(msgs), strings.Join(hashes, " "), message)
		}
	}
	t.Log(report.String())
}

// splitRecorded splits a recorder file name <class>-<12 hex> into its parts. Message,
// count and summary files are not inputs.
func splitRecorded(name string) (class, hash string, ok bool) {
	i := strings.LastIndex(name, "-")
	if i < 0 || len(name)-i-1 != 12 || strings.Contains(name[i:], ".") {
		return "", "", false
	}
	return name[:i], name[i+1:], true
}

// recordedNames lists the input files in a recorder directory.
func recordedNames(t *testing.T, dir string) []string {
	entries, err := os.ReadDir(dir)
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		if _, _, ok := splitRecorded(e.Name()); ok {
			names = append(names, e.Name())
		}
	}
	return names
}

// sortedClasses lists the classes with at least one recorded input in dir.
func sortedClasses(t *testing.T, dir string) []string {
	seen := map[string]bool{}
	for _, name := range recordedNames(t, dir) {
		class, _, _ := splitRecorded(name)
		seen[class] = true
	}
	return sortedKeys(seen)
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}
