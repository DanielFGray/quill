package runtime

import (
	"fmt"
	"math"
	"testing"
)

func TestValueMapDataKeys(t *testing.T) {
	table := MapNew[map[string]any, int](struct{}{})
	key := map[string]any{"tag": "Pair", "left": 1, "right": "x"}
	equal := map[string]any{"right": "x", "left": 1, "tag": "Pair"}
	different := map[string]any{"tag": "Pair", "left": 2, "right": "x"}
	if MapHas(table, key) || MapGet(table, key, -1) != -1 {
		t.Fatal("absent key was present")
	}
	MapSet(table, key, 7)
	if !MapHas(table, equal) || MapGet(table, equal, -1) != 7 {
		t.Fatal("structurally equal key did not retrieve 7")
	}
	if MapHas(table, different) || MapGet(table, different, -1) != -1 {
		t.Fatal("unequal key retrieved an entry")
	}
	MapSet(table, equal, 9)
	if MapGet(table, key, -1) != 9 {
		t.Fatal("equal-key overwrite did not replace 7 with 9")
	}
	MapSet(table, key, 0)
	if !MapHas(table, equal) || MapGet(table, equal, -1) != 0 {
		t.Fatal("stored zero was confused with absence")
	}
	if !DataEqual(key, equal) || DataEqual(key, different) {
		t.Fatal("data equality disagrees with map equality")
	}
	if hashTokens(dataTokens(key)) != hashTokens(dataTokens(equal)) {
		t.Fatal("equal data produced unequal hashes")
	}
}

func TestValueMapRefIdentitySurvivesCyclicMutation(t *testing.T) {
	cell := RefNew[any](nil)
	key := map[string]any{"tag": "Node", "cell": cell}
	RefSet[any](cell, key)
	table := MapNew[map[string]any, string](struct{}{})
	MapSet(table, key, "found")
	before := hashTokens(dataTokens(key))
	RefSet[any](cell, 42)
	equal := map[string]any{"cell": cell, "tag": "Node"}
	different := map[string]any{"cell": RefNew[any](42), "tag": "Node"}
	if before != hashTokens(dataTokens(equal)) || !DataEqual(key, equal) {
		t.Fatal("Ref mutation changed hash or equality")
	}
	if MapGet(table, equal, "absent") != "found" || MapHas(table, different) || DataEqual(key, different) {
		t.Fatal("Ref identity was lost")
	}
}

func TestValueMapNeverPrintsKeys(t *testing.T) {
	table := MapNew[printTrap, int](struct{}{})
	MapSet(table, printTrap{Value: 1}, 7)
	if MapGet(table, printTrap{Value: 1}, -1) != 7 || MapHas(table, printTrap{Value: 2}) {
		t.Fatal("printer replaced structural identity")
	}
}

type printTrap struct{ Value int }

func (printTrap) String() string { panic("the printer must not be called") }

func TestDataHashEqualityAgreement(t *testing.T) {
	cell := RefNew(7)
	pairs := [][2]any{
		{nil, struct{}{}}, {0.0, math.Copysign(0, -1)}, {math.NaN(), math.NaN()},
		{[]any{1, "x", cell}, []any{1.0, "x", cell}},
		{map[string]any{"a": 1, "b": cell}, map[string]any{"b": cell, "a": 1}},
	}
	for _, pair := range pairs {
		if !DataEqual(pair[0], pair[1]) {
			t.Fatalf("expected equal data: %T, %T", pair[0], pair[1])
		}
		if hashTokens(dataTokens(pair[0])) != hashTokens(dataTokens(pair[1])) {
			t.Fatal("equality/hash agreement failed")
		}
	}
	if DataEqual([]any{1, 2}, []any{2, 1}) || DataEqual(1, "1") || DataEqual(cell, RefNew(7)) {
		t.Fatal("distinct data was equal")
	}
}

func TestValueMapDeepKeysUseNoRecursiveWalk(t *testing.T) {
	var left, right any = 0, 0
	for range 20000 {
		left = map[string]any{"next": left}
		right = map[string]any{"next": right}
	}
	table := MapNew[any, int](struct{}{})
	MapSet(table, left, 7)
	if MapGet(table, right, -1) != 7 {
		t.Fatal("depth-20000 structural key did not retrieve 7")
	}
}

func TestValueMapHashCollisionDoesNotImplyEquality(t *testing.T) {
	table := MapNew[int, string](struct{}{})
	query := dataTokens(2)
	table.buckets[hashTokens(query)] = []mapEntry[string]{{key: dataTokens(1), value: "wrong"}}
	if MapHas(table, 2) || MapGet(table, 2, "absent") != "absent" {
		t.Fatal("hash collision retrieved a different key")
	}
	MapSet(table, 2, "found")
	if MapGet(table, 2, "absent") != "found" {
		t.Fatal("collision bucket did not retain its distinct key")
	}
}

func TestValueMapRejectsUnsupportedKeys(t *testing.T) {
	cycle := map[string]any{}
	cycle["self"] = cycle
	for _, tc := range []struct {
		name string
		key  any
		want string
	}{
		{"function", func() {}, "map key must be data or a Ref"},
		{"raw cycle", cycle, "data cycle must pass through a Ref"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			defer func() {
				if got := recover(); got != tc.want {
					t.Fatalf("panic=%v, want %q", got, tc.want)
				}
			}()
			MapSet(MapNew[any, int](struct{}{}), tc.key, 7)
		})
	}
}

func BenchmarkValueMapLookup(b *testing.B) {
	for _, count := range []int{100, 20000} {
		b.Run(fmt.Sprint(count), func(b *testing.B) {
			table := MapNew[int, int](struct{}{})
			for i := range count {
				MapSet(table, i, i)
			}
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				if MapGet(table, count-1, -1) != count-1 {
					b.Fatal("lookup lost its value")
				}
			}
		})
	}
}

type taggedFailure struct{ why string }
type otherTaggedFailure struct{ why string }

func (taggedFailure) Tag() string      { panic("equality must not call Tag") }
func (otherTaggedFailure) Tag() string { panic("equality must not call Tag") }

func TestDataEqualErrorRecordsAndOpaqueReferences(t *testing.T) {
	if !DataEqual(taggedFailure{"same"}, taggedFailure{"same"}) || DataEqual(taggedFailure{"same"}, otherTaggedFailure{"same"}) {
		t.Fatal("tagged constructor identity lost or equality called Tag")
	}
	type failure struct {
		why  string
		cell *Ref[int]
	}
	cell := RefNew(7)
	left, right := failure{"same", cell}, failure{"same", cell}
	if !DataEqual(left, right) || DataEqual(left, failure{"same", RefNew(7)}) || DataEqual(left, failure{"different", cell}) {
		t.Fatal("private error fields lost structural data or Ref identity")
	}
	table := MapNew[any, string](struct{}{})
	MapSet[any, string](table, taggedFailure{"same"}, "tagged")
	if MapGet[any, string](table, taggedFailure{"same"}, "absent") != "tagged" || MapHas[any, string](table, otherTaggedFailure{"same"}) {
		t.Fatal("tagged constructor identity differs in map keys")
	}
	MapSet[any, string](table, left, "record")
	if MapGet[any, string](table, right, "absent") != "record" {
		t.Fatal("map equality differs from DataEqual")
	}
	first, second := fmt.Errorf("same"), fmt.Errorf("same")
	if !DataEqual(first, first) || DataEqual(first, second) {
		t.Fatal("opaque errors lost reference identity")
	}
	MapSet[any, string](table, first, "opaque")
	if MapGet[any, string](table, first, "absent") != "opaque" || MapHas[any, string](table, second) {
		t.Fatal("opaque identity differs in map keys")
	}
}
