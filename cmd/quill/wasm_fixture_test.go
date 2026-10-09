package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"quill/internal/inspect"
)

// The fixtures in playground/src/compiler/parity hold the native inspect.Compile
// result for each parity source. The playground's wasm-parity test compares the
// real quillCompile export against them, so a compiler change that alters the
// result fails there until the fixtures are regenerated. This test fails first,
// in Go, and regenerates them when QUILL_UPDATE_FIXTURES=1.
func TestWasmParityFixturesMatchNativeCompile(t *testing.T) {
	const dir = "../../playground/src/compiler/parity"
	sources, err := filepath.Glob(filepath.Join(dir, "*.quill"))
	if err != nil || len(sources) == 0 {
		t.Fatalf("no parity sources in %s: %v", dir, err)
	}
	for _, path := range sources {
		name := filepath.Base(path)
		t.Run(name, func(t *testing.T) {
			source, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			input := inspect.Input{
				Files:   []inspect.SourceFile{{Name: name, Source: string(source)}},
				Runtime: "/quill-runtime/index.js",
			}
			native, err := json.Marshal(inspect.Compile(input))
			if err != nil {
				t.Fatal(err)
			}
			fixture := strings.TrimSuffix(path, ".quill") + ".native.json"
			if os.Getenv("QUILL_UPDATE_FIXTURES") == "1" {
				var pretty any
				if err := json.Unmarshal(native, &pretty); err != nil {
					t.Fatal(err)
				}
				data, err := json.MarshalIndent(pretty, "", "  ")
				if err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(fixture, append(data, '\n'), 0o644); err != nil {
					t.Fatal(err)
				}
				return
			}
			recorded, err := os.ReadFile(fixture)
			if err != nil {
				t.Fatal(err)
			}
			var got, want any
			if err := json.Unmarshal(native, &got); err != nil {
				t.Fatal(err)
			}
			if err := json.Unmarshal(recorded, &want); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("%s is stale; run QUILL_UPDATE_FIXTURES=1 script/safe-go-test.sh ./cmd/quill/... -run TestWasmParityFixtures, then bunx oxfmt on the fixtures", fixture)
			}
		})
	}
}
