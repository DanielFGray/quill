package typegen

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"quill/internal/checker"
	"quill/internal/emit"
	"quill/internal/syntax"
	"quill/internal/types"
)

const equivalent = "inc = x -> x + 1\nanswer = inc(41)\nmain = succeed(answer)\n"

func TestGeneratedSyntaxChecksEmitsAndRunsLikeParsedProgram(t *testing.T) {
	generated, err := Interpret(Example())
	if err != nil {
		t.Fatal(err)
	}
	parsed, parseErrors := syntax.Parse("generated.quill", equivalent)
	if len(parseErrors) != 0 {
		t.Fatalf("parse equivalent: %v", parseErrors)
	}

	generatedProgram, generatedErrors := checker.Check(generated)
	if len(generatedErrors) != 0 {
		t.Fatalf("check generated: %v", generatedErrors)
	}
	parsedProgram, parsedErrors := checker.Check(parsed)
	if len(parsedErrors) != 0 {
		t.Fatalf("check parsed: %v", parsedErrors)
	}

	runtime, err := filepath.Abs("../../runtime/js/index.js")
	if err != nil {
		t.Fatal(err)
	}
	generatedJS := emit.Emit(generatedProgram, runtime)
	parsedJS := emit.Emit(parsedProgram, runtime)
	if generatedJS != parsedJS {
		t.Fatal("generated AST did not produce the same checked program emission as parsed syntax")
	}

	dir := t.TempDir()
	module := filepath.Join(dir, "program.mjs")
	if err := os.WriteFile(module, []byte(generatedJS), 0o600); err != nil {
		t.Fatal(err)
	}
	runner := filepath.Join(dir, "run.mjs")
	runnerSource := "import { run } from './program.mjs';\nconst exit = await run();\nconst [value, ok] = exit.value();\nif (!ok) process.exit(1);\nprocess.stdout.write(String(value));\n"
	if err := os.WriteFile(runner, []byte(runnerSource), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command("node", runner).CombinedOutput()
	if err != nil {
		t.Fatalf("run emitted program: %v\n%s", err, out)
	}
	if got := string(out); got != "42" {
		t.Fatalf("program output = %q, want 42", got)
	}
}

func TestMalformedQuotedSyntaxIsRejected(t *testing.T) {
	malformed := types.Apply{Con: types.NewCon("File"), Args: []types.Type{
		types.Apply{Con: types.NewCon("Value"), Args: []types.Type{atom("broken")}},
	}}
	if _, err := Interpret(malformed); err == nil || err.Error() != "typegen: Value takes 2 arguments, got 1" {
		t.Fatalf("malformed quote error = %v", err)
	}
}
