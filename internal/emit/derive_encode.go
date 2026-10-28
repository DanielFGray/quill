package emit

import (
	"strconv"
	"strings"

	"quill/internal/checker"
	"quill/internal/types"
)

// encoding is the Encode visitor's result for one type. Each part is JavaScript text
// built from the expression of a value, so a derived encoder is one expression, with
// no binding for an intermediate value.
type encoding struct {
	// value is the encoded form of the value that the expression v stands for.
	value func(v string) string
	// field is the object entry that puts the encoded form under key. v stands for
	// the value. An Option writes no entry for None, so its field is a spread that
	// may be empty.
	field func(key, v string) string
	// identity says value returns v unchanged, so an array of these needs no copy.
	identity bool
}

// encoder is the Encode visitor. It writes each shape in its wire form: a record and
// an array as they are, a union with its tag, None with no key, and a named type
// through its own encoder.
type encoder struct {
	// fresh returns a name that no other binding in the module uses.
	fresh func(base string) string
	// dictionary returns the JavaScript name of the Encode dictionary of a declared
	// type. Its encoder is called by reference, so a recursive type does not unfold.
	dictionary func(t types.Type) string
}

func (en encoder) Primitive(types.Type) encoding {
	enc := plainEncoding(func(v string) string { return v })
	enc.identity = true
	return enc
}

func (en encoder) Record(fields []Field[encoding]) encoding {
	return plainEncoding(func(v string) string {
		return objectLiteral(fieldEntries(fields, v))
	})
}

// Union writes each constructor's tag and payload fields in one object. The last
// constructor is the fallback, because a checked value is one of the constructors.
func (en encoder) Union(constructors []Constructor[encoding]) encoding {
	return plainEncoding(func(v string) string {
		var b strings.Builder
		last := len(constructors) - 1
		for i, constructor := range constructors {
			entries := append([]string{"_tag: " + strconv.Quote(constructor.Name)}, fieldEntries(constructor.Fields, v)...)
			literal := objectLiteral(entries)
			if i == last {
				b.WriteString(literal)
				break
			}
			b.WriteString(v + "._tag === " + strconv.Quote(constructor.Name) + " ? " + literal + " : ")
		}
		return b.String()
	})
}

func (en encoder) Array(element encoding) encoding {
	return plainEncoding(func(v string) string {
		if element.identity {
			return v
		}
		item := en.fresh("item")
		return v + ".map((" + item + ") => " + arrowBody(element.value(item)) + ")"
	})
}

// Option is the prelude's Some and None. Some encodes its value. None encodes to
// null where it is a value, and as an absent key where it is a field.
func (en encoder) Option(element encoding) encoding {
	some := func(v string) string { return element.value(v + ".value") }
	return encoding{
		value: func(v string) string {
			return "(" + v + "._tag === \"Some\" ? " + some(v) + " : null)"
		},
		field: func(key, v string) string {
			return "..." + "(" + v + "._tag === \"Some\" ? " + objectLiteral([]string{key + ": " + some(v)}) + " : {})"
		},
	}
}

// Refinement encodes as its base: the refined value is the base value.
func (en encoder) Refinement(_ types.Type, base encoding) encoding {
	return base
}

func (en encoder) Named(t types.Type) encoding {
	dictionary := en.dictionary(t)
	return plainEncoding(func(v string) string {
		return dictionary + ".encode(" + v + ")"
	})
}

// plainEncoding is an encoding whose field is an ordinary entry, keyed by the name.
func plainEncoding(value func(v string) string) encoding {
	return encoding{
		value: value,
		field: func(key, v string) string { return key + ": " + value(v) },
	}
}

// fieldEntries writes the entry of each field of an object whose value is v.
func fieldEntries(fields []Field[encoding], v string) []string {
	entries := make([]string, len(fields))
	for i, field := range fields {
		entries[i] = field.Value.field(field.Name, v+"."+field.Name)
	}
	return entries
}

// emitDerivedEncode writes the Encode dictionary of a derived type as one encoder
// function, which the dictionary holds. A StringLiteral type is a string at run time,
// and the string is already its wire form.
func (e *emitter) emitDerivedEncode(implementation checker.CheckedImplementation, name string) {
	refuseGenericDerivation(implementation)
	param := e.fresh("value")
	body := param
	if implementation.Derived.Representation != checker.StringLiteral {
		visitor := encoder{fresh: e.fresh, dictionary: func(t types.Type) string {
			return e.derivedDictionary(checker.PreludeEncodeDeclID, t)
		}}
		body = Walk[encoding](implementation.Derived.Shape, visitor).value(param)
	}
	encode := e.fresh("encode")
	e.f("const %s = (%s) => (%s);\n", encode, param, body)
	e.f("const %s = { encode: %s };\n", name, encode)
	e.f("export { %s as %s };\n", name, dictionaryExportName(implementation.Module, implementation.Key))
}

// derivedNamedTypes lists the declared types a derived shape names, in any order.
// The initializer order uses them: a derived body calls their dictionaries, so those
// must be defined first when a module calls the body while it initialises.
func derivedNamedTypes(t types.Type) []types.Type {
	s := types.Describe(t)
	var named []types.Type
	switch s.Shape {
	case types.ShapeNamed:
		named = append(named, t)
	case types.ShapeRecord:
		for _, field := range s.Fields {
			named = append(named, derivedNamedTypes(field.Type)...)
		}
	case types.ShapeUnion:
		for _, constructor := range s.Cases {
			for _, field := range constructor.Fields {
				named = append(named, derivedNamedTypes(field.Type)...)
			}
		}
	case types.ShapeArray, types.ShapeOption, types.ShapeRefinement:
		named = append(named, derivedNamedTypes(s.Inner)...)
	}
	return named
}
