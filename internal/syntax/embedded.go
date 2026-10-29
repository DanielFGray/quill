package syntax

import (
	"strings"
	"sync"

	"quill/stdlib"
)

// stdlibPrefix starts the canonical name of every compiler-owned module:
// quill/prelude, and quill/<stem> for each stdlib source file.
const stdlibPrefix = "quill/"

// EmbeddedName reports whether name is a compiler-owned module name. A name
// that is one never resolves against the importer's directory.
func EmbeddedName(name string) bool {
	if name == PreludePath {
		return true
	}
	_, ok := stdlibSource(name)
	return ok
}

// EmbeddedModule returns language modules by their canonical import name: the
// prelude and each stdlib module (design.md#stdlib-modules).
func EmbeddedModule(name string) (*File, bool) {
	if name == PreludePath {
		return PreludeModule(), true
	}
	if _, ok := stdlibSource(name); !ok {
		return nil, false
	}
	return stdlibModules()[name], true
}

// stdlibSource returns the source of the stdlib module quill/<stem>. A test
// file beside the sources is not a module.
func stdlibSource(name string) (string, bool) {
	stem, ok := strings.CutPrefix(name, stdlibPrefix)
	if !ok || stem == "" || strings.ContainsAny(stem, "/.") || strings.HasSuffix(stem, "_test") {
		return "", false
	}
	text, err := stdlib.Sources.ReadFile(stem + ".quill")
	if err != nil {
		return "", false
	}
	return string(text), true
}

// stdlibModules parses every stdlib module once, under its canonical name, so
// a span names the module and not a disk file.
var stdlibModules = sync.OnceValue(func() map[string]*File {
	entries, err := stdlib.Sources.ReadDir(".")
	if err != nil {
		panic("the standard library is not embedded: " + err.Error())
	}
	modules := map[string]*File{}
	for _, entry := range entries {
		name := stdlibPrefix + strings.TrimSuffix(entry.Name(), ".quill")
		source, ok := stdlibSource(name)
		if !ok {
			continue
		}
		file, diagnostics := Parse(name, source)
		if len(diagnostics) != 0 {
			panic("the standard library module " + name + " does not parse: " + diagnostics[0].Message)
		}
		modules[name] = file
	}
	return modules
})
