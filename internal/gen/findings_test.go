package gen

import (
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// findingsEnv names a directory. With it set, a fuzz target records a finding there
// and returns, so the engine keeps fuzzing past the finding (the engine ends a run at
// the first failed exec). Without it, a finding fails the target, as `go test` and the
// checked-in seeds need.
const findingsEnv = "QUILL_FUZZ_FINDINGS"

// shrinkFirst is how many findings of one class a target shrinks. Shrinking costs
// up to shrinkBudget compile attempts, so later findings of the class are recorded
// as the engine found them.
const shrinkFirst = 3

// reportFinding is the one exit for a fuzz target that has found a defect. class
// names the kind of finding, input is the fuzz corpus file body for the exec
// (corpusBody), and describe returns the message; shrink says whether it should
// spend the shrinking budget.
//
// Files go to $QUILL_FUZZ_FINDINGS/<target>/: <class>-<hash> holds the input, ready
// to copy into testdata/fuzz/<target>/, and <class>-<hash>.txt holds the message.
// The hash is of the input, so one input found twice is one file. <class>.count
// gains one byte for each finding, so its size is the count of findings of the class
// including repeats; summary.txt lists the counts. Several engine workers write the
// directory at the same time, so each file is written whole and only appended to.
func reportFinding(t *testing.T, target, class, input string, describe func(shrink bool) string) {
	t.Helper()
	root := os.Getenv(findingsEnv)
	if root == "" {
		t.Error(describe(true))
		return
	}
	dir := filepath.Join(root, target)
	slug := classSlug(class)
	fail := func(err error) {
		if err != nil {
			t.Fatalf("%s: %v", findingsEnv, err)
		}
	}
	fail(os.MkdirAll(dir, 0o755))
	path := filepath.Join(dir, fmt.Sprintf("%s-%x", slug, sha256.Sum256([]byte(input)))[:len(slug)+13])
	if _, err := os.Stat(path + ".txt"); err != nil { // else a repeat: the message is on disk
		known, err := filepath.Glob(filepath.Join(dir, slug+"-*.txt"))
		fail(err)
		shrink := len(known) < shrinkFirst
		fail(os.WriteFile(path, []byte(input), 0o644))
		fail(os.WriteFile(path+".txt", []byte(describe(shrink)+"\n"), 0o644))
	}
	count, err := os.OpenFile(filepath.Join(dir, slug+".count"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	fail(err)
	_, err = count.Write([]byte{'x'})
	fail(err)
	fail(count.Close())
	fail(writeSummary(dir))
}

// writeSummary lists each class with its finding count, one line per class.
func writeSummary(dir string) error {
	counts, err := filepath.Glob(filepath.Join(dir, "*.count"))
	if err != nil {
		return err
	}
	slices.Sort(counts)
	var lines []string
	for _, c := range counts {
		info, err := os.Stat(c)
		if err != nil {
			return err
		}
		lines = append(lines, fmt.Sprintf("%s %d", strings.TrimSuffix(filepath.Base(c), ".count"), info.Size()))
	}
	return os.WriteFile(filepath.Join(dir, "summary.txt"), []byte(strings.Join(lines, "\n")+"\n"), 0o644)
}

var slugUnsafe = regexp.MustCompile(`[^a-z0-9]+`)

// classSlug turns a class label into a file name part.
func classSlug(class string) string {
	return strings.Trim(slugUnsafe.ReplaceAllString(strings.ToLower(class), "-"), "-")
}

// corpusBody writes values as a Go fuzz corpus file: []byte and uint8 arguments.
func corpusBody(args ...any) string {
	var b strings.Builder
	b.WriteString("go test fuzz v1\n")
	for _, a := range args {
		switch v := a.(type) {
		case []byte:
			fmt.Fprintf(&b, "[]byte(%q)\n", v)
		case uint8:
			fmt.Fprintf(&b, "byte(%q)\n", rune(v))
		default:
			panic(fmt.Sprintf("corpusBody: unsupported argument %T", a))
		}
	}
	return b.String()
}

// parseCorpus is the inverse of corpusBody: it returns the []byte and uint8 arguments
// of a Go fuzz corpus file, in order.
func parseCorpus(body string) ([]any, error) {
	header, rest, _ := strings.Cut(body, "\n")
	if header != "go test fuzz v1" {
		return nil, fmt.Errorf("corpus header %q", header)
	}
	var args []any
	for _, line := range strings.Split(strings.TrimSuffix(rest, "\n"), "\n") {
		switch {
		case strings.HasPrefix(line, "[]byte(") && strings.HasSuffix(line, ")"):
			s, err := strconv.Unquote(line[len("[]byte(") : len(line)-1])
			if err != nil {
				return nil, err
			}
			args = append(args, []byte(s))
		case strings.HasPrefix(line, "byte(") && strings.HasSuffix(line, ")"):
			s, err := strconv.Unquote(line[len("byte(") : len(line)-1])
			if err != nil {
				return nil, err
			}
			r := []rune(s)
			if len(r) != 1 || r[0] > 0xff {
				return nil, fmt.Errorf("byte argument %q", line)
			}
			args = append(args, uint8(r[0]))
		default:
			return nil, fmt.Errorf("corpus line %q", line)
		}
	}
	return args, nil
}
