package syntax

import (
	_ "embed"
	"sync"

	"quill/internal/types"
)

//go:embed core.quill
var coreSource string

const preludeSource = `type Option<a> = | None | Some { value: a }
`

// Core returns the fixed declarations that every module receives from core.quill.
// The embedded sources are parsed under these names, so a span names its file.
const (
	coreFileName    = "core.quill"
	preludeFileName = "prelude.quill"
)

// BuiltinFile reports whether a span's file is one of the embedded sources. A
// declaration there is part of the language, not of a module the user wrote.
func BuiltinFile(name string) bool {
	return name == coreFileName || name == preludeFileName
}

func Core() []Decl { return core().Declarations }

// CoreTypeParams returns the declared type parameters for a core type constructor.
func CoreTypeParams(name string) []types.Param {
	params := coreTypeParams()[name]
	return append([]types.Param(nil), params...)
}

var coreTypeParams = sync.OnceValue(func() map[string][]types.Param {
	return map[string][]types.Param{
		types.Array.Name: types.Array.Params,
		"Seq":            {{Name: "a"}},
	}
})

// IsCoreDeclaration reports whether d is one of the embedded core declarations.
func IsCoreDeclaration(d Decl) bool {
	for _, declaration := range core().Declarations {
		if d == declaration {
			return true
		}
	}
	return false
}

// Prelude returns the declarations every module starts with from the prelude.
func Prelude() []Decl { return prelude().Declarations }

// IsPreludeDeclaration reports whether d is one of the declarations embedded
// from the prelude source.
func IsPreludeDeclaration(d Decl) bool {
	for _, declaration := range prelude().Declarations {
		if d == declaration {
			return true
		}
	}
	return false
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
