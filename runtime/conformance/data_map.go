package conformance

import (
	"fmt"

	"quill/internal/runtime"
)

func (b *builder) dataMap(n Node) runtime.Effect[any, corpusError] {
	operation, err := need(n.Name, n.Tag, "name")
	if err != nil {
		return b.broken(err)
	}
	depth := 0
	if n.Depth != nil {
		depth = *n.Depth
	}
	result, err := dataMapResult(operation, depth)
	if err != nil {
		return b.broken(err)
	}
	return runtime.Succeed[any, corpusError](result)
}

func dataMapResult(operation string, depth int) (bool, error) {
	table := runtime.MapNew[any, int](struct{}{})
	switch operation {
	case "structural":
		var key any = map[string]any{"tag": "Key", "left": 1, "right": "x"}
		var equal any = map[string]any{"right": "x", "left": 1, "tag": "Key"}
		var other any = map[string]any{"tag": "Key", "left": 2, "right": "x"}
		absent := !runtime.MapHas(table, key) && runtime.MapGet(table, key, -1) == -1
		runtime.MapSet(table, key, 7)
		found := runtime.MapHas(table, equal) && runtime.MapGet(table, equal, -1) == 7
		runtime.MapSet(table, equal, 9)
		return absent && found && runtime.MapGet(table, key, -1) == 9 && !runtime.MapHas(table, other) && runtime.DataEqual(key, equal) && !runtime.DataEqual(key, other), nil
	case "ref-identity", "cyclic-ref":
		cell := runtime.RefNew[any](1)
		var key any = map[string]any{"cell": cell}
		if operation == "cyclic-ref" {
			runtime.RefSet(cell, key)
		}
		runtime.MapSet(table, key, 7)
		runtime.RefSet[any](cell, 2)
		var equal any = map[string]any{"cell": cell}
		var other any = map[string]any{"cell": runtime.RefNew[any](2)}
		return runtime.DataEqual(key, equal) && !runtime.DataEqual(key, other) && runtime.MapGet(table, equal, -1) == 7 && !runtime.MapHas(table, other), nil
	case "deep":
		var left, right any = 0, 0
		for range depth {
			left = map[string]any{"next": left}
			right = map[string]any{"next": right}
		}
		runtime.MapSet(table, left, 7)
		return runtime.MapGet(table, right, -1) == 7 && !runtime.MapHas(table, any(-1)), nil
	default:
		return false, fmt.Errorf("unknown dataMap operation %q", operation)
	}
}
