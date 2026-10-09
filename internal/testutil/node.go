package testutil

import (
	"context"
	"os"
	"os/exec"
	"strings"
)

// NodeCommand starts Node with terminal color settings removed so its output is stable in tests.
func NodeCommand(ctx context.Context, executable string, args ...string) *exec.Cmd {
	var command *exec.Cmd
	if ctx == nil {
		command = exec.Command(executable, args...)
	} else {
		command = exec.CommandContext(ctx, executable, args...)
	}

	env := make([]string, 0, len(os.Environ())+1)
	for _, entry := range os.Environ() {
		key, _, _ := strings.Cut(entry, "=")
		if key != "FORCE_COLOR" && key != "NO_COLOR" {
			env = append(env, entry)
		}
	}
	command.Env = append(env, "NO_COLOR=1")
	return command
}
