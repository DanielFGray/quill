package inspect

import (
	"path/filepath"

	"quill/internal/modulepath"
)

// LoadFiles reads the entry and, transitively, every module it imports. The
// names are canonical absolute paths, so absolute and relative imports of one
// file share one identity. Each relative import resolves from its importer's
// directory through the shared modulepath contract.
//
// Imports are the parser's ordinary ImportDecl declarations, so text that only
// looks like an import - inside a string or a comment - discovers nothing, and
// an import the grammar accepts anywhere a declaration stands is found. A file
// with a syntax error still contributes its own source: the compiler owns
// parser diagnostics, so gathering reports no parse error itself and invents
// no imports from what did not parse.
func LoadFiles(entry string) ([]SourceFile, error) {
	entry, err := filepath.Abs(entry)
	if err != nil {
		return nil, err
	}
	modules, err := modulepath.LoadModules(entry)
	if err != nil {
		return nil, err
	}
	files := make([]SourceFile, len(modules))
	for i, module := range modules {
		files[i] = SourceFile{Name: module.Name, Source: module.Source}
	}
	return files, nil
}
