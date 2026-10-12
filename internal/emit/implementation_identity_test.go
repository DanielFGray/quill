package emit

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"quill/internal/checker"
	"quill/internal/syntax"
)

func TestImplementationDeclarationIdentitiesRunAcrossModules(t *testing.T) {
	for _, test := range []struct {
		name    string
		sources map[string]string
		want    string
	}{
		{"same type name", map[string]string{
			"protocol.quill": `pub protocol Read<a> { read: a -> int }
pub read : Read<a> => a -> int = x -> Read.read(x)`,
			"left.quill": `import "protocol.quill" { Read, read }
type Pair = { value: int }
implement Read<Pair> { read = p -> p.value + 10 }
pub left = x -> read(Pair { value: x })`,
			"right.quill": `import "protocol.quill" { Read, read }
type Pair = { value: int }
implement Read<Pair> { read = p -> p.value + 100 }
pub right = x -> read(Pair { value: x })`,
			"app.quill": `import "left.quill" { left }
import "right.quill" { right }
pub total = left(1) + right(2)`,
		}, "113"},
		{"same protocol name", map[string]string{
			"left.quill": `pub protocol Read<a> { read: a -> int }
implement Read<int> { read = x -> x + 10 }
pub left : Read<a> => a -> int = x -> Read.read(x)`,
			"right.quill": `pub protocol Read<a> { read: a -> int }
implement Read<int> { read = x -> x + 100 }
pub right : Read<a> => a -> int = x -> Read.read(x)`,
			"app.quill": `import "left.quill" { left }
import "right.quill" { right }
pub combined = x -> left(x) + right(x)
pub total = combined(1)`,
		}, "112"},
	} {
		t.Run(test.name, func(t *testing.T) {
			var files []*syntax.File
			for name, source := range test.sources {
				file, errors := syntax.Parse(name, source)
				if len(errors) != 0 {
					t.Fatal(errors)
				}
				files = append(files, file)
			}
			programs, errors := checker.CheckAll(files)
			if len(errors) != 0 {
				t.Fatal(errors)
			}
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, "package.json"), []byte(`{"type":"module"}`), 0o600); err != nil {
				t.Fatal(err)
			}
			for name, program := range programs {
				if err := os.WriteFile(filepath.Join(dir, strings.TrimSuffix(name, ".quill")+".js"), []byte(Emit(program, absRuntime(t))), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.WriteFile(filepath.Join(dir, "run.mjs"), []byte("import { total } from './app.js'; process.stdout.write(String(total));"), 0o600); err != nil {
				t.Fatal(err)
			}
			output, err := runNode(t, dir)
			if err != nil || strings.TrimSpace(output) != test.want {
				t.Fatalf("result = %q, error = %v, want %s", output, err, test.want)
			}
		})
	}
}
