// Package stdlib holds the standard library's Quill sources. The compiler
// embeds them and serves each as the module quill/<file stem>
// (design.md#stdlib-modules); no importer names a disk path for one.
package stdlib

import "embed"

// Sources is every .quill file here, tests included. The compiler serves a
// file as a module only when its name does not end in _test.quill.
//
//go:embed *.quill
var Sources embed.FS
