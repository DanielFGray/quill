package modulepath

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"

	"quill/internal/syntax"
)

// Module is one file the loader read: its name, its text as read, and the tree the
// parser built from it. The text is the file's own, so a literate source keeps its
// prose, which the tree does not. A file with a syntax error is kept too: the
// parser's diagnostics are the consumer's to report, and the tree holds what the
// parser could build, so the loader invents no imports from text that did not parse.
type Module struct {
	Name   string
	Source string
	File   *syntax.File
}

// LoadModules reads each entry and, transitively, every module it imports. The
// order is depth-first: a module is listed, then the modules it imports in the order
// it declares them, each with its own imports before the next. Diagnostics from
// several files therefore come out in that order. A module is loaded once, by its
// absolute path, whatever spelling reaches it.
func LoadModules(entries ...string) ([]Module, error) {
	return loadModules(nil, entries...)
}

// Load is LoadModules for callers that need only the trees.
func Load(entries ...string) ([]*syntax.File, error) {
	return LoadMissing(nil, entries...)
}

// LoadMissing is Load for a caller that holds parsed modules already: the
// result is every module the held ones and the entries import, directly or not,
// that the held ones do not name.
func LoadMissing(held []*syntax.File, entries ...string) ([]*syntax.File, error) {
	modules, err := loadModules(held, entries...)
	if err != nil {
		return nil, err
	}
	files := make([]*syntax.File, len(modules))
	for i, module := range modules {
		files[i] = module.File
	}
	return files, nil
}

func loadModules(held []*syntax.File, entries ...string) ([]Module, error) {
	seen := map[string]bool{}
	for _, file := range held {
		seen[canonical(file.Name)] = true
	}
	var loaded []Module
	var load, visit func(name string) error
	load = func(name string) error {
		if seen[canonical(name)] {
			return nil
		}
		seen[canonical(name)] = true
		if file, embedded := syntax.EmbeddedModule(name); embedded {
			loaded = append(loaded, Module{Name: name, Source: file.Source, File: file})
			return follow(file, visit)
		}
		source, err := os.ReadFile(name)
		if err != nil {
			return err
		}
		file, _ := syntax.Parse(name, string(source))
		loaded = append(loaded, Module{Name: name, Source: string(source), File: file})
		return follow(file, visit)
	}
	// visit loads an imported module. An import naming no file is left out: the
	// checker reports it at the import (S16), with a location, as it reports any
	// other unresolved name.
	visit = func(name string) error {
		if err := load(name); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		return nil
	}
	for _, entry := range entries {
		if err := load(entry); err != nil {
			return nil, err
		}
	}
	for _, file := range held {
		if err := follow(file, visit); err != nil {
			return nil, err
		}
	}
	return loaded, nil
}

// WithEmbedded completes an in-memory module set with its embedded imports.
// File loading and tools supplying virtual sources use the same source registry.
func WithEmbedded(files []*syntax.File) []*syntax.File {
	result := append([]*syntax.File(nil), files...)
	seen := map[string]bool{}
	for _, file := range files {
		seen[file.Name] = true
	}
	for i := 0; i < len(result); i++ {
		for _, name := range Imports(result[i]) {
			if seen[name] {
				continue
			}
			if file, embedded := syntax.EmbeddedModule(name); embedded {
				seen[name] = true
				result = append(result, file)
			}
		}
	}
	return result
}

// follow visits each module file imports, in declaration order.
func follow(file *syntax.File, visit func(string) error) error {
	for _, name := range Imports(file) {
		if err := visit(name); err != nil {
			return err
		}
	}
	return nil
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
