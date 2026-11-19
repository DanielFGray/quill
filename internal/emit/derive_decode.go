package emit

import (
	"strconv"
	"strings"

	"quill/internal/checker"
	"quill/internal/types"
)

// decoding is the Decode visitor's result for one type. Each part is JavaScript text over
// the expression of a value, so a derived decoder is a few expressions and no binding
// for an intermediate value.
type decoding struct {
	// check is a boolean expression: the value is a valid instance of the type.
	// Structural checks do not build fields. A record refinement or custom
	// dictionary may allocate while checking its value.
	check func(v string) string
	// build is the decoded value. It is evaluated only where check holds.
	build func(v string) string
	// collect is an array expression with a DecodeFailure for each failing path under the
	// value v, at path. It is empty where check holds.
	collect func(v, path string) string
	// identity says build returns v unchanged, so an array of these needs no copy,
	// except where negZero holds.
	identity bool
	// negZero, when set, is a boolean expression: v is an int -0, which build
	// turns into +0 (an int is never -0). An array of identity elements copies
	// only when some element satisfies it.
	negZero func(v string) string
}

// decoder is the Decode visitor. It writes each shape as a check, a build and a collect.
type decoder struct {
	// fresh returns a name that no other binding in the module uses.
	fresh func(base string) string
	// dictionary returns the JavaScript name of the Decode dictionary of a declared type.
	// Its parts are called by reference, so a recursive type does not unfold.
	dictionary func(t types.Type) string
	// refinement returns the declaration of a named refined type and the JavaScript name
	// of its namespace, which holds its predicate.
	refinement func(named types.Named) (checker.Refinement, string)
	// predicate renders an inline refinement's test with the binder bound to a
	// JavaScript expression of the built base value, as an operand of the position
	// whose precedence is enclosing.
	predicate func(inline types.Where, inlineBase types.Type, value string, enclosing int) string
}

func (de decoder) Primitive(t types.Type) decoding {
	switch {
	case types.Equal(t, types.Int):
		// JSON reads "-0" as -0, and an int is never -0, so the built value adds a zero.
		decoded := leafDecoding("int", func(v string) string { return "Number.isSafeInteger(" + v + ")" })
		decoded.build = func(v string) string { return "(" + v + " + 0)" }
		decoded.negZero = func(v string) string { return "Object.is(" + v + ", -0)" }
		return decoded
	case types.Equal(t, types.Float):
		return leafDecoding("float", func(v string) string { return "Number.isFinite(" + v + ")" })
	case types.Equal(t, types.String):
		return leafDecoding("string", func(v string) string { return "typeof " + v + " === \"string\"" })
	case types.Equal(t, types.Bool):
		return leafDecoding("bool", func(v string) string { return "typeof " + v + " === \"boolean\"" })
	case types.Equal(t, types.Unit):
		return leafDecoding("unit", func(v string) string { return v + " === null" })
	}
	refuse("derive: Decode has no wire form for %s", types.Print(t))
	return decoding{}
}

func (de decoder) Record(fields []Field[decoding]) decoding {
	return decoding{
		check: func(v string) string {
			conditions := []string{objectTest(v)}
			for _, field := range fields {
				conditions = append(conditions, field.Value.check(fieldRead(v, field.Name)))
			}
			return "(" + strings.Join(conditions, " && ") + ")"
		},
		build: func(v string) string {
			return objectLiteral(fieldBuilds(fields, v))
		},
		collect: func(v, path string) string {
			return "(" + objectTest(v) + " ? [" + strings.Join(fieldCollects(fields, v, path), ", ") + "] : " + failure(path, "object", v) + ")"
		},
	}
}

// Union decodes by the tag. The check and the build test each constructor's tag in
// turn. The collect also names the expected tags, when no constructor matches.
func (de decoder) Union(constructors []Constructor[decoding]) decoding {
	return decoding{
		check: func(v string) string {
			chain := "false"
			for i := len(constructors) - 1; i >= 0; i-- {
				constructor := constructors[i]
				chain = v + "._tag === " + strconv.Quote(constructor.Name) + " ? " + payloadCheck(constructor.Fields, v) + " : " + chain
			}
			return "(" + taggedTest(v) + " && (" + chain + "))"
		},
		build: func(v string) string {
			var b strings.Builder
			last := len(constructors) - 1
			for i, constructor := range constructors {
				entries := append([]string{"_tag: " + strconv.Quote(constructor.Name)}, fieldBuilds(constructor.Fields, v)...)
				literal := objectLiteral(entries)
				if i == last {
					// A checked value is one of the constructors, so the last one needs no test.
					b.WriteString(literal)
					break
				}
				b.WriteString(v + "._tag === " + strconv.Quote(constructor.Name) + " ? " + literal + " : ")
			}
			return "(" + b.String() + ")"
		},
		collect: func(v, path string) string {
			var b strings.Builder
			b.WriteString("(!(" + taggedTest(v) + ") ? " + failure(path, "object", v) + " : ")
			names := make([]string, len(constructors))
			for i, constructor := range constructors {
				names[i] = strconv.Quote(constructor.Name)
				b.WriteString(v + "._tag === " + names[i] + " ? [" + strings.Join(fieldCollects(constructor.Fields, v, path), ", ") + "] : ")
			}
			b.WriteString(failure(path, "one of "+strings.Join(names, ", "), v+"._tag") + ")")
			return b.String()
		},
	}
}

func (de decoder) Array(element decoding) decoding {
	return decoding{
		check: func(v string) string {
			item := de.fresh("item")
			return "(Array.isArray(" + v + ") && " + v + ".every((" + item + ") => (" + element.check(item) + ")))"
		},
		build: func(v string) string {
			item := de.fresh("item")
			if element.identity && element.negZero == nil {
				return v
			}
			if element.identity {
				return "(" + v + ".some((" + item + ") => " + element.negZero(item) + ") ? " + v + ".map((" + item + ") => (" + element.build(item) + ")) : " + v + ")"
			}
			return v + ".map((" + item + ") => (" + element.build(item) + "))"
		},
		collect: func(v, path string) string {
			item, index := de.fresh("item"), de.fresh("index")
			return "(!Array.isArray(" + v + ") ? " + failure(path, "array", v) + " : " +
				v + ".flatMap((" + item + ", " + index + ") => (" + element.collect(item, indexPath(path, index)) + ")))"
		},
	}
}

// Option reads an absent key, undefined and null as None, which is how Encode writes
// None in a field. Any other value is Some of its element.
func (de decoder) Option(element decoding) decoding {
	return decoding{
		check: func(v string) string {
			return "(" + v + " == null || (" + element.check(v) + "))"
		},
		build: func(v string) string {
			return "(" + v + " == null ? { _tag: \"None\" } : " +
				objectLiteral([]string{"_tag: \"Some\"", "value: " + element.build(v)}) + ")"
		},
		collect: func(v, path string) string {
			return "(" + v + " == null ? [] : " + element.collect(v, path) + ")"
		},
	}
}

// Refinement decodes a refined type, named or inline. A value is valid when its base is
// valid and the predicate holds. The predicate reads the built base, which is the value
// the refined type holds at run time, and runs only after the base check, so it never
// sees a value of the wrong base type. A named type calls its holds; an inline predicate
// is rendered in place with the binder bound to that built base.
//
// This is the one place the compiler mints a refined value from a runtime check. A value
// that reaches a refined type from outside enters only here, so a decoder never states a
// fact its predicate does not hold.
func (de decoder) Refinement(t types.Type, base decoding) decoding {
	// holds takes the precedence of the position it fills, since the inline predicate
	// may need parentheses there.
	var holds func(v string, enclosing int) string
	var expected string
	if refined, _, ok := types.NamedOuter(t); ok {
		ref, namespace := de.refinement(refined)
		holds = func(v string, _ int) string {
			return namespace + ".holds(" + base.build(v) + ")"
		}
		expected = refined.Name + " (" + ref.Text + ")"
	} else if refined, refinedBase, ok := types.WhereOuter(t); ok {
		holds = func(v string, enclosing int) string {
			return de.predicate(refined, refinedBase, base.build(v), enclosing)
		}
		expected = inlineBaseAsWritten(refinedBase) + " (" + types.PredicateString(refined.Predicate, nil) + ")"
	} else {
		refuse("derive: Decode of a refinement met %T, which is neither named nor inline", t)
	}
	return decoding{
		check: func(v string) string { return "(" + base.check(v) + " && " + holds(v, precAnd) + ")" },
		build: base.build,
		collect: func(v, path string) string {
			return "(" + base.check(v) + " ? (" + holds(v, precConditional) + " ? [] : " + failure(path, expected, v) + ") : " + base.collect(v, path) + ")"
		},
		identity: base.identity,
		negZero:  base.negZero,
	}
}

func (de decoder) Named(t types.Type) decoding {
	dictionary := de.dictionary(t)
	return decoding{
		check: func(v string) string { return dictionary + ".check(" + v + ")" },
		build: func(v string) string { return dictionary + ".build(" + v + ")" },
		collect: func(v, path string) string {
			return dictionary + ".collect(" + v + ", " + path + ")"
		},
	}
}

// inlineBaseAsWritten renders an inline refinement's base in declaration order.
// types.Print sorts record labels, which is not the form the source wrote; a
// DecodeFailed expected text names the base as written.
func inlineBaseAsWritten(t types.Type) string {
	s := types.Describe(t)
	if s.Shape != types.ShapeRecord {
		return types.Print(t)
	}
	parts := make([]string, len(s.Fields))
	for i, field := range s.Fields {
		parts[i] = field.Label + ": " + inlineBaseAsWritten(field.Type)
	}
	return "{ " + strings.Join(parts, ", ") + " }"
}

// leafDecoding is a primitive: test is its check, and the value is its own decoded form.
func leafDecoding(expected string, test func(v string) string) decoding {
	return decoding{
		check: test,
		build: func(v string) string { return v },
		collect: func(v, path string) string {
			return "(" + test(v) + " ? [] : " + failure(path, expected, v) + ")"
		},
		identity: true,
	}
}

// enumerationDecoding is a type whose constructors carry no payload. Its value is the
// constructor's name at run time, so the check compares the string.
func enumerationDecoding(shape types.Type) decoding {
	var names []string
	for _, constructor := range types.Describe(shape).Cases {
		names = append(names, strconv.Quote(constructor.Label))
	}
	return leafDecoding("one of "+strings.Join(names, ", "), func(v string) string {
		tests := make([]string, len(names))
		for i, name := range names {
			tests[i] = v + " === " + name
		}
		return "(" + strings.Join(tests, " || ") + ")"
	})
}

// failure is the DecodeFailure of the value v at path. JSON.stringify gives the found form
// of a value, and String covers undefined, which has no JSON form.
func failure(path, expected, v string) string {
	found := "(JSON.stringify(" + v + ") ?? String(" + v + "))"
	return "[{ path: " + path + ", expected: " + strconv.Quote(expected) + ", found: " + found + " }]"
}

// objectTest is true for a record: a non-null object that is not an array.
func objectTest(v string) string {
	return "typeof " + v + " === \"object\" && " + v + " !== null && !Array.isArray(" + v + ")"
}

// taggedTest is true for a union value: a non-null object. The tag is tested after it.
func taggedTest(v string) string {
	return "typeof " + v + " === \"object\" && " + v + " !== null"
}

// payloadCheck is the check of a constructor's payload fields, read from the value itself.
// A constructor with no payload holds for any value that has its tag.
func payloadCheck(fields []Field[decoding], v string) string {
	if len(fields) == 0 {
		return "true"
	}
	conditions := make([]string, len(fields))
	for i, field := range fields {
		conditions[i] = field.Value.check(fieldRead(v, field.Name))
	}
	return "(" + strings.Join(conditions, " && ") + ")"
}

// fieldBuilds writes the entry of each field of the decoded object of v.
func fieldBuilds(fields []Field[decoding], v string) []string {
	entries := make([]string, len(fields))
	for i, field := range fields {
		entries[i] = field.Name + ": " + field.Value.build(fieldRead(v, field.Name))
	}
	return entries
}

// fieldCollects writes the failures of each field of v, spread into one array. A field's
// path extends the path of the value it is read from.
func fieldCollects(fields []Field[decoding], v, path string) []string {
	parts := make([]string, len(fields))
	for i, field := range fields {
		parts[i] = "..." + field.Value.collect(fieldRead(v, field.Name), keyPath(path, field.Name))
	}
	return parts
}

// fieldRead is the expression that reads field name of the decoded value v. A field
// named like a member of Object.prototype is read only when the value holds it as its
// own property: `v.constructor` on `{}` is the inherited Object function, not an absent
// key, and an absent Option field must decode to None. Other names cannot be inherited
// from a parsed value, so they keep the short form.
func fieldRead(v, name string) string {
	if objectMembers[name] {
		return "(Object.hasOwn(" + v + ", " + strconv.Quote(name) + ") ? " + v + "." + name + " : undefined)"
	}
	return v + "." + name
}

// objectMembers are the property names every JavaScript object inherits that a Quill
// field name can spell. A field name is a letter followed by letters and digits
// (grammar P3), so `__proto__` and the `__define*__` accessors cannot be field names.
var objectMembers = map[string]bool{
	"constructor": true, "hasOwnProperty": true, "isPrototypeOf": true, "propertyIsEnumerable": true,
	"toLocaleString": true, "toString": true, "valueOf": true,
}

// keyPath is the path of a field of the value at path.
func keyPath(path, key string) string {
	return path + " + " + strconv.Quote("."+key)
}

// indexPath is the path of an element of the array at path. index is a JavaScript name.
func indexPath(path, index string) string {
	return path + " + \"[\" + " + index + " + \"]\""
}

// emitDerivedDecode writes the Decode dictionary of a derived type. decode runs the fast
// path, and on failure the collecting path. check, build and collect are the parts a type
// that names this one calls, so they are on the dictionary too.
func (e *emitter) emitDerivedDecode(implementation checker.CheckedImplementation, name string) {
	refuseGenericDerivation(implementation)
	var body decoding
	if implementation.Derived.Representation == types.StringLiteral {
		body = enumerationDecoding(implementation.Derived.Shape)
	} else {
		visitor := decoder{fresh: e.fresh, dictionary: func(t types.Type) string {
			return e.derivedDictionary(checker.PreludeDecodeDeclID, t)
		}, refinement: func(named types.Named) (checker.Refinement, string) {
			ref, namespace, known := e.refinedNamespace(named)
			if !known {
				refuse("derive: refined type %s is neither declared nor imported here, so its predicate is not emitted", named.Name)
			}
			return ref, namespace
		}, predicate: func(inline types.Where, inlineBase types.Type, value string, enclosing int) string {
			// A decoder mints a refined value from this test, so every conjunct must run.
			if checker.NamesBodilessFact(e.bodilessFacts, inline.Predicate) {
				refuse("derive: the refinement %s names a fact with no body, which a decoder cannot test", types.PredicateString(inline.Predicate, nil))
			}
			clause, found := e.inlineTests[checker.SiteOf(inline, inlineBase, nil)]
			if !found {
				refuse("derive: the checker holds no typed test of the refinement %s", types.PredicateString(inline.Predicate, nil))
			}
			text, prec := e.lowerTest(clause.Test, clause.Params, []string{value}, "derive")
			return e.parenthesizeOperand(text, prec, enclosing, true)
		}}
		body = Walk[decoding](implementation.Derived.Shape, visitor)
	}
	value, path := e.fresh("value"), e.fresh("path")
	check, build, collect := e.fresh("check"), e.fresh("build"), e.fresh("collect")
	e.f("const %s = (%s) => (%s);\n", check, value, body.check(value))
	e.f("const %s = (%s) => (%s);\n", build, value, body.build(value))
	e.f("const %s = (%s, %s) => (%s);\n", collect, value, path, body.collect(value, path))
	decodeValue, decode := e.fresh("value"), e.fresh("decode")
	e.f("const %s = (%s) => (%s(%s) ? { _tag: \"Ok\", value: %s(%s) } : { _tag: \"Err\", cause: { failures: %s(%s, \"$\") } });\n",
		decode, decodeValue, check, decodeValue, build, decodeValue, collect, decodeValue)
	e.f("const %s = { decode: %s, check: %s, build: %s, collect: %s };\n", name, decode, check, build, collect)
	e.f("export { %s as %s };\n", name, dictionaryExportName(implementation.Module, implementation.Key))
}

// writeDecodeAdapters writes check, build and collect for a hand-written Decode dictionary,
// over its decode. A written decoder reports its failures from the root path "$", and
// collect re-roots them at the path of the value it decodes.
func (e *emitter) writeDecodeAdapters(name string) {
	value, path := e.fresh("value"), e.fresh("path")
	result, reason := e.fresh("result"), e.fresh("failure")
	e.f(" check: (%s) => (%s.decode(%s)._tag === \"Ok\"),", value, name, value)
	e.f(" build: (%s) => (%s.decode(%s).value),", value, name, value)
	e.f(" collect: (%s, %s) => ((%s) => (%s._tag === \"Ok\" ? [] : %s.cause.failures.map((%s) => ({ path: %s + %s.path.slice(1), expected: %s.expected, found: %s.found }))))(%s.decode(%s)),",
		value, path, result, result, result, reason, path, reason, reason, reason, name, value)
}
