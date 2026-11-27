package syntax_test

import (
	"testing"

	"quill/internal/syntax"
	"quill/internal/types"
)

// Layer is a core type of the same parameters as Effect. Its R is written as a union of
// modules, as Effect's is, and Self as a type argument is a placeholder the checker
// reads as this module's members (design.md#layer-type).
func TestLayerTypeReadsAUnionRAndSelf(t *testing.T) {
	source := `import "quill/clock" as Clock
import "./sql.quill" as Sql
x : Layer<Clock | Sql, never, Self>
`
	file, diagnostics := syntax.Parse("layer.quill", source)
	if len(diagnostics) != 0 {
		t.Fatal(diagnostics)
	}
	signature := file.Declarations[len(file.Declarations)-1].(*syntax.TypeSig)
	// The checker binds the name Layer to the core type; the parser keeps the name.
	layer, ok := signature.Type.(types.Apply)
	if !ok || layer.Con.Name != types.Layer.Name || len(layer.Args) != 3 {
		t.Fatalf("type is %s, want a Layer", types.Print(signature.Type))
	}
	r, a := layer.Args[0], layer.Args[2]
	var labels []string
	if record, isRecord := r.(types.RecordType); isRecord {
		for extend, ok := record.Row().(types.RowExtend); ok; extend, ok = extend.Tail().(types.RowExtend) {
			if placeholder, isApply := extend.Value().(types.Apply); !isApply || placeholder.Con.Module != types.ModuleLabelModule {
				t.Fatalf("R entry %s is %s, want a module placeholder", extend.Label, types.Print(extend.Value()))
			}
			labels = append(labels, extend.Label)
		}
	}
	if len(labels) != 2 || labels[0] != "Clock" || labels[1] != "Sql" {
		t.Fatalf("R labels = %v, want [Clock Sql]", labels)
	}
	if self, isApply := a.(types.Apply); !isApply || self.Con.Module != types.ModuleLabelModule || self.Con.Name != syntax.SelfName {
		t.Fatalf("A is %s, want the Self placeholder", types.Print(a))
	}
}
