package runtime

import (
	"runtime/debug"
	"strings"
	"testing"
)

// Brackets nest the same way a chain of flatMaps does, and the same measurement
// applies: a recursive release path would put one frame per bracket on the Go
// stack, and a real program nests brackets for every resource it holds.
func TestNestedBracketsDoNotUseTheStack(t *testing.T) {
	const depth = 2000

	// nest builds the nesting by recursion at construction time, which is the
	// shape a program of nested scopes has.
	var nest func(int) Effect[any, testErr]
	nest = func(n int) Effect[any, testErr] {
		if n == 0 {
			return pure[any]("leaf")
		}
		return AcquireUseRelease(pure[any]("resource"),
			func(any) Effect[any, testErr] { return nest(n - 1) },
			func(any, Exit[any, any]) Effect[any, testErr] { return pure[any](nil) },
		)
	}

	deepest := 0
	exit := Run(AcquireUseRelease(pure[any]("outer"),
		func(any) Effect[any, testErr] {
			deepest = stackDepth()
			return nest(depth)
		},
		func(any, Exit[any, any]) Effect[any, testErr] { return pure[any](nil) },
	), nil, NewDefaults())

	if got := value(t, exit); got != "leaf" {
		t.Errorf("want the innermost value, got %v", got)
	}
	if deepest > maxStackDepth {
		t.Errorf("the stack reached %d frames across %d nested brackets, so the release path is recursing", deepest, depth)
	}
}

func stackDepth() int { return strings.Count(string(debug.Stack()), "\n") }

// maxStackDepth is generous for a test that runs a computation through the
// interpreter. A trampolined chain or bracket measures about twenty frames
// whatever its depth, and a recursive one measures its depth.
const maxStackDepth = 200
