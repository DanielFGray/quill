package runtime

import (
	"encoding/binary"
	"hash/fnv"
	"math"
	"reflect"
	"slices"
	"sort"
)

// DataEqual compares immutable records structurally, including private fields,
// with references (including Ref cells) as identity leaves. Tagged record types
// remain distinct without calling their methods. It never reads a cell's contents
// or invokes user code; Map keys and Cause deduplication share this equality.
func DataEqual(left, right any) bool {
	return equalDataTokens(dataTokens(left), dataTokens(right))
}

type dataToken struct {
	kind      byte
	text      string
	bits      uint64
	keepAlive reflect.Value
}

type dataWork struct {
	value reflect.Value
	token *dataToken
	leave uintptr
}

func dataTokens(value any) []dataToken {
	encoder := dataEncoder{work: []dataWork{{value: reflect.ValueOf(value)}}, active: map[uintptr]bool{}}
	for len(encoder.work) > 0 {
		item := encoder.work[len(encoder.work)-1]
		encoder.work = encoder.work[:len(encoder.work)-1]
		if item.leave != 0 {
			delete(encoder.active, item.leave)
			continue
		}
		if item.token != nil {
			encoder.tokens = append(encoder.tokens, *item.token)
			continue
		}
		v := item.value
		for v.IsValid() && v.Kind() == reflect.Interface {
			v = v.Elem()
		}
		if token, scalar := scalarData(v); scalar {
			encoder.tokens = append(encoder.tokens, token)
		} else {
			encoder.composite(v)
		}
	}
	return encoder.tokens
}

type dataEncoder struct {
	tokens []dataToken
	work   []dataWork
	active map[uintptr]bool
}

func scalarData(v reflect.Value) (dataToken, bool) {
	if !v.IsValid() || v.Type() == reflect.TypeOf(struct{}{}) {
		return dataToken{kind: 'u'}, true
	}
	switch v.Kind() {
	case reflect.Pointer, reflect.Chan, reflect.UnsafePointer:
		return dataToken{kind: 'r', text: v.Type().String(), bits: uint64(v.Pointer()), keepAlive: v}, true
	case reflect.Bool:
		bits := uint64(0)
		if v.Bool() {
			bits = 1
		}
		return dataToken{kind: 'b', bits: bits}, true
	case reflect.String:
		return dataToken{kind: 's', text: v.String()}, true
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return numberToken(float64(v.Int())), true
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return numberToken(float64(v.Uint())), true
	case reflect.Float32, reflect.Float64:
		return numberToken(v.Float()), true
	default:
		return dataToken{}, false
	}
}

func (encoder *dataEncoder) composite(v reflect.Value) {
	switch v.Kind() {
	case reflect.Struct:
		token := dataToken{kind: 'o', bits: uint64(v.NumField())}
		if v.Type().Implements(reflect.TypeFor[Tagged]()) {
			token.text = v.Type().String()
		}
		encoder.tokens = append(encoder.tokens, token)
		fields := make([]int, v.NumField())
		for i := range fields {
			fields[i] = i
		}
		sort.Slice(fields, func(i, j int) bool { return v.Type().Field(fields[i]).Name < v.Type().Field(fields[j]).Name })
		for i := len(fields) - 1; i >= 0; i-- {
			field := fields[i]
			name := dataToken{kind: 'f', text: v.Type().Field(field).Name}
			encoder.work = append(encoder.work, dataWork{value: v.Field(field)}, dataWork{token: &name})
		}
	case reflect.Map:
		if v.Type().Key().Kind() != reflect.String {
			panic("map key object must have string fields")
		}
		encoder.enter(v.Pointer())
		encoder.tokens = append(encoder.tokens, dataToken{kind: 'o', bits: uint64(v.Len())})
		keys := v.MapKeys()
		sort.Slice(keys, func(i, j int) bool { return keys[i].String() < keys[j].String() })
		for i := len(keys) - 1; i >= 0; i-- {
			name := dataToken{kind: 'f', text: keys[i].String()}
			encoder.work = append(encoder.work, dataWork{value: v.MapIndex(keys[i])}, dataWork{token: &name})
		}
	case reflect.Array, reflect.Slice:
		if v.Kind() == reflect.Slice {
			encoder.enter(v.Pointer())
		}
		encoder.tokens = append(encoder.tokens, dataToken{kind: 'a', bits: uint64(v.Len())})
		for i := v.Len() - 1; i >= 0; i-- {
			encoder.work = append(encoder.work, dataWork{value: v.Index(i)})
		}
	default:
		panic("map key must be data or a Ref")
	}
}

func (encoder *dataEncoder) enter(address uintptr) {
	if address == 0 {
		return
	}
	if encoder.active[address] {
		panic("data cycle must pass through a Ref")
	}
	encoder.active[address] = true
	encoder.work = append(encoder.work, dataWork{leave: address})
}

func numberToken(value float64) dataToken {
	if value == 0 {
		value = 0
	}
	bits := math.Float64bits(value)
	if math.IsNaN(value) {
		bits = 0x7ff8000000000000
	}
	return dataToken{kind: 'n', bits: bits}
}

// equalDataTokens compares the canonical fields; keepAlive retains reference
// leaves so a map key's address cannot be recycled while its token is stored.
func equalDataTokens(left, right []dataToken) bool {
	return slices.EqualFunc(left, right, func(a, b dataToken) bool { return a.kind == b.kind && a.text == b.text && a.bits == b.bits })
}

func hashTokens(tokens []dataToken) uint64 {
	hash := fnv.New64a()
	var buffer [8]byte
	for _, token := range tokens {
		hash.Write([]byte{token.kind})
		hash.Write([]byte(token.text))
		binary.LittleEndian.PutUint64(buffer[:], token.bits)
		hash.Write(buffer[:])
	}
	return hash.Sum64()
}
