package main

import (
	"bytes"
	"encoding/json"
	"io/fs"
	"path/filepath"
	"strings"
	"testing"
)

// Every .quill file in the repository dumps, and dumps to the same valid JSON
// each time: the dump is the text a second implementation is compared against,
// so it must not depend on map order or on the run.
func TestDumpSyntaxEveryFileIsStable(t *testing.T) {
	root := filepath.Join("..", "..")
	var files []string
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() && path != root && strings.HasPrefix(entry.Name(), ".") {
			return filepath.SkipDir
		}
		if !entry.IsDir() && strings.HasSuffix(path, ".quill") {
			files = append(files, path)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(files) < 100 {
		t.Fatalf("found %d .quill files under %s; the walk is wrong", len(files), root)
	}
	for _, file := range files {
		var first, second bytes.Buffer
		if err := dumpSyntax(file, &first); err != nil {
			t.Errorf("%s: %v", file, err)
			continue
		}
		if err := dumpSyntax(file, &second); err != nil {
			t.Errorf("%s: second dump: %v", file, err)
			continue
		}
		if !bytes.Equal(first.Bytes(), second.Bytes()) {
			t.Errorf("%s: two dumps differ", file)
		}
		if !json.Valid(first.Bytes()) {
			t.Errorf("%s: dump is not valid JSON", file)
		}
	}
}
