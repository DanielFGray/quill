package program_test

import (
	"context"
	"fmt"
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

// TestCatalog runs the real fetch/decode/report pipeline with a file-backed host.
// No request reaches the network.
func TestCatalog(t *testing.T) {
	runner := emitCatalogRunner(t)
	cases := []struct {
		name, mode, fixture, want string
	}{
		{
			name: "good catalogue prints the exact report", mode: "file", fixture: "good.json",
			want: "BRAND            COUNT    TOTAL  AVG-EFF AVG-DISC\n" +
				"Sunny Backyard       2      160       80       10\n" +
				"Alpine Meadows       1      115      115        5",
		},
		{
			name: "wrong-typed price reports the decode kind and path", mode: "file", fixture: "decode-error.json",
			want: "decode error at catalog[1].price: expected int",
		},
		{
			name: "discount past the price reports the domain kind", mode: "file", fixture: "domain-error.json",
			want: "domain error: product 7: discount leaves effective price -50",
		},
		{
			name: "a failed fetch reports the fetch kind", mode: "fetch-fail",
			want: "fetch error: could not read testdata/unreadable.json",
		},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			args := []string{runner, test.mode}
			if test.mode == "file" {
				args = append(args, catalogFixture(t, test.fixture))
			}
			output := runCatalogNode(t, args...)
			if got := strings.TrimRight(output, "\n"); got != test.want {
				t.Fatalf("report = %q, want %q", got, test.want)
			}
		})
	}
}

// These constraints come from the input schema, not the generated decoder.
// Each case reaches the exported product decoder in its emitted module.
func TestCatalogSchema(t *testing.T) {
	runner := emitCatalogRunner(t)
	cases := []struct {
		name, changes, paths string
	}{
		{"unsafe ids", `[{"path":["id"],"value":9007199254740992},{"path":["images",0,"id"],"value":9007199254740992},{"path":["ratings",0,"id"],"value":9007199254740992}]`, `["$.id","$.images[0].id","$.ratings[0].id"]`},
		{"unsafe image size", `[{"path":["images",0,"size"],"value":9007199254740992}]`, `["$.images[0].size"]`},
		{"infinite image size", `[{"path":["images",0,"size"],"value":1e400}]`, `["$.images[0].size"]`},
		{"missing nullable key", `[{"path":["discount"],"remove":true}]`, `["$.discount"]`},
		{"null discount", `[{"path":["discount"],"value":null}]`, `[]`},
		{"discount below range", `[{"path":["discount"],"value":0}]`, `["$.discount"]`},
		{"discount above range", `[{"path":["discount"],"value":101}]`, `["$.discount"]`},
		{"wrong discount type", `[{"path":["discount"],"value":"10"}]`, `["$.discount"]`},
		{"price below range", `[{"path":["price"],"value":0}]`, `["$.price"]`},
		{"price above range", `[{"path":["price"],"value":10001}]`, `["$.price"]`},
		{"quantity below range", `[{"path":["quantity"],"value":-1}]`, `["$.quantity"]`},
		{"quantity above range", `[{"path":["quantity"],"value":11}]`, `["$.quantity"]`},
		{"fractional quantity", `[{"path":["quantity"],"value":1.5}]`, `["$.quantity"]`},
		{"empty title", `[{"path":["title"],"value":""}]`, `["$.title"]`},
		{"empty brand", `[{"path":["brand"],"value":""}]`, `["$.brand"]`},
		{"empty description", `[{"path":["description"],"value":""}]`, `["$.description"]`},
		{"empty tag", `[{"path":["tags",0],"value":""}]`, `["$.tags[0]"]`},
		{"invalid date", `[{"path":["created"],"value":"not a date"}]`, `["$.created"]`},
		{"non https url", `[{"path":["images",0,"url"],"value":"http://example.com/image.jpg"}]`, `["$.images[0].url"]`},
		{"malformed url", `[{"path":["images",0,"url"],"value":"not a url"}]`, `["$.images[0].url"]`},
		{"wrong image enum", `[{"path":["images",0,"type"],"value":"Jpg"}]`, `["$.images[0].type"]`},
		{"negative image size", `[{"path":["images",0,"size"],"value":-1}]`, `["$.images[0].size"]`},
		{"invalid image date", `[{"path":["images",0,"created"],"value":"bad"}]`, `["$.images[0].created"]`},
		{"empty image title", `[{"path":["images",0,"title"],"value":""}]`, `["$.images[0].title"]`},
		{"low stars", `[{"path":["ratings",0,"stars"],"value":0.9}]`, `["$.ratings[0].stars"]`},
		{"high stars", `[{"path":["ratings",0,"stars"],"value":5.1}]`, `["$.ratings[0].stars"]`},
		{"empty rating title", `[{"path":["ratings",0,"title"],"value":""}]`, `["$.ratings[0].title"]`},
		{"empty rating text", `[{"path":["ratings",0,"text"],"value":""}]`, `["$.ratings[0].text"]`},
		{"wrong images type", `[{"path":["images"],"value":{}}]`, `["$.images"]`},
		{"wrong ratings type", `[{"path":["ratings"],"value":null}]`, `["$.ratings"]`},
		{"all failures collected", `[{"path":["title"],"value":""},{"path":["images",0,"type"],"value":"gif"},{"path":["ratings",0,"stars"],"value":6}]`, `["$.title","$.images[0].type","$.ratings[0].stars"]`},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			checkCatalogSchema(t, runner, test.changes, test.paths)
		})
	}
}

func TestCatalogStringLengths(t *testing.T) {
	runner := emitCatalogRunner(t)
	for _, field := range []struct {
		path string
		max  int
		want string
	}{
		{`["title"]`, 100, "$.title"},
		{`["brand"]`, 30, "$.brand"},
		{`["description"]`, 500, "$.description"},
		{`["tags",0]`, 30, "$.tags[0]"},
		{`["images",0,"title"]`, 100, "$.images[0].title"},
		{`["ratings",0,"title"]`, 100, "$.ratings[0].title"},
		{`["ratings",0,"text"]`, 1000, "$.ratings[0].text"},
	} {
		for _, length := range []int{1, field.max, field.max + 1} {
			t.Run(fmt.Sprintf("%s length %d", field.want, length), func(t *testing.T) {
				paths := `[]`
				if length > field.max {
					paths = fmt.Sprintf(`[%q]`, field.want)
				}
				changes := fmt.Sprintf(`[{"path":%s,"value":%q}]`, field.path, strings.Repeat("x", length))
				checkCatalogSchema(t, runner, changes, paths)
			})
		}
	}
}

func checkCatalogSchema(t *testing.T, runner, changes, paths string) {
	t.Helper()
	output := runCatalogNode(t, runner, "schema", catalogFixture(t, "good.json"), changes)
	if output != paths {
		t.Fatalf("failure paths = %s, want %s", output, paths)
	}
}

func runCatalogNode(t *testing.T, args ...string) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	output, err := exec.CommandContext(ctx, "node", args...).CombinedOutput()
	if err != nil {
		t.Fatalf("node: %v\n%s", err, output)
	}
	return string(output)
}

func emitCatalogRunner(t *testing.T) string {
	t.Helper()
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
		t.Fatalf("check: %v", checkDiagnostics)
	}
	runtime, err := filepath.Abs("../runtime/js/index.js")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "catalog.mjs"), []byte(emit.Emit(program, runtime)), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"decode.mjs", "test.mjs"} {
		contents, err := os.ReadFile(filepath.Join("catalog", name))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name), contents, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return filepath.Join(dir, "test.mjs")
}

func catalogFixture(t *testing.T, name string) string {
	t.Helper()
	path, err := filepath.Abs(filepath.Join("catalog", "testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return path
}
