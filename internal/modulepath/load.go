package modulepath

import (
	"os"
	"path/filepath"

	"quill/internal/syntax"
)

// Load reads and parses each entry and, transitively, every module it imports,
// in discovery order. A module is loaded once, by its absolute path, whatever
// spelling reaches it. A file with a syntax error still joins the result, with
// the tree the parser could build; the checker reports the diagnostics, so
// Load invents no imports from text that did not parse.
func Load(entries ...string) ([]*syntax.File, error) {
	return LoadMissing(nil, entries...)
}

// LoadMissing is Load for a caller that holds parsed modules already: the
// result is every module the held ones and the entries import, directly or not,
// that the held ones do not name.
func LoadMissing(held []*syntax.File, entries ...string) ([]*syntax.File, error) {
	seen := map[string]bool{}
	var queue []*syntax.File
	for _, file := range held {
		seen[canonical(file.Name)] = true
		queue = append(queue, file)
	}
	var loaded []*syntax.File
	visit := func(name string) error {
		if seen[canonical(name)] {
			return nil
		}
		seen[canonical(name)] = true
		source, err := os.ReadFile(name)
		if err != nil {
			return err
		}
		file, _ := syntax.Parse(name, string(source))
		if file != nil {
			loaded = append(loaded, file)
			queue = append(queue, file)
		}
		return nil
	}
	for _, entry := range entries {
		if err := visit(entry); err != nil {
			return nil, err
		}
	}
	for next := 0; next < len(queue); next++ {
		for _, name := range Imports(queue[next]) {
			if err := visit(name); err != nil {
				return nil, err
			}
		}
	}
	return loaded, nil
}

// Imports lists the resolved names of the modules a file imports.
func Imports(file *syntax.File) []string {
	var names []string
	for _, declaration := range file.Declarations {
		if imported, ok := declaration.(*syntax.ImportDecl); ok {
			names = append(names, Resolve(file.Name, imported.Path))
		}
	}
	return names
}

func canonical(name string) string {
	if absolute, err := filepath.Abs(name); err == nil {
		return absolute
	}
	return filepath.Clean(name)
}
