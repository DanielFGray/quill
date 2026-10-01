package runtime

import (
	"encoding/binary"
	"hash/fnv"
	"math"
	"reflect"
	"slices"
	"sort"
)

// DataEqual compares immutable data structurally, with Ref cells as identity
// leaves. It does not inspect a cell's contents or call user methods.
func DataEqual(left, right any) bool {
	return slices.Equal(dataTokens(left), dataTokens(right))
}

type dataToken struct {
	kind byte
	text string
	bits uint64
	cell any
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
	if v.CanInterface() {
		if cell, ok := v.Interface().(interface{ refIdentity() any }); ok {
			return dataToken{kind: 'r', cell: cell.refIdentity()}, true
		}
	}
	switch v.Kind() {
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
		encoder.tokens = append(encoder.tokens, dataToken{kind: 'o', bits: uint64(v.NumField())})
		fields := make([]int, v.NumField())
		for i := range fields {
			fields[i] = i
		}
		sort.Slice(fields, func(i, j int) bool { return v.Type().Field(fields[i]).Name < v.Type().Field(fields[j]).Name })
		for i := len(fields) - 1; i >= 0; i-- {
			field := fields[i]
			if !v.Type().Field(field).IsExported() {
				panic("map key has a private field")
			}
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

func hashTokens(tokens []dataToken) uint64 {
	hash := fnv.New64a()
	var buffer [8]byte
	for _, token := range tokens {
		hash.Write([]byte{token.kind})
		hash.Write([]byte(token.text))
		bits := token.bits
		if token.cell != nil {
			bits = uint64(reflect.ValueOf(token.cell).Pointer())
		}
		binary.LittleEndian.PutUint64(buffer[:], bits)
		hash.Write(buffer[:])
	}
	return hash.Sum64()
}
