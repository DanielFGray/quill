package emit

import (
	"os"
	"os/exec"
	"path/filepath"
	"quill/internal/testutil"
	"strings"
	"testing"

	"github.com/evanw/esbuild/pkg/api"
)

func TestBundleDropsUnusedBindingsEmitterHelpersAndRuntimePrimitives(t *testing.T) {
	program := checkSource(t, "dce.quill", `
import "quill/prelude"
pub total = Array.fold([2, ...[3]], 0, (acc, value) -> acc + value)
unusedArray = [9]
unusedOpt = Some { value: 10 }
unusedFn = x -> x + 11
`)
	dir := t.TempDir()
	module := filepath.Join(dir, "module.js")
	if err := os.WriteFile(module, []byte(Emit(program, absRuntime(t))), 0o600); err != nil {
		t.Fatal(err)
	}
	entry := filepath.Join(dir, "entry.js")
	entrySource := `import { total } from "./module.js"; console.log(total);`
	if err := os.WriteFile(entry, []byte(entrySource), 0o600); err != nil {
		t.Fatal(err)
	}
	bundle := buildBundle(t, entry)
	for _, unused := range []string{"unusedArray", "unusedOpt", "unusedFn", "const option =", "function adapt(", "MapNew"} {
		if strings.Contains(bundle, unused) {
			t.Errorf("bundle retained %q:\n%s", unused, bundle)
		}
	}
	t.Logf("bundled four-binding sample: %d bytes", len(bundle))
	runBundleIfNodeAvailable(t, dir, bundle)

	group := checkSource(t, "unused-group.quill", `
let rec unusedA = n -> unusedB(n)
let rec unusedB = n -> unusedA(n)
`)
	groupModule := filepath.Join(dir, "group.js")
	if err := os.WriteFile(groupModule, []byte(Emit(group, absRuntime(t))), 0o600); err != nil {
		t.Fatal(err)
	}
	groupEntry := filepath.Join(dir, "group-entry.js")
	if err := os.WriteFile(groupEntry, []byte(`import "./group.js"; import { total } from "./module.js"; console.log(total);`), 0o600); err != nil {
		t.Fatal(err)
	}
	groupBundle := buildBundle(t, groupEntry)
	for _, unused := range []string{"unusedA", "unusedB", "$qInit0"} {
		if strings.Contains(groupBundle, unused) {
			t.Errorf("bundle retained recursive group member %q", unused)
		}
	}
}

func TestBundleDropsUnusedProtocolImplementation(t *testing.T) {
	program := checkSource(t, "protocol-dce.quill", `
protocol Render<a> { render: a -> string }
type Unused = | MkUnused
implement Render<string> { render = value -> "used:" ++ value }
implement Render<Unused> { render = ignored -> "UNUSED_IMPLEMENTATION_SENTINEL" }
pub result = Render.render("yes")
`)
	dir := t.TempDir()
	module := filepath.Join(dir, "module.js")
	if err := os.WriteFile(module, []byte(Emit(program, absRuntime(t))), 0o600); err != nil {
		t.Fatal(err)
	}
	entry := filepath.Join(dir, "entry.js")
	if err := os.WriteFile(entry, []byte(`import { result } from "./module.js"; console.log(result);`), 0o600); err != nil {
		t.Fatal(err)
	}
	bundle := buildBundle(t, entry)
	if strings.Contains(bundle, "UNUSED_IMPLEMENTATION_SENTINEL") {
		t.Fatalf("bundle retained the unused protocol implementation:\n%s", bundle)
	}
	if !strings.Contains(bundle, "used:") {
		t.Fatalf("bundle dropped the selected protocol implementation:\n%s", bundle)
	}
	t.Logf("selected protocol implementation bundle: %d bytes", len(bundle))
	runBundleOutputIfNodeAvailable(t, dir, bundle, "used:yes\n")
}

func buildBundle(t *testing.T, entry string) string {
	t.Helper()
	result := api.Build(api.BuildOptions{
		EntryPoints: []string{entry},
		Bundle:      true,
		Format:      api.FormatESModule,
		Write:       false,
		LogLevel:    api.LogLevelSilent,
	})
	if len(result.Errors) > 0 {
		t.Fatalf("esbuild: %s", result.Errors[0].Text)
	}
	if len(result.OutputFiles) != 1 {
		t.Fatalf("esbuild produced %d output files, want 1", len(result.OutputFiles))
	}
	return string(result.OutputFiles[0].Contents)
}

func runBundleIfNodeAvailable(t *testing.T, dir, bundle string) {
	runBundleOutputIfNodeAvailable(t, dir, bundle, "5\n")
}

func runBundleOutputIfNodeAvailable(t *testing.T, dir, bundle, want string) {
	t.Helper()
	node, err := exec.LookPath("node")
	if err != nil {
		t.Log("node is unavailable; skipped only the bundled runtime behavior assertion")
		return
	}
	path := filepath.Join(dir, "bundle.mjs")
	if err := os.WriteFile(path, []byte(bundle), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := testutil.NodeCommand(nil, node, path).CombinedOutput()
	if err != nil {
		t.Fatalf("node: %v\n%s", err, out)
	}
	if string(out) != want {
		t.Fatalf("bundled output = %q, want %q", out, want)
	}
}
