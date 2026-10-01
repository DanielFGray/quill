package runtime

import "slices"

// ValueMap stores typed data keys. Hash collisions are resolved by the same
// structural equality used by DataEqual; cells remain identity leaves.
type ValueMap[K, V any] struct {
	buckets map[uint64][]mapEntry[V]
}

func MapNew[K, V any](struct{}) *ValueMap[K, V] {
	return &ValueMap[K, V]{buckets: make(map[uint64][]mapEntry[V])}
}

func MapHas[K, V any](table *ValueMap[K, V], key K) bool {
	_, found := mapFind(table, key)
	return found
}

// MapGet returns fallback only when key is absent; a stored zero value is present.
func MapGet[K, V any](table *ValueMap[K, V], key K, fallback V) V {
	if value, found := mapFind(table, key); found {
		return value
	}
	return fallback
}

func MapSet[K, V any](table *ValueMap[K, V], key K, value V) struct{} {
	tokens := dataTokens(key)
	hash := hashTokens(tokens)
	entries := table.buckets[hash]
	for i := range entries {
		if slices.Equal(entries[i].key, tokens) {
			entries[i].value = value
			return struct{}{}
		}
	}
	table.buckets[hash] = append(entries, mapEntry[V]{key: tokens, value: value})
	return struct{}{}
}

type mapEntry[V any] struct {
	key   []dataToken
	value V
}

func mapFind[K, V any](table *ValueMap[K, V], key K) (V, bool) {
	tokens := dataTokens(key)
	for _, entry := range table.buckets[hashTokens(tokens)] {
		if slices.Equal(entry.key, tokens) {
			return entry.value, true
		}
	}
	var zero V
	return zero, false
}
