package syntax

import (
	"sync"

	"quill/internal/types"
)

// preludeSource declares the types every module has without writing them. A
// declaration here is an ordinary P14, so List's constructors are matched and
// built like any user's; what makes it reserved is that every file starts with
// these declarations already in scope, so a file that declares the same name
// reports a duplicate (S7).
const preludeSource = `type List<a> = | Nil | Cons { head: a, tail: List<a> }
type Option<a> = | None | Some { value: a }
`

// Prelude returns the declarations every module starts with. The checker puts
// them ahead of a file's own, so the names they declare are reserved.
func Prelude() []Decl { return prelude().Declarations }

var prelude = sync.OnceValue(func() *File {
	file, diagnostics := parse("prelude.quill", preludeSource, nil)
	if len(diagnostics) != 0 {
		panic("the prelude does not parse: " + diagnostics[0].Message)
	}
	return file
})

// reservedConstructors gives the parser the parameters the prelude states, so an
// applied prelude name such as List<int> carries its declared arity (D38).
var reservedConstructors = sync.OnceValue(func() map[string][]types.Param {
	tokens, _ := Lex("prelude.quill", preludeSource)
	return declaredConstructors(tokens)
})
