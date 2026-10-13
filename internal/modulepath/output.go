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
	directory := filepath.Dir(rooted(importer))
	path := rooted(Stem(target) + ".js")
	relative, err := filepath.Rel(directory, path)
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
