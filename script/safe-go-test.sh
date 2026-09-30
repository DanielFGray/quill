#!/usr/bin/env bash
# Run a Go test package with the memory a runaway test can claim bounded.
#
# Why this exists: on 2026-09-30 a test in internal/runtime grew a goroutine stack
# to 8.5 GB and the kernel OOM killer took down the whole herdr container, which
# killed every agent session on the machine. A test suite that runs agents on one
# host must not be able to consume the host.
#
# Three independent caps, because each catches something the others do not:
#   ulimit -v        address space, catches a runaway allocation before the OOM killer
#   GOMEMLIMIT       Go heap soft limit, makes the GC work harder instead of dying
#   -timeout         a hang fails the suite rather than wedging it
#   DEBUG_MAX_STACK  if a package has a TestMain that calls debug.SetMaxStack, that
#                    is the precise lever; this is the belt to that braces.
set -uo pipefail

pkg="${1:?usage: safe-go-test.sh <package> [go test flags...]}"
shift || true

# 2 GB of address space. A correct test suite here uses a few hundred MB at most;
# 8.5 GB is what the stack test actually reached.
ulimit -v 2097152 2>/dev/null || echo "warn: could not set ulimit -v" >&2

# 1.5 GB heap soft limit: the GC gets more aggressive rather than the process dying.
export GOMEMLIMIT=1500MiB

# 10 minutes. A hang should be a failed suite, not a wedged pane.
go test -timeout 10m -count=1 "$pkg" "$@"
status=$?

if [ $status -ne 0 ]; then
  if [ $status -eq 2 ]; then
    echo "safe-go-test: the package failed. If the message is 'out of memory' or" >&2
    echo "  'stack exceeds', a test tried to exceed the cap this script sets." >&2
    echo "  That is a real defect in a test, not a limit to raise." >&2
  fi
fi
exit $status
