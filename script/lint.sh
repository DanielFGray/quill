#!/usr/bin/env bash
# Lint source comments with ast-grep. Exits non-zero on the first error-severity
# diagnostic, so it belongs in the gate the same way gofmt and go vet do.
#
# The rule is rules/no-prog-task-id-in-comment.yml. A prog task id in a comment
# is an address for the tool, not a name for what the code does. ast-grep is the
# only tool in this gate that reads every source language in one pass, which is
# why this check is a rule and not a grep in each language's linter.
#
# ast-grep scans one language per rule, so the rule file holds one document per
# language. A new source language needs a document added there; otherwise its
# comments go unchecked and this gate passes on an empty result.
#
# QUILL IS NOT SCANNED. ast-grep has no tree-sitter grammar for the .quill
# extension, so it parses those files as nothing and reports nothing. The 228
# .quill files in this repo are outside this check. Close that with a grammar,
# not by assuming the rule covers them.
#
# Usage:
#   script/lint.sh                 # every source directory
#   script/lint.sh internal/emit   # one path, for a fast loop
set -euo pipefail

cd "$(dirname "$0")/.."

if ! command -v ast-grep >/dev/null 2>&1; then
  cat >&2 <<'MSG'
lint: ast-grep is not on PATH, so the comment rule did not run.

This is a gap in the gate, not a pass. Install ast-grep 0.44 or later
(https://ast-grep.github.io) and run this script again.
MSG
  exit 1
fi

# Directories to walk. Generated output is excluded by the per-directory
# .gitignore files, which ast-grep honours; playground/node_modules and
# playground/dist are the large cases and both are ignored there.
paths=("$@")
if [ ${#paths[@]} -eq 0 ]; then
  paths=(internal program cmd runtime bench spike regress examples testdata playground)
fi

# --error is redundant: each rule declares severity: error. It stays as a
# guard against a future rule added at hint or warning severity by accident,
# which would make this gate pass on a violation.
ast-grep scan --error "${paths[@]}"

# Then the rule's own test cases. A rule file edited without its test file
# fails here, which is what keeps a widened regex from landing silently.
ast-grep test
