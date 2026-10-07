// Package modulepath resolves one Quill module import to the canonical name
// every phase shares: the path of the module the import names, relative to
// the entry root the build gathers from.
package modulepath

import "path/filepath"

// Resolve joins a relative import onto its importer's directory: an absolute
// import stays absolute, and an importer at the entry root leaves the import
// as given. Names are cleaned, so spellings that name one file resolve to one
// identity.
func Resolve(importerPath, importPath string) string {
	if filepath.IsAbs(importPath) {
		return filepath.Clean(importPath)
	}
	dir := filepath.Dir(importerPath)
	if dir == "." || dir == "" {
		return filepath.Clean(importPath)
	}
	return filepath.Clean(filepath.Join(dir, importPath))
}
