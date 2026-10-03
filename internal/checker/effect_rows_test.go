package checker

import (
	"os"
	"quill/internal/syntax"
	"quill/internal/types"
	"testing"
)

func TestEffectRowsAtProgramBoundary(t *testing.T) {
	for _, tc := range []struct{ file, binding, want string }{
		{"effect-open-row-combinator", "main", "Effect<{ left: { find: (unit -> int) }, right: { find: (unit -> int) } }, never, int>"},
		{"effect-handler-rethrow-same-tag", "work", "(ParseError)"},
		{"effect-handler-rethrow-different-tag", "work", "(OtherError)"},
	} {
		t.Run(tc.file, func(t *testing.T) {
			data, err := os.ReadFile("../../regress/" + tc.file + ".quill")
			if err != nil {
				t.Fatal(err)
			}
			f, ds := syntax.Parse(tc.file+".quill", string(data))
			if len(ds) > 0 {
				t.Fatal(ds)
			}
			p, diags := Check(f)
			if len(diags) > 0 {
				t.Fatal(diags)
			}
			if tc.binding == "main" {
				if got := types.Print(p.Main.Type); got != tc.want {
					t.Fatalf("got %s, want %s", got, tc.want)
				}
				return
			}
			for _, b := range p.Bindings {
				if b.Name == tc.binding {
					_, e, _, _ := types.EffectParts(b.Type)
					if got := types.Print(e); got != tc.want {
						t.Fatalf("got %s, want %s", got, tc.want)
					}
					return
				}
			}
			t.Fatal("binding missing")
		})
	}
}
