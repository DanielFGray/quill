package syntax

import (
	_ "embed"
	"sync"

	"quill/internal/types"
)

//go:embed core.quill
var coreSource string

const preludeSource = `pub type Option<a> = | None | Some { value: a }

pub type Result<e, a> = | Err { cause: e } | Ok { value: a }

implement Functor<Option> {
  map = (f, option) -> match option {
    None -> None,
    Some { value } -> Some { value: f(value) }
  }
}

implement Monad<Option> {
  of = value -> Some { value },
  flatMap = (f, option) -> match option {
    None -> None,
    Some { value } -> f(value)
  }
}

implement Functor<Result<e>> {
  map = (f, result) -> match result {
    Err { cause } -> Err { cause },
    Ok { value } -> Ok { value: f(value) }
  }
}

implement Monad<Result<e>> {
  of = value -> Ok { value },
  flatMap = (f, result) -> match result {
    Err { cause } -> Err { cause },
    Ok { value } -> f(value)
  }
}

implement Functor<Array> {
  map = (f, values) -> Array.map(values, f)
}

implement Functor<Effect<requirements, errors>> {
  map = (f, effect) -> do {
    value <- effect,
    ok(f(value))
  }
}

implement Monad<Effect<requirements, errors>> {
  of = value -> ok(value),
  flatMap = (f, effect) -> do {
    value <- effect,
    f(value)
  }
}

pub type DecodeFailure = | FailedAt { path: string, expected: string, found: string }

pub type DecodeError = | DecodeFailed { failures: Array<DecodeFailure> }

pub protocol Decode<a> { decode: Unknown -> Result<DecodeError, a> }
pub protocol Encode<a> { encode: a -> Unknown }

implement Div<string, string, Array<string>> {
  fact divisible(x, y) = true,
  div = (x, y) -> String.split(x, y)
}

implement Mul<b -> c, a -> b, a -> c> {
  mul = (f, g) -> x -> f(g(x))
}

-- Run a check, or fail with the given error. The Proof it returns makes the
-- check's answer a fact for the rest of the do block.
pub ensure : (check: Effect<r, e, bool>, failure: f) -> Effect<r, (e | f), Proof<check>>
ensure = (check, failure) -> do {
  checked <- check,
  if checked then ok(proof) else err(failure)
}
`

// PreludePath is the import path of the prelude module. No file has this name:
// the compiler supplies the module from preludeSource (design.md#prelude-module).
const PreludePath = types.PreludeModule

// Core returns the fixed declarations that every module receives from core.quill.
// The embedded sources are parsed under these names, so a span names its file.
const (
	coreFileName    = "core.quill"
	preludeFileName = PreludePath
)

// CoreFileName is the file name every core span carries, embedded or parsed
// from a Config's core source. A diagnostic in the core names this file.
const CoreFileName = coreFileName

// BuiltinFile reports whether a span's file is one of the embedded sources. A
// declaration there is part of the language, not of a module the user wrote.
func BuiltinFile(name string) bool {
	return name == coreFileName || EmbeddedName(name)
}

func Core() []Decl { return core().Declarations }

// CoreUnions are the deferred unions the core's own signatures wrote, such as the
// JsError row of trySync. A check binds them with the unions of the file it checks.
func CoreUnions() []Union { return core().Unions }

// BuiltinSource returns the embedded source of a builtin file by the name its
// spans carry ("core.quill", "quill/prelude" or "quill/<stdlib module>"). A diagnostic in a builtin
// file is quoted from here, never from a user file at the same line.
func BuiltinSource(name string) (string, bool) {
	switch name {
	case coreFileName:
		return coreSource, true
	case preludeFileName:
		return preludeSource, true
	}
	return stdlibSource(name)
}

// ParseCore parses a replacement core source under the core's file name, so
// its spans name the core file. A Config carries this source for a test that
// checks against an edited core; the embedded core stays parsed once.
func ParseCore(source string) (*File, []Diagnostic) {
	return parse(coreFileName, source, coreTypeParams())
}

// CoreTypeParams returns the declared type parameters for a core type constructor.
func CoreTypeParams(name string) []types.Param {
	params := coreTypeParams()[name]
	return append([]types.Param(nil), params...)
}

var coreTypeParams = sync.OnceValue(func() map[string][]types.Param {
	return map[string][]types.Param{
		types.Array.Name:  types.Array.Params,
		types.Layer.Name:  types.Layer.Params,
		"Seq":             {{Name: "a"}},
		types.Tuple2.Name: types.Tuple2.Params,
		types.Tuple3.Name: types.Tuple3.Params,
	}
})

// PreludeModule returns the prelude as a module named by PreludePath. The
// checker supplies it to a file set only when a file imports that path.
func PreludeModule() *File {
	module := *prelude()
	module.Name = PreludePath
	return &module
}

var core = sync.OnceValue(func() *File {
	file, diagnostics := parse(coreFileName, coreSource, coreTypeParams())
	if len(diagnostics) != 0 {
		panic("the core does not parse: " + diagnostics[0].Error())
	}
	return file
})

var prelude = sync.OnceValue(func() *File {
	file, diagnostics := parse(preludeFileName, preludeSource, nil)
	if len(diagnostics) != 0 {
		panic("the prelude does not parse: " + diagnostics[0].Message)
	}
	return file
})

// reservedConstructors gives the parser the parameters available before a user
// declaration is read. Array's arity comes from the compiler type definition.
var reservedConstructors = sync.OnceValue(func() map[string][]types.Param {
	declared := map[string][]types.Param{}
	for _, source := range []struct{ name, text string }{
		{name: coreFileName, text: coreSource},
		{name: preludeFileName, text: preludeSource},
	} {
		tokens, _ := Lex(source.name, source.text)
		for name, params := range declaredConstructors(tokens) {
			declared[name] = params
		}
	}
	for name, params := range coreTypeParams() {
		declared[name] = params
	}
	return declared
})
