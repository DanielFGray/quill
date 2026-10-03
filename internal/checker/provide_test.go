package checker

import (
	"os"
	"testing"

	"quill/internal/syntax"
	"quill/internal/types"
)

func TestProvideOrdersLayersDischargesServicesAndKeepsOtherRequirements(t *testing.T) {
	source, err := os.ReadFile("../../regress/provide-layers.quill")
	if err != nil {
		t.Fatal(err)
	}
	file, parseDiagnostics := syntax.Parse("provide-layers.quill", string(source))
	if len(parseDiagnostics) != 0 {
		t.Fatal(parseDiagnostics)
	}
	program, diagnostics := Check(file)
	if len(diagnostics) != 0 {
		t.Fatal(diagnostics)
	}
	main, ok := program.Main.Value.(*Provide)
	if !ok {
		t.Fatalf("main body is %T, want *Provide", program.Main.Value)
	}
	wantOrder := []string{"dbLayer", "userLayer", "orderLayer"}
	if len(main.Layers) != len(wantOrder) {
		t.Fatalf("got %d ordered layers, want %d", len(main.Layers), len(wantOrder))
	}
	for i, want := range wantOrder {
		if main.Layers[i].Name != want {
			t.Errorf("layer %d is %q, want %q", i, main.Layers[i].Name, want)
		}
	}
	requirements, errors, value, isEffect := types.EffectParts(program.Main.Type)
	if !isEffect {
		t.Fatalf("main type is %s, want Effect", types.Print(program.Main.Type))
	}
	if !RowHasLabel(requirements, "logger") || RowHasLabel(requirements, "db") || RowHasLabel(requirements, "users") || RowHasLabel(requirements, "orders") {
		t.Errorf("requirements after provide = %s, want only logger", types.Print(requirements))
	}
	if !types.Equal(errors, types.RowEmpty{}) || !types.Equal(value, types.Unit) {
		t.Errorf("provided main has errors %s and value %s, want never and unit", types.Print(errors), types.Print(value))
	}

	residualSource := `service logLine : { logLine: string -> unit } host
service svc : { value: unit -> int }
svcLayer : Effect<{}, never, { svc: { value: unit -> int } }>
svcLayer = succeed({ svc: { value: ignored -> 1 } })
main = provide { svcLayer } in logLine.logLine("ready")`
	residualFile, parseDiagnostics := syntax.Parse("provide-residual.quill", residualSource)
	if len(parseDiagnostics) != 0 {
		t.Fatal(parseDiagnostics)
	}
	residual, residualDiagnostics := Check(residualFile)
	if len(residualDiagnostics) != 0 {
		t.Fatal(residualDiagnostics)
	}
	remaining, _, _, isEffect := types.EffectParts(residual.Main.Type)
	if !isEffect || !RowHasLabel(remaining, "logLine") || RowHasLabel(remaining, "svc") {
		t.Fatalf("requirements after partial provide = %s, want logLine and no svc", types.Print(remaining))
	}
}
