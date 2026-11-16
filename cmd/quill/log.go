package main

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"quill/internal/inspect"
)

// The compile log records the outcome of each quill check, build and test run, so
// the ergonomics of the language (how often a first attempt compiles, what the first
// diagnostic is) is a query over a file, not a reconstruction from session
// transcripts. QUILL_LOG names the file; unset, nothing is written.

// Outcomes of one run.
const (
	outcomeCompiled    = "compiled"
	outcomeRejected    = "rejected"
	outcomeTestsFailed = "tests-failed"
)

// logDiagnostic is one diagnostic of a run, reduced to what a query groups by.
type logDiagnostic struct {
	Phase   string `json:"phase"`
	Kind    string `json:"kind"`
	Line    int    `json:"line"`
	Message string `json:"message"`
}

// logEntry is one line of the log. The order of lines for one file is the order of
// its attempts, so no line names the attempt before it.
type logEntry struct {
	At          string          `json:"at"`
	Command     string          `json:"command"`
	File        string          `json:"file"`
	Hash        string          `json:"hash"`
	Outcome     string          `json:"outcome"`
	Diagnostics []logDiagnostic `json:"diagnostics"`
}

// recordRun appends one line for a run of command on entry to the file QUILL_LOG
// names. A failure to write is a warning on stderr: the log never changes the
// command's outcome.
func recordRun(command, entry, outcome string, diagnostics []inspect.Diagnostic) {
	path := os.Getenv("QUILL_LOG")
	if path == "" {
		return
	}
	if err := appendLogEntry(path, command, entry, outcome, diagnostics); err != nil {
		fmt.Fprintf(os.Stderr, "quill: QUILL_LOG: %v\n", err)
	}
}

// outcomeOf is the outcome of a run that compiled or not, before any test ran.
func outcomeOf(diagnostics []inspect.Diagnostic) string {
	if len(diagnostics) > 0 {
		return outcomeRejected
	}
	return outcomeCompiled
}

func appendLogEntry(path, command, entry, outcome string, diagnostics []inspect.Diagnostic) error {
	abs, err := filepath.Abs(entry)
	if err != nil {
		return err
	}
	source, err := os.ReadFile(entry)
	if err != nil {
		return err
	}
	sum := sha256.Sum256(source)
	line := logEntry{
		At:          time.Now().Format(time.RFC3339),
		Command:     command,
		File:        abs,
		Hash:        hex.EncodeToString(sum[:]),
		Outcome:     outcome,
		Diagnostics: make([]logDiagnostic, 0, len(diagnostics)),
	}
	for _, d := range diagnostics {
		message, _, _ := strings.Cut(d.Message, "\n")
		line.Diagnostics = append(line.Diagnostics, logDiagnostic{Phase: d.Phase, Kind: diagnosticKind(d.Phase, d.Message), Line: d.Span.Start.Line, Message: message})
	}
	data, err := json.Marshal(line)
	if err != nil {
		return err
	}
	// One write call on an O_APPEND file keeps the lines of concurrent agents whole.
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	_, err = f.Write(append(data, '\n'))
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	return err
}

var kindCode = regexp.MustCompile(`^(?:expected )?([A-Z][0-9]+[a-z]?)\b`)

// diagnosticKind names what a diagnostic is about: its leading code (S11, or P17 in
// "expected P17 ValueDecl"), or its phase when the message has none.
func diagnosticKind(phase, message string) string {
	if m := kindCode.FindStringSubmatch(message); m != nil {
		return m[1]
	}
	return phase
}

// logStats prints the summary of the log at path: the attempt series per file, how
// many compiled at the first attempt, how many retries the rest needed, and the
// kinds of the first diagnostic of each rejected attempt.
func logStats(path string, out io.Writer) error {
	entries, err := readLog(path)
	if err != nil {
		return err
	}
	var order []string
	series := map[string][]logEntry{}
	for _, e := range entries {
		attempts := series[e.File]
		if len(attempts) == 0 {
			order = append(order, e.File)
		} else if attempts[len(attempts)-1].Hash == e.Hash {
			continue // a rerun of unchanged source is not an attempt
		}
		series[e.File] = append(attempts, e)
	}

	var firstOK int
	var retries []int
	var never []string
	kinds := map[string]*kindCount{}
	for _, file := range order {
		attempts := series[file]
		compiledAt := -1
		for i, a := range attempts {
			if a.Outcome != outcomeRejected {
				compiledAt = i
				break
			}
		}
		switch compiledAt {
		case 0:
			firstOK++
			retries = append(retries, 0)
		case -1:
			never = append(never, file)
		default:
			retries = append(retries, compiledAt)
		}
		for _, a := range attempts {
			if a.Outcome != outcomeRejected || len(a.Diagnostics) == 0 {
				continue
			}
			d := a.Diagnostics[0]
			c := kinds[d.Kind]
			if c == nil {
				c = &kindCount{kind: d.Kind, example: d.Message}
				kinds[d.Kind] = c
			}
			c.count++
		}
	}

	fmt.Fprintf(out, "files: %d\n", len(order))
	if len(order) > 0 {
		fmt.Fprintf(out, "compiled at the first attempt: %d of %d (%.0f%%)\n", firstOK, len(order), 100*float64(firstOK)/float64(len(order)))
	}
	if len(retries) > 0 {
		fmt.Fprintf(out, "median retries to compile: %s (over %d files that compiled)\n", median(retries), len(retries))
	}
	fmt.Fprintf(out, "never compiled: %d\n", len(never))
	for _, file := range never {
		fmt.Fprintf(out, "  %s\n", file)
	}
	if len(kinds) > 0 {
		fmt.Fprintln(out, "first diagnostic of each rejected attempt, by kind:")
		counts := make([]*kindCount, 0, len(kinds))
		for _, c := range kinds {
			counts = append(counts, c)
		}
		sort.Slice(counts, func(i, j int) bool {
			if counts[i].count != counts[j].count {
				return counts[i].count > counts[j].count
			}
			return counts[i].kind < counts[j].kind
		})
		for _, c := range counts {
			fmt.Fprintf(out, "  %3d  %s  %s\n", c.count, c.kind, clip(c.example))
		}
	}
	return nil
}

type kindCount struct {
	kind    string
	example string
	count   int
}

// median of a non-empty list, printed as an integer or with a half.
func median(values []int) string {
	sorted := append([]int(nil), values...)
	sort.Ints(sorted)
	n := len(sorted)
	if n%2 == 1 {
		return fmt.Sprint(sorted[n/2])
	}
	sum := sorted[n/2-1] + sorted[n/2]
	if sum%2 == 0 {
		return fmt.Sprint(sum / 2)
	}
	return fmt.Sprintf("%d.5", sum/2)
}

func readLog(path string) ([]logEntry, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var entries []logEntry
	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 0, 64*1024), 16*1024*1024)
	for n := 1; scanner.Scan(); n++ {
		if strings.TrimSpace(scanner.Text()) == "" {
			continue
		}
		var e logEntry
		if err := json.Unmarshal(scanner.Bytes(), &e); err != nil {
			return nil, fmt.Errorf("%s:%d: %w", path, n, err)
		}
		entries = append(entries, e)
	}
	return entries, scanner.Err()
}

// clip shortens a message for one line of the stats table.
func clip(s string) string {
	const max = 100
	if r := []rune(s); len(r) > max {
		return string(r[:max]) + "…"
	}
	return s
}
