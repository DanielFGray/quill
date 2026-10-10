package modulepath

import (
	"fmt"
	"path/filepath"
	"strings"
)

// OutputNames preserves the source tree below the loaded modules' common
// directory. Every result is local to the output directory, and removing the
// same directory prefix from every module preserves relative imports.
func OutputNames(names []string) (map[string]string, error) {
	paths := make(map[string]string, len(names))
	root := ""
	for _, name := range names {
		path, err := filepath.Abs(name)
		if err != nil {
			return nil, err
		}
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
		relative, err := filepath.Rel(root, path)
		if err != nil {
			return nil, err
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
	directory, err := filepath.Abs(filepath.Dir(importer))
	if err != nil {
		return "", err
	}
	path, err := filepath.Abs(Stem(target) + ".js")
	if err != nil {
		return "", err
	}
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
