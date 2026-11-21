package modulepath

import (
	"fmt"
	"path/filepath"
	"quill/internal/syntax"
	"strings"
)

// OutputNames preserves the source tree below the loaded modules' common
// directory. Every result is local to the output directory, and removing the
// same directory prefix from every module preserves relative imports.
func OutputNames(names []string) (map[string]string, error) {
	paths := make(map[string]string, len(names))
	root := ""
	for _, name := range names {
		if _, embedded := syntax.EmbeddedModule(name); embedded {
			paths[name] = name
			continue
		}
		path := rooted(name)
		paths[name] = path
		if root == "" {
			root = filepath.Dir(path)
		}
		for {
			relative, err := filepath.Rel(root, path)
			if err != nil {
				return nil, err
			}
			if filepath.IsLocal(relative) {
				break
			}
			root = filepath.Dir(root)
		}
	}
	namesByOutput := map[string]string{}
	for name, path := range paths {
		relative := path
		if _, embedded := syntax.EmbeddedModule(name); !embedded {
			var err error
			relative, err = filepath.Rel(root, path)
			if err != nil {
				return nil, err
			}
		}
		stem := Stem(relative)
		if previous, exists := namesByOutput[stem]; exists && previous != name {
			return nil, fmt.Errorf("modules %q and %q both write %q.js", previous, name, stem)
		}
		namesByOutput[stem] = name
		paths[name] = relative
	}
	return paths, nil
}

// Specifier is the JavaScript target relative to its importer. The common-root
// output mapping preserves this distance for absolute and relative source names.
func Specifier(importer, target string) (string, error) {
	return relativeTo(importer, Stem(target)+".js")
}

// ImportPath is the path importer writes to import target, the inverse of Resolve:
// an embedded module by its name, any other relative to the importer's directory.
func ImportPath(importer, target string) string {
	if syntax.EmbeddedName(target) {
		return target
	}
	relative, err := relativeTo(importer, target)
	if err != nil {
		return target
	}
	return relative
}

// relativeTo is path relative to the directory of importer, as an import writes it:
// with `./` before a path that does not leave the directory.
func relativeTo(importer, path string) (string, error) {
	directory := filepath.Dir(rooted(importer))
	relative, err := filepath.Rel(directory, rooted(path))
	if err != nil {
		return "", err
	}
	relative = filepath.ToSlash(relative)
	if strings.HasPrefix(relative, "../") {
		return relative, nil
	}
	return "./" + relative, nil
}

// Virtual sources have no process working directory, especially under browser
// WASM. A lexical root makes their relative paths comparable. Disk module names
// already carry their absolute paths from the loader.
func rooted(name string) string {
	if filepath.IsAbs(name) {
		return filepath.Clean(name)
	}
	return filepath.Join(string(filepath.Separator), name)
}
