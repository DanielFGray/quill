package program_test

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"quill/internal/checker"
	"quill/internal/emit"
	"quill/internal/syntax"
)

// TestCatalog runs program/catalog/catalog.quill against fixture catalogues and
// holds the printed lines to their exact expected text: the full report on the
// good fixture, and the failure kind with its path on each failure fixture.
// The test never touches the network: the source service is faked from files,
// and the fetch-fail mode makes the test host answer every fetch with FetchFailed.
func TestCatalog(t *testing.T) {
	source, err := os.ReadFile("catalog/catalog.quill")
	if err != nil {
		t.Fatal(err)
	}
	file, parseDiagnostics := syntax.Parse("catalog/catalog.quill", string(source))
	if len(parseDiagnostics) != 0 {
		t.Fatalf("parse: %v", parseDiagnostics)
	}
	program, checkDiagnostics := checker.Check(file)
	if len(checkDiagnostics) != 0 {
		messages := make([]string, 0, len(checkDiagnostics))
		for _, diagnostic := range checkDiagnostics {
			messages = append(messages, diagnostic.Error())
		}
		t.Fatalf("check: %v", messages)
	}
	runtime, err := filepath.Abs("../runtime/js/index.js")
	if err != nil {
		t.Fatal(err)
	}
	decodeHost, err := os.ReadFile("catalog/decode.mjs")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "catalog.mjs"), []byte(emit.Emit(program, runtime)), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "decode.mjs"), decodeHost, 0o600); err != nil {
		t.Fatal(err)
	}
	runner := filepath.Join(dir, "run.mjs")
	if err := os.WriteFile(runner, []byte(`import { run } from './catalog.mjs';
import { readFileSync } from 'node:fs';
const lines = [];
let outcome;
if (process.argv[2] === 'fetch-fail') {
  outcome = { _tag: 'FetchFailed', message: 'could not read testdata/unreadable.json' };
} else {
  outcome = { _tag: 'Fetched', data: JSON.parse(readFileSync(process.argv[3], 'utf8')) };
}
const exit = await run(new Map([
  ['source', { fetchJson(url) { return outcome; } }],
  ['out', { printLine(line) { lines.push(line); } }],
]));
const [cause, failed] = exit.cause();
if (failed) throw new Error('catalog defect: ' + JSON.stringify(cause));
process.stdout.write(lines.join('\n'));
`), 0o600); err != nil {
		t.Fatal(err)
	}

	fixture := func(name string) string {
		path, err := filepath.Abs(filepath.Join("catalog", "testdata", name))
		if err != nil {
			t.Fatal(err)
		}
		return path
	}
	cases := []struct {
		name    string
		mode    string
		fixture string
		want    string
	}{
		{
			name:    "good catalogue prints the exact report",
			mode:    "file",
			fixture: fixture("good.json"),
			want: "BRAND            COUNT    TOTAL  AVG-EFF AVG-DISC\n" +
				"Sunny Backyard       2      160       80       10\n" +
				"Alpine Meadows       1      115      115        5",
		},
		{
			name:    "wrong-typed price reports the decode kind and path",
			mode:    "file",
			fixture: fixture("decode-error.json"),
			want:    "decode error at catalog[1].price: expected int",
		},
		{
			name:    "discount past the price reports the domain kind",
			mode:    "file",
			fixture: fixture("domain-error.json"),
			want:    "domain error: product 7: discount leaves effective price -50",
		},
		{
			name: "a failed fetch reports the fetch kind",
			mode: "fetch-fail",
			want: "fetch error: could not read testdata/unreadable.json",
		},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
			defer cancel()
			args := []string{runner, test.mode}
			if test.mode == "file" {
				args = append(args, test.fixture)
			}
			output, err := exec.CommandContext(ctx, "node", args...).CombinedOutput()
			if err != nil {
				t.Fatalf("node: %v\n%s", err, output)
			}
			if got := strings.TrimRight(string(output), "\n"); got != test.want {
				t.Fatalf("report = %q, want %q", got, test.want)
			}
		})
	}
}
