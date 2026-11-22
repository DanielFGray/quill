package checker

import (
	"os"
	"reflect"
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

	residualSource := `service logLine : { logLine: string -> unit }
service svc : { value: unit -> int }
svcLayer : Effect<never, never, { svc: { value: unit -> int } }>
svcLayer = ok({ svc: { value: ignored -> 1 } })
main = provide { svcLayer } in do {
  n <- svc.value(()),
  logLine.logLine("ready")
}`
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

// The host contract is derived from main's R: every label no provide discharges
// and no declaration defaults is one the embedding program must pass, with the
// surface its declaration states (design.md#host-contract).
func TestHostContractIsWhatNoProvideOrDefaultSupplies(t *testing.T) {
	cases := []struct {
		name   string
		source string
		want   []string
	}{
		{
			name: "a service nothing supplies is the contract",
			source: `service db : { getDb: unit -> int }
service out : { printLine: string -> unit }
main = do { db.getDb(()), out.printLine("ready") }`,
			want: []string{"db", "out"},
		},
		{
			name: "a provided service is not",
			source: `service db : { getDb: unit -> int }
dbLayer : Effect<never, never, { db: { getDb: unit -> int } }>
dbLayer = ok({ db: { getDb: ignored -> 1 } })
main = provide { dbLayer } in db.getDb(())`,
			want: nil,
		},
		{
			name: "a defaulted service is not",
			source: `service clock : { now: unit -> int } default defaultClock
defaultClock : Effect<never, never, { clock: { now: unit -> int } }>
defaultClock = ok({ clock: { now: ignored -> 0 } })
main = clock.now(())`,
			want: nil,
		},
		{
			name: "a service the default needs is, because the default is built at first read",
			source: `service out : { printLine: string -> unit }
service clock : { now: unit -> int } default defaultClock
defaultClock : Effect<{ out: { printLine: string -> unit } }, never, { clock: { now: unit -> int } }>
defaultClock = ok({ clock: { now: ignored -> 0 } })
main = clock.now(())`,
			want: []string{"out"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			program, diagnostics := checkSource(t, tc.source)
			if len(diagnostics) != 0 {
				t.Fatalf("diagnostics: %v", diagnostics)
			}
			var got []string
			for _, service := range program.HostServices {
				got = append(got, service.Label)
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("host contract = %v, want %v", got, tc.want)
			}
		})
	}
}

// The contract's surface comes from the declaration, so the emitter adapts the
// methods the declaration names.
func TestHostContractTakesItsSurfaceFromTheDeclaration(t *testing.T) {
	program, diagnostics := checkSource(t, `service file : { readFile: string -> string, sizeOf: string -> int }
main = do { raw <- file.readFile("in.txt"), file.sizeOf(raw) }`)
	if len(diagnostics) != 0 {
		t.Fatalf("diagnostics: %v", diagnostics)
	}
	if len(program.HostServices) != 1 {
		t.Fatalf("host contract = %v, want one entry", program.HostServices)
	}
	entry := program.HostServices[0]
	if entry.Label != "file" {
		t.Fatalf("host contract label = %q, want file", entry.Label)
	}
	methods := []string{}
	for _, method := range entry.Methods {
		methods = append(methods, method.Label)
	}
	if !reflect.DeepEqual(methods, []string{"readFile", "sizeOf"}) {
		t.Fatalf("contract surface = %v, want [readFile sizeOf]", methods)
	}
}

// A label nothing supplies and no declaration names cannot be supplied by
// anyone, so it is an error rather than a contract entry with no surface.
func TestUndeclaredLabelAtMainIsRejected(t *testing.T) {
	_, diagnostics := checkSource(t, `service db : { getDb: unit -> int }
strayLayer : Effect<{ mystery : { what : unit -> int } }, never, { db: { getDb: unit -> int } }>
strayLayer = ok({ db: { getDb: ignored -> 1 } })
main = provide { strayLayer } in db.getDb(())`)
	if !hasDiagnostic(diagnostics, "mystery", "undeclared service mystery") {
		t.Fatalf("diagnostics = %v, want one naming the undeclared service", diagnostics)
	}
}
