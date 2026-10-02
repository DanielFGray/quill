//go:build js && wasm

// Command quill-wasm exposes the compiler to JavaScript.
//
// It defines one global function, quillCompile(inputJSON) -> resultJSON. The
// input and the result are the JSON forms of inspect.Input and inspect.Result;
// the contract is documented in package inspect. Strings cross the boundary
// instead of objects so the Go side never walks JavaScript values.
package main

import (
	"encoding/json"
	"syscall/js"

	"quill/internal/inspect"
)

func main() {
	js.Global().Set("quillCompile", js.FuncOf(compile))
	select {} // keep the Go runtime alive so JavaScript can call back in
}

func compile(_ js.Value, args []js.Value) any {
	var in inspect.Input
	if len(args) != 1 {
		return failure("quillCompile takes one argument: the input as a JSON string")
	}
	if err := json.Unmarshal([]byte(args[0].String()), &in); err != nil {
		return failure("quillCompile: bad input: " + err.Error())
	}
	out, err := json.Marshal(inspect.Compile(in))
	if err != nil {
		return failure("quillCompile: " + err.Error())
	}
	return string(out)
}

// failure reports a malformed call as a JSON object with an error field, so the
// caller always parses one shape.
func failure(message string) string {
	out, _ := json.Marshal(map[string]string{"error": message})
	return string(out)
}
