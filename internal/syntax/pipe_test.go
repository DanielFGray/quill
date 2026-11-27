package syntax_test

import (
	"os"
	"path/filepath"
	"quill/internal/testutil"
	"strings"
	"testing"

	"quill/internal/checker"
	"quill/internal/emit"
	"quill/internal/syntax"
)

func parseBody(t *testing.T, source string) syntax.Expr {
	t.Helper()
	file, diagnostics := syntax.Parse("pipe.quill", source)
	if len(diagnostics) != 0 {
		t.Fatalf("parse %q: %v", source, diagnostics)
	}
	return file.Declarations[0].(*syntax.ValueDecl).Body
}

// The pipe rewrites in the parser, so each form is the same AST as its direct call.
func TestPipeRewritesToACall(t *testing.T) {
	cases := []struct {
		source string
		want   string
	}{
		{"x |> f(a)", "call(name(f),name(x),name(a))"},
		{"x |> f(a, _)", "call(name(f),name(a),name(x))"},
		{"x |> f()", "call(name(f),name(x))"},
		{"x + y |> f(a)", "call(name(f),+(name(x),name(y)),name(a))"},
		{"x == y |> f(a)", "call(name(f),==(name(x),name(y)),name(a))"},
		{"x |> f(a) |> g(b)", "call(name(g),call(name(f),name(x),name(a)),name(b))"},
		{"x |> a.b(c)", "call(select(name(a),b),name(x),name(c))"},
		// A do block ends in a brace, so it is an operand with no parentheses.
		{"do { a <- b, c } |> f(d)", "call(name(f),do[a<-name(b),name(c)],name(d))"},
		{"do { a <- b, c } + d", "+(do[a<-name(b),name(c)],name(d))"},
		{"d == do { a <- b, c }", "==(name(d),do[a<-name(b),name(c)])"},
		// A match ends in a brace too.
		{"match x { _ -> 1 } |> f(a)", "call(name(f),match(name(x),_:int(1)),name(a))"},
		{"match x { _ -> 1 } + 1", "+(match(name(x),_:int(1)),int(1))"},
		{"1 + match x { _ -> 1 }", "+(int(1),match(name(x),_:int(1)))"},
	}
	for _, c := range cases {
		if got := describeExpr(parseBody(t, "y="+c.source)); got != c.want {
			t.Errorf("%s:\n  AST = %s\n  want %s", c.source, got, c.want)
		}
	}
}

// The pipe's Call span starts at the piped value, so a diagnostic points at the
// whole `1 |> other(_)`, not just `other(_)`, and a chain spans from its head
// (design.md#pipe).
func TestPipeCallSpanStartsAtThePipedValue(t *testing.T) {
	cases := []string{
		"1 |> other(_)",
		"a |> f() |> g()",
	}
	for _, source := range cases {
		full := "y=" + source
		body := parseBody(t, full)
		call, ok := body.(*syntax.Call)
		if !ok {
			t.Fatalf("%s: body is %T, want *syntax.Call", source, body)
		}
		span := call.Info().Span
		if got := full[span.Start.Offset:span.End.Offset]; got != source {
			t.Errorf("%s: Call span covers %q, want %q", source, got, source)
		}
	}
}

// A capture outside a pipe is a lambda whose parameter fills the hole.
func TestCaptureRewritesToALambda(t *testing.T) {
	cases := []struct {
		source string
		want   string
	}{
		{"f(a, _)", "lambda($capture1,call(name(f),name(a),name($capture1)))"},
		{"f(_)", "lambda($capture1,call(name(f),name($capture1)))"},
		{"f(_, a)", "lambda($capture1,call(name(f),name($capture1),name(a)))"},
	}
	for _, c := range cases {
		if got := describeExpr(parseBody(t, "y="+c.source)); got != c.want {
			t.Errorf("%s:\n  AST = %s\n  want %s", c.source, got, c.want)
		}
	}
}

// A nested capture is a lambda passed as an argument: f(g(_)) is f(y -> g(y)).
func TestNestedCaptureIsAnArgumentLambda(t *testing.T) {
	got := describeExpr(parseBody(t, "y=f(g(_))"))
	want := "call(name(f),lambda($capture1,call(name(g),name($capture1))))"
	if got != want {
		t.Errorf("f(g(_)):\n  AST = %s\n  want %s", got, want)
	}
}

// Every rejected shape is a syntax error naming what is wrong.
func TestPipeAndCaptureRejectedShapes(t *testing.T) {
	cases := []struct {
		source string
		want   string
	}{
		{"x |> f", "right side of |> must be a call"},
		{"f(_, _)", "at most one _"},
		{"f(1 + _)", "capture only as a call argument"},
		{"_", "capture only as a call argument"},
		{"x |> f(a) + b", ""}, // the `+ b` leaves the right side not a call
		{"x |> f(a) == b", ""},
	}
	for _, c := range cases {
		_, diagnostics := syntax.Parse("bad.quill", "y="+c.source)
		if len(diagnostics) == 0 {
			t.Errorf("%s: accepted, want an error", c.source)
			continue
		}
		if c.want != "" && !strings.Contains(diagnostics[0].Message, c.want) {
			t.Errorf("%s: message = %q, want %q", c.source, diagnostics[0].Message, c.want)
		}
	}
}

// A right side that is not a call is named where it starts, not at the token after it,
// which a multi-line right side leaves lines away.
func TestPipeNotACallNamesTheRightSide(t *testing.T) {
	_, diagnostics := syntax.Parse("bad.quill", "y = f |> ({\n  a: 1,\n  b: 2\n})\nz = 1\n")
	if len(diagnostics) == 0 {
		t.Fatal("accepted, want an error")
	}
	if d := diagnostics[0]; !strings.Contains(d.Message, "right side of |> must be a call") || d.Token.Span.Start.Line != 1 || d.Token.Text != "(" {
		t.Fatalf("diagnostic = %q at line %d on %q, want the pipe error on the ( of line 1", d.Message, d.Token.Span.Start.Line, d.Token.Text)
	}
}

func emitSource(t *testing.T, source string) string {
	t.Helper()
	file, parseErrors := syntax.Parse("prog.quill", source)
	if len(parseErrors) != 0 {
		t.Fatalf("parse: %v", parseErrors)
	}
	program, diagnostics := checker.Check(file)
	if len(diagnostics) != 0 {
		t.Fatalf("check: %v", diagnostics)
	}
	return emit.Emit(program, "./runtime.js")
}

// The pipe rewrites to the direct call, so a piped call emits the same JavaScript
// as the direct call it is (design.md#pipe).
func TestPipedCallEmitsIdenticalToDirectCall(t *testing.T) {
	cases := []struct{ piped, direct string }{
		{"total = 1 |> add(2)", "total = add(1, 2)"},
		{"total = 1 |> add(2, _)", "total = add(2, 1)"},
	}
	for _, c := range cases {
		piped := emitSource(t, "add = (x, y) -> x + y\n"+c.piped+"\n")
		direct := emitSource(t, "add = (x, y) -> x + y\n"+c.direct+"\n")
		if piped != direct {
			t.Errorf("%s:\n  piped emits\n%s\n  direct emits\n%s", c.piped, piped, direct)
		}
	}
}

// runSource checks and emits source, then runs it under Node and returns main's value.
func runSource(t *testing.T, source string) string {
	t.Helper()
	runtime, err := filepath.Abs("../../runtime/js/index.js")
	if err != nil {
		t.Fatal(err)
	}
	file, parseErrors := syntax.Parse("prog.quill", source)
	if len(parseErrors) != 0 {
		t.Fatalf("parse: %v", parseErrors)
	}
	program, diagnostics := checker.Check(file)
	if len(diagnostics) != 0 {
		t.Fatalf("check: %v", diagnostics)
	}
	src := emit.Emit(program, runtime)
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "program.mjs"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "run.mjs"), []byte(`import { $run } from "./program.mjs";
const exit = await $run();
const [value, ok] = exit.value();
if (!ok) process.exit(1);
process.stdout.write(String(value));`), 0o644); err != nil {
		t.Fatal(err)
	}
	out, err := testutil.NodeCommand(nil, "node", filepath.Join(dir, "run.mjs")).CombinedOutput()
	if err != nil {
		t.Fatalf("node: %v\n%s\nmodule:\n%s", err, out, src)
	}
	return string(out)
}

// The regress programs exercise the pipe and capture through a real build and run,
// which is the only way to see the whole pipeline accept them.
func TestPipeAndCaptureRegressProgramsBuildAndRun(t *testing.T) {
	cases := []struct {
		path string
		want string
	}{
		{"../../regress/pipe-call.quill", "9"},
		{"../../regress/capture-lambda.quill", "9"},
		{"../../regress/pipe-capture.quill", "8"},
	}
	for _, c := range cases {
		source, err := os.ReadFile(c.path)
		if err != nil {
			t.Fatal(err)
		}
		if got := runSource(t, string(source)); got != c.want {
			t.Errorf("%s: main returned %q, want %q", c.path, got, c.want)
		}
	}
}
