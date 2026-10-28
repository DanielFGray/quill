package program_test

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"quill/internal/checker"
	"quill/internal/emit"
	"quill/internal/modulepath"
)

// TestFileFanout is the executable owner of program/file_fanout: it compiles the
// real Quill tool, runs it under the test driver against real fixtures, and
// checks the summary plus lifecycle observations. The host never supplies the
// summary or the concurrency schedule.
func TestFileFanout(t *testing.T) {
	driver := emitFileFanoutDriver(t)
	good := fileFanoutFixture(t, "good")
	cache := fileFanoutFixture(t, "cache")
	failRoot := deliberateFailRoot(t)

	t.Run("summary matches an independent fixture check", func(t *testing.T) {
		got := runFileFanoutDriver(t, driver, "summary", good, cache, 2)
		want := independentSummary(t, good)
		if got.Report != want {
			t.Fatalf("report = %q, want %q", got.Report, want)
		}
		assertDescriptorsClosed(t, got)
		if wantBytes := independentByteTotal(t, good); !strings.Contains(got.Report, "bytes="+strconv.Itoa(wantBytes)) {
			t.Fatalf("report missing byte total %d: %q", wantBytes, got.Report)
		}
		if independentStringLengthTotal(t, good) == independentByteTotal(t, good) {
			t.Fatal("fixture set no longer distinguishes byte length from String.length")
		}
	})

	t.Run("deliberate file failure reports ReadFailed", func(t *testing.T) {
		got := runFileFanoutDriver(t, driver, "fail", failRoot, cache, 2)
		if !strings.Contains(got.Report, "error=ReadFailed") || !strings.Contains(got.Report, "path=broken") {
			t.Fatalf("failure report = %q", got.Report)
		}
	})

	t.Run("bounded concurrency is reached and never exceeded", func(t *testing.T) {
		got := runFileFanoutDriver(t, driver, "concurrency", good, cache, 2)
		if got.Observation.PeakSource != 2 {
			t.Fatalf("peakSource = %d, want 2; observation=%v", got.Observation.PeakSource, got.Observation)
		}
		want := independentSummary(t, good)
		if got.Report != want {
			t.Fatalf("report = %q, want %q", got.Report, want)
		}
		assertDescriptorsClosed(t, got)
	})

	t.Run("race cancels the loser", func(t *testing.T) {
		got := runFileFanoutDriver(t, driver, "race", good, cache, 2)
		if len(got.Observation.ReadCancelled) == 0 {
			t.Fatalf("expected a cancelled pending read; observation=%v", got.Observation)
		}
		want := independentSummary(t, good)
		if got.Report != want {
			t.Fatalf("report = %q, want %q", got.Report, want)
		}
		assertDescriptorsClosed(t, got)
	})

	t.Run("failure releases started work and skips the rest", func(t *testing.T) {
		got := runFileFanoutDriver(t, driver, "fail-fast", good, cache, 2)
		if !strings.Contains(got.Report, "error=ReadFailed") {
			t.Fatalf("failure report = %q", got.Report)
		}
		sourceOpened := 0
		for _, row := range got.Observation.Opened {
			if row.Kind == "source" {
				sourceOpened++
			}
		}
		if sourceOpened != 2 {
			t.Fatalf("opened source handles = %d, want 2", sourceOpened)
		}
		if len(got.Observation.ReadCancelled) == 0 {
			t.Fatalf("expected cancelled pending read; observation=%v", got.Observation)
		}
		assertDescriptorsClosed(t, got)
	})
}

type fileFanoutResult struct {
	Report      string `json:"report"`
	Observation struct {
		Opened        []fileFanoutEvent `json:"opened"`
		Closed        []fileFanoutClose `json:"closed"`
		ReadStarted   []fileFanoutEvent `json:"readStarted"`
		ReadCompleted []fileFanoutEvent `json:"readCompleted"`
		ReadCancelled []fileFanoutEvent `json:"readCancelled"`
		PeakSource    int               `json:"peakSource"`
		Limit         int               `json:"limit"`
	} `json:"observation"`
}

type fileFanoutEvent struct {
	Path  string `json:"path"`
	ID    int    `json:"id"`
	Kind  string `json:"kind"`
	FD    int    `json:"fd"`
	Bytes int    `json:"bytes"`
}

type fileFanoutClose struct {
	Path             string `json:"path"`
	ID               int    `json:"id"`
	Kind             string `json:"kind"`
	FD               int    `json:"fd"`
	UsableAfterClose bool   `json:"usableAfterClose"`
}

func assertDescriptorsClosed(t *testing.T, got fileFanoutResult) {
	t.Helper()
	opened := map[int]fileFanoutEvent{}
	for _, row := range got.Observation.Opened {
		opened[row.ID] = row
	}
	closed := map[int]fileFanoutClose{}
	for _, row := range got.Observation.Closed {
		closed[row.ID] = row
		if row.UsableAfterClose {
			t.Fatalf("descriptor %d still usable after close", row.ID)
		}
	}
	for id := range opened {
		if _, ok := closed[id]; !ok {
			t.Fatalf("opened handle %d never closed", id)
		}
	}
}

func runFileFanoutDriver(t *testing.T, driver, scenario, root, cacheRoot string, limit int) fileFanoutResult {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	output, err := exec.CommandContext(ctx, "node", driver, scenario, root, cacheRoot, strconv.Itoa(limit)).CombinedOutput()
	if err != nil {
		t.Fatalf("node: %v\n%s", err, output)
	}
	var got fileFanoutResult
	if err := json.Unmarshal(output, &got); err != nil {
		t.Fatalf("decode: %v\n%s", err, output)
	}
	return got
}

func emitFileFanoutDriver(t *testing.T) string {
	t.Helper()
	entry, err := filepath.Abs("file_fanout/fanout.quill")
	if err != nil {
		t.Fatal(err)
	}
	files, err := modulepath.Load(entry)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	programs, diagnostics := checker.CheckAll(files)
	if len(diagnostics) != 0 {
		var messages []string
		for _, diagnostic := range diagnostics {
			messages = append(messages, diagnostic.Error())
		}
		t.Fatalf("check:\n%s", strings.Join(messages, "\n"))
	}
	names := make([]string, 0, len(files))
	for _, file := range files {
		names = append(names, file.Name)
	}
	outputNames, err := modulepath.OutputNames(names)
	if err != nil {
		t.Fatal(err)
	}
	runtime, err := filepath.Abs("../runtime/js/index.js")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "package.json"), []byte(`{"type":"module"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, file := range files {
		program := programs[file.Name]
		if program == nil {
			continue
		}
		relative := modulepath.Stem(outputNames[file.Name]) + ".js"
		path := filepath.Join(dir, filepath.FromSlash(relative))
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(emit.Emit(program, runtime)), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	fanoutJS := "./" + filepath.ToSlash(modulepath.Stem(outputNames[entry])+".js")
	for _, name := range []string{"fs_runtime.mjs", "host.mjs", "driver.mjs"} {
		contents, err := os.ReadFile(filepath.Join("file_fanout", name))
		if err != nil {
			t.Fatal(err)
		}
		text := strings.ReplaceAll(string(contents), "./fanout.js", fanoutJS)
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return filepath.Join(dir, "driver.mjs")
}

func fileFanoutFixture(t *testing.T, name string) string {
	t.Helper()
	path, err := filepath.Abs(filepath.Join("file_fanout", "fixtures", name))
	if err != nil {
		t.Fatal(err)
	}
	return path
}

// deliberateFailRoot builds a fresh fixture with a directory named broken so a
// real open fails with EISDIR. Empty directories are not stored in git.
func deliberateFailRoot(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "ok.txt"), []byte("ok"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(root, "broken"), 0o700); err != nil {
		t.Fatal(err)
	}
	return root
}

// independentSummary reads fixture files directly. The host must not supply this.
func independentSummary(t *testing.T, root string) string {
	t.Helper()
	names, bytes, sample := fixtureStats(t, root)
	return "files=" + strconv.Itoa(len(names)) +
		"\nbytes=" + strconv.Itoa(bytes) +
		"\nnames=" + strings.Join(names, ",") +
		"\nsample=" + sample
}

func independentByteTotal(t *testing.T, root string) int {
	t.Helper()
	_, bytes, _ := fixtureStats(t, root)
	return bytes
}

func independentStringLengthTotal(t *testing.T, root string) int {
	t.Helper()
	entries, err := os.ReadDir(root)
	if err != nil {
		t.Fatal(err)
	}
	// Quill String.length is UTF-16 code units, matching JavaScript.
	total := 0
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		contents, err := os.ReadFile(filepath.Join(root, entry.Name()))
		if err != nil {
			t.Fatal(err)
		}
		total += utf16Length(string(contents))
	}
	return total
}

func utf16Length(s string) int {
	n := 0
	for _, r := range s {
		if r > 0xFFFF {
			n += 2
		} else {
			n++
		}
	}
	return n
}

func fixtureStats(t *testing.T, root string) (names []string, bytes int, sample string) {
	t.Helper()
	entries, err := os.ReadDir(root)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		names = append(names, entry.Name())
		contents, err := os.ReadFile(filepath.Join(root, entry.Name()))
		if err != nil {
			t.Fatal(err)
		}
		bytes += len(contents)
	}
	sort.Strings(names)
	if len(names) != 0 {
		contents, err := os.ReadFile(filepath.Join(root, names[0]))
		if err != nil {
			t.Fatal(err)
		}
		sample = string(contents)
	}
	return names, bytes, sample
}
