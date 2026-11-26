#!/usr/bin/env bash
# Run Go tests with the memory a runaway test can claim bounded.
#
# WHY THIS EXISTS - two OOM kills on this machine, both from test binaries:
#   Sep 30 11:57:59  stack.test   anon-rss  8515144kB
#   Sep 30 13:05:26  types.test   anon-rss 11226632kB
#   Sep 30 13:06:56  types.test   anon-rss 13015712kB
# The kernel OOM killer took down the herdr container each time, which killed every
# agent session on the box, including the coordinator's. Confirm with:
#   journalctl -k --since today -g 'Out of memory: Killed process'
#
# A test suite that runs agents on one host must not be able to consume the host.
# Do not make this optional: an opt-in guard against an environmental hazard is
# not a guard. The first version of this file existed and the second OOM happened
# anyway, because an agent ran `go test` directly instead of through it.
#
# The cap must clear every child runtime's STARTUP reservation. An earlier version
# set 1 GB and broke runtime/conformance, which shells out to node: V8 reserves its
# pointer-compression cage before executing a line and died with
# "Fatal process out of memory: SegmentedTable::InitializeTable". A guard that
# fails correct tests is worse than no guard, because it teaches agents to bypass
# it. If you add a suite that runs another runtime, probe the floor and raise this.
#
# HOW TO USE IT - always, for every package:
#   ./script/safe-go-test.sh ./...
#   ./script/safe-go-test.sh ./internal/types/ -run TestUnify -v
#
# If you are an agent and you are tempted to run plain `go test`, do not. Run this.
set -uo pipefail

# Bound the CPU as well as the memory: script/capped says why.
[ -n "${QUILL_CAPPED:-}" ] || exec "$(dirname "$0")/capped" "$0" "$@"

pkg="${1:?usage: safe-go-test.sh <package> [go test flags...]}"
shift || true

# 4 GB of ADDRESS SPACE. Measured floor, not a guess: node dies at 1 GB with
# "Fatal process out of memory: SegmentedTable::InitializeTable", because V8
# reserves a pointer-compression cage at startup regardless of what the program
# does. 2 GB is the first value that works; 4 GB leaves room for a test that
# legitimately allocates.
#
# This ulimit is inherited by every child process, so it must clear the highest
# reservation any child runtime makes before it executes a line, not the largest
# allocation a test performs. The two OOM kills above reached 8.5 GB and 13 GB,
# so 4 GB still catches both with room to spare.
ulimit -v 4194304 2>/dev/null || echo "warn: could not set ulimit -v" >&2

# 768 MB heap soft limit: the collector gets more aggressive rather than the
# process dying. GOMEMLIMIT is a SOFT limit - it does not fail an allocation, it
# only raises GC pressure - so the ulimit above is what actually stops a runaway.
export GOMEMLIMIT=768MiB

# go removes its build work folder on exit, but not when it is killed, and a
# killed run (a timeout, an OOM kill, an interrupted agent) left hundreds of MB of
# go-build folders in /tmp. Each run gets its own GOTMPDIR, named by its PID, and
# removes it on exit; a folder whose PID no longer runs is a killed run's, and the
# next run removes it.
gotmp_root="${TMPDIR:-/tmp}/quill-gotmp"
mkdir -p "$gotmp_root"
for stale in "$gotmp_root"/*; do
  [ -d "$stale" ] && ! kill -0 "${stale##*/}" 2>/dev/null && rm -rf -- "$stale"
done
export GOTMPDIR="$gotmp_root/$$"
mkdir -p "$GOTMPDIR"
trap 'rm -rf -- "$GOTMPDIR"' EXIT

# 10 minutes. A hang should be a failed suite, not a wedged pane.
set +e
go test -timeout 10m -count=1 "$pkg" "$@"
status=$?
set -e

if [ $status -ne 0 ]; then
  case $status in
    2)
      cat >&2 <<'MSG'
safe-go-test: the package FAILED (or was killed).

If the message mentions out of memory, or a signal like SIGKILL, or the process
just vanished: a test tried to exceed the ~1 GB cap this script sets. That is a
real defect in the code or the test, NOT a limit to raise. Report it.

Two real examples in this repo's history, both found this way:
  - depth_test.go built nested brackets and measured stack depth with
    debug.Stack(), which allocates in proportion to the depth being measured.
  - unify_test.go built left = Func{left, left}, a DAG that a unifier with no
    visited-set expands into 2^depth nodes.
MSG
      ;;
    124)
      echo "safe-go-test: timed out after 10m. A test is wedged, not slow." >&2
      ;;
  esac
fi
exit $status
