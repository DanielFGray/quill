package checker

import (
	"regexp"
	"strconv"
	"strings"
	"unicode/utf16"
)

// The kernels a closed evaluation runs. Each reads the JavaScript the emitter writes for it
// (internal/emit/kernels.go, design.md#core-kernels), so the value computed here is the
// value the checked build computes. A call that leaves an input out of what the kernel
// declares (a negative count, a non-numeral given to `fromNumeral`) ends the run, as does a
// kernel not listed.

// numeral is what `Int.isNumeral` tests before it checks the safe-integer range.
var numeral = regexp.MustCompile(`^-?[0-9]+$`)

func (r *closedRun) kernel(name string, a []closedValue) closedValue {
	r.spend(len(a))
	want := func(n int) {
		if len(a) != n {
			r.stuck("kernel arity")
		}
	}
	switch name {
	case "String.length":
		want(1)
		// A lone surrogate reads as U+FFFD, one rune and one unit, so length is exact.
		return int64(len(utf16.Encode([]rune(r.text(a[0])))))
	case "String.contains":
		want(2)
		return strings.Contains(r.plain(a[0]), r.plain(a[1]))
	case "String.startsWith":
		want(2)
		return strings.HasPrefix(r.plain(a[0]), r.plain(a[1]))
	case "String.take":
		want(2)
		units, n := r.units(a[0]), r.count(a[1])
		return r.fromUnits(units[:min(n, len(units))])
	case "String.drop":
		want(2)
		units, n := r.units(a[0]), r.count(a[1])
		return r.fromUnits(units[min(n, len(units)):])
	case "String.dropEnd":
		want(2)
		units, n := r.units(a[0]), r.count(a[1])
		return r.fromUnits(units[:max(len(units)-n, 0)])
	case "String.split":
		want(2)
		text, separator := r.plain(a[0]), r.plain(a[1])
		if separator == "" {
			r.stuck("split by the empty string")
		}
		parts := strings.Split(text, separator)
		items := make([]closedValue, len(parts))
		for i, part := range parts {
			items[i] = part
		}
		r.allocate(len(text) + len(items))
		return &closedArray{items: items}
	case "String.join":
		want(2)
		parts := r.array(a[0]).items
		texts := make([]string, len(parts))
		for i, part := range parts {
			texts[i] = r.plain(part)
		}
		joined := strings.Join(texts, r.plain(a[1]))
		r.allocate(len(joined))
		return joined
	case "Int.max":
		want(2)
		return max(r.integer(a[0]), r.integer(a[1]))
	case "Int.min":
		want(2)
		return min(r.integer(a[0]), r.integer(a[1]))
	case "Int.toString":
		want(1)
		return strconv.FormatInt(r.integer(a[0]), 10)
	case "Int.isNumeral":
		want(1)
		_, ok := r.numeral(a[0])
		return ok
	case "Int.fromNumeral":
		want(1)
		value, ok := r.numeral(a[0])
		if !ok {
			r.stuck("fromNumeral of a non-numeral")
		}
		return value
	case "Int.parse":
		want(1)
		if value, ok := r.numeral(a[0]); ok {
			return &closedCon{name: "Some", fields: map[string]closedValue{"value": value}}
		}
		return &closedCon{name: "None", fields: map[string]closedValue{}}
	case "Array.length":
		want(1)
		return int64(len(r.array(a[0]).items))
	case "Array.at":
		want(2)
		items, i := r.array(a[0]).items, r.integer(a[1])
		if i < 0 || i >= int64(len(items)) {
			r.stuck("Array.at out of range")
		}
		return items[i]
	case "Array.get":
		want(2)
		items, i := r.array(a[0]).items, r.integer(a[1])
		if i < 0 || i >= int64(len(items)) {
			return &closedCon{name: "None", fields: map[string]closedValue{}}
		}
		return &closedCon{name: "Some", fields: map[string]closedValue{"value": items[i]}}
	case "Array.fold":
		want(3)
		accumulator := a[1]
		for _, item := range r.array(a[0]).items {
			accumulator = r.apply(r.function(a[2]), []closedValue{accumulator, item})
		}
		return accumulator
	case "Array.any", "Array.all":
		want(2)
		wanted := name == "Array.any"
		for _, item := range r.array(a[0]).items {
			if r.boolean(r.apply(r.function(a[1]), []closedValue{item})) == wanted {
				return wanted
			}
		}
		return !wanted
	case "Array.filter":
		want(2)
		var kept []closedValue
		for _, item := range r.array(a[0]).items {
			if r.boolean(r.apply(r.function(a[1]), []closedValue{item})) {
				kept = append(kept, item)
			}
		}
		r.allocate(len(kept))
		return &closedArray{items: kept}
	case "Option.getOrElse":
		want(2)
		if some, ok := r.option(a[0]); ok {
			return some
		}
		return a[1]
	case "Option.map":
		want(2)
		if some, ok := r.option(a[0]); ok {
			mapped := r.apply(r.function(a[1]), []closedValue{some})
			return &closedCon{name: "Some", fields: map[string]closedValue{"value": mapped}}
		}
		return a[0]
	case "Option.andThen":
		want(2)
		if some, ok := r.option(a[0]); ok {
			return r.apply(r.function(a[1]), []closedValue{some})
		}
		return a[0]
	}
	r.stuck("kernel " + name)
	return nil
}

func (r *closedRun) function(v closedValue) *closedFn {
	fn, ok := v.(*closedFn)
	if !ok {
		r.stuck("not a function")
	}
	return fn
}

// option reads an Option value: its payload when it is Some.
func (r *closedRun) option(v closedValue) (closedValue, bool) {
	con, ok := v.(*closedCon)
	if !ok {
		r.stuck("not an Option")
	}
	switch con.name {
	case "Some":
		return con.fields["value"], true
	case "None":
		return nil, false
	}
	r.stuck("not an Option")
	return nil, false
}

// count reads a count the kernels demand be non-negative.
func (r *closedRun) count(v closedValue) int {
	n := r.integer(v)
	if n < 0 {
		r.stuck("negative count")
	}
	return int(min(n, 1<<31))
}

// plain reads a string whose UTF-16 form the evaluator knows exactly: one with no U+FFFD,
// which is what a lone surrogate decodes to. A literal that holds the real U+FFFD ends the
// run too, since the two cannot be told apart.
func (r *closedRun) plain(v closedValue) string {
	s := r.text(v)
	if strings.ContainsRune(s, '�') {
		r.stuck("lone surrogate")
	}
	return s
}

func (r *closedRun) units(v closedValue) []uint16 {
	return utf16.Encode([]rune(r.plain(v)))
}

// fromUnits writes code units back as a string. A cut through a surrogate pair leaves a
// lone surrogate in JavaScript, which a Go string cannot hold, so it ends the run.
func (r *closedRun) fromUnits(units []uint16) closedValue {
	runes := utf16.Decode(units)
	for _, rr := range runes {
		if rr == '�' {
			r.stuck("cut surrogate pair")
		}
	}
	r.allocate(len(units))
	return string(runes)
}

// numeral reads a string as `Int.isNumeral` and `Int.fromNumeral` do: an optional minus, ASCII
// digits, and a value in the safe-integer range. "-0" is a numeral that JavaScript reads as
// negative zero, which no int may be, so it ends the run.
func (r *closedRun) numeral(v closedValue) (int64, bool) {
	s := r.text(v)
	if !numeral.MatchString(s) {
		return 0, false
	}
	value, err := strconv.ParseInt(s, 10, 64)
	if err != nil || value > safeInt || value < -safeInt {
		return 0, false
	}
	if value == 0 && s[0] == '-' {
		r.stuck("negative zero")
	}
	return value, true
}
