package main

import (
	"io"
	"path/filepath"

	"quill/internal/modulepath"
	"quill/internal/syntax"
)

// dumpSyntax writes the canonical syntax dump of an entry and every module it
// imports (doc/syntax-dump.md). Names in the dump are relative to the entry's
// directory, so one program dumps the same text wherever it is checked out.
func dumpSyntax(entry string, out io.Writer) error {
	entry, err := filepath.Abs(entry)
	if err != nil {
		return err
	}
	modules, err := modulepath.LoadModules(entry)
	if err != nil {
		return err
	}
	root := filepath.Dir(entry)
	relative := func(name string) string {
		if rel, err := filepath.Rel(root, name); err == nil {
			return filepath.ToSlash(rel)
		}
		return filepath.ToSlash(name)
	}
	dumped := make([]any, len(modules))
	for i, module := range modules {
		dumped[i] = dumpModule(module, relative)
	}
	_, err = out.Write(syntax.RenderCanonical(syntax.Object{
		{Key: "entry", Value: relative(entry)},
		{Key: "modules", Value: dumped},
	}))
	return err
}

// dumpModule is one module's entry in the dump. An embedded module (the prelude)
// has no file to lex: it is parsed with constructors only the compiler knows, so
// the dump lists its name and no more.
func dumpModule(module modulepath.Module, relative func(string) string) syntax.Object {
	imports := []any{}
	for _, declaration := range module.File.Declarations {
		if imported, ok := declaration.(*syntax.ImportDecl); ok {
			name := modulepath.Resolve(module.File.Name, imported.Path)
			if !syntax.EmbeddedName(name) {
				name = relative(name)
			}
			imports = append(imports, syntax.Object{{Key: "path", Value: imported.Path}, {Key: "module", Value: name}})
		}
	}
	name := module.Name
	if !syntax.EmbeddedName(name) {
		name = relative(name)
	}
	if _, embedded := syntax.EmbeddedModule(module.Name); embedded {
		return syntax.Object{{Key: "name", Value: name}, {Key: "embedded", Value: true}, {Key: "imports", Value: imports}}
	}
	// Parse reports the lexer's diagnostics with its own, so Lex's are not read twice.
	tokens, _ := syntax.Lex(module.Name, module.Source)
	file, diagnostics := syntax.Parse(module.Name, module.Source)
	return append(syntax.Object{{Key: "name", Value: name}, {Key: "embedded", Value: false}, {Key: "imports", Value: imports}},
		syntax.CanonicalModule(file, tokens, diagnostics)...)
}
