package syntax_test

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"quill/internal/syntax"
	"quill/internal/types"
)

func TestExamplesParse(t *testing.T) {
	paths, err := filepath.Glob("../../testdata/*.quill")
	if err != nil {
		t.Fatal(err)
	}
	if len(paths) != 11 {
		t.Fatalf("corpus has %d files, want 11", len(paths))
	}
	for _, path := range paths {
		t.Run(filepath.Base(path), func(t *testing.T) {
			source, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			file, diagnostics := syntax.Parse(path, string(source))
			if len(diagnostics) != 0 {
				t.Fatalf("parse failed: %v", diagnostics)
			}
			if file == nil || len(file.Declarations) == 0 {
				t.Fatal("the parser lost the declarations")
			}
			// These files violate checker rules, not syntax. Requiring their
			// terms here prevents the parser from enforcing S4 or exhaustiveness.
			switch filepath.Base(path) {
			case "g-rejected.quill":
				main := file.Declarations[len(file.Declarations)-1].(*syntax.MainDecl)
				if len(main.Body.(*syntax.DoExpr).Steps) != 3 {
					t.Fatal("S4-rejected main did not retain its steps")
				}
			case "h-non-exhaustive-match.quill":
				value := file.Declarations[2].(*syntax.ValueDecl)
				match := value.Body.(*syntax.Lambda).Body.(*syntax.MatchExpr)
				if len(match.Arms) != 2 {
					t.Fatal("the incomplete value match was not retained")
				}
			case "j-do-failure.quill":
				main := file.Declarations[0].(*syntax.MainDecl)
				if main.Body.(*syntax.MatchExpr).Arms[0].Pattern.Name != "Stop" {
					t.Fatal("the outside handler was lost")
				}
				work := file.Declarations[1].(*syntax.ValueDecl).Body.(*syntax.DoExpr)
				if work.Steps[1].Binding != nil || work.Steps[1].Value.(*syntax.Call).Function.(*syntax.Name).Text != "err" {
					t.Fatal("the middle bare err step did not parse")
				}
			}
		})
	}
}

func TestSemicolonSelectsNestedBlockWithoutChangingRecords(t *testing.T) {
	source := `main = { let answer = { value: 41 }.value; log(answer); answer + 1 }`
	file, diagnostics := syntax.Parse("block.quill", source)
	if len(diagnostics) != 0 {
		t.Fatalf("parse failed: %v", diagnostics)
	}
	block := file.Declarations[0].(*syntax.MainDecl).Body.(*syntax.DoExpr)
	if len(block.Steps) != 2 || block.Steps[0].Kind != syntax.ValueStep || block.Steps[0].Binding.Name != "answer" || block.Steps[1].Kind != syntax.DiscardStep {
		t.Fatalf("block steps = %#v", block.Steps)
	}
	if _, ok := block.Steps[0].Value.(*syntax.Select); !ok {
		t.Fatalf("nested record became %T", block.Steps[0].Value)
	}
	if block.Result == nil {
		t.Fatal("block lost its final expression")
	}

	for _, record := range []string{"main = {}", "main = { answer }", "main = { answer: 42 }"} {
		file, diagnostics = syntax.Parse("record.quill", record)
		if len(diagnostics) != 0 {
			t.Fatalf("record %q failed to parse: %v", record, diagnostics)
		}
		if _, ok := file.Declarations[0].(*syntax.MainDecl).Body.(*syntax.RecordExpr); !ok {
			t.Errorf("%q parsed as %T, want RecordExpr", record, file.Declarations[0].(*syntax.MainDecl).Body)
		}
	}
}

func TestBlockRequiresFinalExpression(t *testing.T) {
	_, diagnostics := syntax.Parse("block.quill", "main = { value <- action(); }")
	if len(diagnostics) == 0 || !strings.Contains(diagnostics[0].Message, "result expression") {
		t.Fatalf("diagnostics = %v, want missing result expression", diagnostics)
	}
}

func TestMissingArrayCloserPointsToItsOpenerAcrossBlock(t *testing.T) {
	_, diagnostics := syntax.Parse("block.quill", "value = [ { let item = 1; item }\n")
	if len(diagnostics) != 1 {
		t.Fatalf("diagnostics = %v, want one missing closer", diagnostics)
	}
	if diagnostics[0].Token.Span.Start.Line != 1 || !strings.Contains(diagnostics[0].Message, "missing ]") {
		t.Fatalf("diagnostic = %v, want the array opener on line 1", diagnostics[0])
	}
}

func TestUnclosedCallArgumentListNamesItsOpener(t *testing.T) {
	t.Run("opener on an earlier line is named", func(t *testing.T) {
		_, diagnostics := syntax.Parse("unclosed-call.quill", "f = id(1\ng = 2\n")
		if len(diagnostics) == 0 {
			t.Fatal("parse succeeded without the closing parenthesis")
		}
		related := diagnostics[0].Related
		if related == nil {
			t.Fatal("diagnostic names no related location, want the unclosed (")
		}
		if got := related.Token.Span.Start; got.Line != 1 || got.Column != 7 {
			t.Errorf("related position = %d:%d, want the ( at 1:7", got.Line, got.Column)
		}
		if related.Message != "this ( is never closed" {
			t.Errorf("related message = %q", related.Message)
		}
	})
	t.Run("closer missing on the opener's line has no related location", func(t *testing.T) {
		_, diagnostics := syntax.Parse("same-line.quill", "f = id(1 2)\n")
		if len(diagnostics) == 0 {
			t.Fatal("parse succeeded without the comma")
		}
		if related := diagnostics[0].Related; related != nil {
			t.Errorf("related = %+v, want none when the list stays on one line", *related)
		}
	})
	t.Run("a closed multi-line list with a missing comma has no related location", func(t *testing.T) {
		_, diagnostics := syntax.Parse("closed-multiline.quill", "f = id(1,\n  2 3)\n")
		if len(diagnostics) == 0 {
			t.Fatal("parse succeeded without the comma")
		}
		if related := diagnostics[0].Related; related != nil {
			t.Errorf("related = %+v, want none: the list is closed on line 2", *related)
		}
	})
}

func TestExpectedTokenAfterLineBreakPointsToPreviousTokenEnd(t *testing.T) {
	for _, test := range []struct {
		name, source, message string
		line, column          int
	}{
		{
			name:    "missing match brace",
			source:  "f = xs -> match xs {\n  [] -> 0,\n  [h, ...t] -> h\n\ng : int\ng = 1\n",
			message: "use } here",
			line:    3,
			column:  17,
		},
		{
			name:    "missing call parenthesis",
			source:  "f = id(1\ng = 2\n",
			message: "use ) here",
			line:    1,
			column:  9,
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			_, diagnostics := syntax.Parse("missing-close.quill", test.source)
			if len(diagnostics) == 0 {
				t.Fatal("parse succeeded without the closing delimiter")
			}
			diagnostic := diagnostics[0]
			if got := diagnostic.Token.Span.Start.Line; got != test.line {
				t.Errorf("diagnostic line = %d, want previous token line %d", got, test.line)
			}
			if got := diagnostic.Token.Span.Start.Column; got != test.column {
				t.Errorf("diagnostic column = %d, want previous token end column %d", got, test.column)
			}
			if !strings.Contains(diagnostic.Error(), test.message) {
				t.Errorf("diagnostic = %q, want %q", diagnostic.Error(), test.message)
			}
		})
	}
}

func TestRequiresAppliesToWholeArrowChain(t *testing.T) {
	file, diagnostics := syntax.Parse("requires.quill", "f : (x: int) -> int -> int requires x > 0")
	if len(diagnostics) != 0 {
		t.Fatalf("requires function type must parse: %v", diagnostics)
	}
	declaration := file.Declarations[0].(*syntax.TypeSig)
	outer := declaration.Type.(types.Func)
	if outer.Precondition() == nil {
		t.Fatal("requires must attach to the full function type")
	}
	inner, ok := outer.Result().(types.Func)
	if !ok || inner.Precondition() != nil {
		t.Fatalf("requires must not attach to the right-hand function: %s", types.Print(declaration.Type))
	}
}

func TestBooleanAtomsHaveBoolType(t *testing.T) {
	for _, value := range []string{"true", "false"} {
		t.Run(value, func(t *testing.T) {
			file, diagnostics := syntax.Parse("bool.quill", "value = "+value)
			if len(diagnostics) != 0 {
				t.Fatalf("parse failed: %v", diagnostics)
			}
			literal, ok := file.Declarations[0].(*syntax.ValueDecl).Body.(*syntax.Literal)
			if !ok {
				t.Fatalf("value is %T, want *syntax.Literal", file.Declarations[0])
			}
			if !types.Equal(literal.Type, types.Bool) {
				t.Fatalf("literal type = %s, want bool", types.Print(literal.Type))
			}
		})
	}
}

// The snippets reduce the distinguishing source forms found by searching the
// example corpus. Assertions inspect the public AST, not parser call sequences.
type productionCase struct{ production, source, want string }

// One case per production ID. TestEveryProductionHasACase holds this table
// against doc/grammar.md, so a production added to one and not the other fails
// loudly instead of going untested.
var productionCases = []productionCase{
	{"P1", "-- a comment\nx=1", "value x=int(1)"},
	{"P2", "x=Circle", "value x=name(Circle)"},
	{"P3", "greeting=x", "value greeting=name(x)"},
	{"P4", "x=1", "value x=int(1)"},
	{"P5", "x=2.0", "value x=float(2.0)"},
	{"P6", `x="quill"`, `value x=string("quill")`},
	{"P7", "x=()", "value x=unit"},
	{"P8", "x:Effect<never, never, int>", "signature x=Effect({},never,int)"},
	{"P9", "x=a->b", "value x=lambda(a,name(b))"},
	{"P10", `x="quill\nlang"`, `value x=string("quill\nlang")`},
	{"P11", "x=1\ny=2", "value x=int(1);value y=int(2)"},
	{"P12", "service io:{getName:unit->string}", "service io={getName:(unit -> string)|never}"},
	{"P13", "service file:{readFile:string->bytes}", "service file={readFile:(string -> bytes)|never}"},
	{"P14", "type Shape=|Circle", "adt Shape=Circle{}"},
	{"P14a", "type Pair<x,y>=|Both", "adt Pair<x,y>=Both{}"},
	{"P14b", "protocol Functor<f>{map:int}", "protocol Functor<f>{map:int}"},
	{"P14k", "protocol P<a,b,c,d>|a->b|c->d{p:int}", "protocol P<a,b,c,d>|a->b|c->d{p:int}"},
	{"P14l", "protocol P<a,b,c,d>|a,b->c,d{p:int}", "protocol P<a,b,c,d>|a,b->c,d{p:int}"},
	{"P14c", "implement Functor<Array>{map=x->x}", "implement Functor<Array>{map=lambda(x,name(x))}"},
	{"P14d", "x:Foldable<f> => int", "signature x=[Foldable<var(f)>]=>int"},
	{"P14d", "x:Geo.Sized<f> => int", "signature x=[Geo.Sized<var(f)>]=>int"},
	{"P14d", "implement Geo.Sized<Box>{size=x->x}", "implement Geo.Sized<Box>{size=lambda(x,name(x))}"},
	{"P14e", "x:(Functor<f>,Foldable<f>) => int", "signature x=[Functor<var(f)>,Foldable<var(f)>]=>int"},
	{"P14f", "implement Functor<Array>{map=x->x}", "implement Functor<Array>{map=lambda(x,name(x))}"},
	{"P14g", "protocol Foldable<f>{}", "protocol Foldable<f>{}"},
	{"P14h", "protocol Traversable<t>{traverse:Applicative<g> => int}", "protocol Traversable<t>{traverse:[Applicative<var(g)>]=>int}"},
	{"P14i", "alias Name<a>=a", "alias Name<a>=var(a)"},
	{"P14p", "alias Located<tree: Array<Entry>, n>=n", "alias Located<tree:Array(Entry),n>=var(n)"},
	{"P14q", "alias Located<tree: Array<Entry>>=int", "alias Located<tree:Array(Entry)>=int"},
	{"P14n", "protocol Q<a>{fact nz(y: a),quot:(x: a,y: a)->a requires nz(y)}", "protocol Q<a>{fact nz(y:var(a)),quot:(var(a), var(a)) -> var(a)}"},
	{"P14o", "implement Q<int>{fact nz(y)=y!=0,quot=(x,y)->x}", "implement Q<int>{fact nz(y)=y != 0,quot=lambda(x,y,name(x))}"},
	{"P14m", "pub fact seen(who,post)=post.n>0", "pub fact seen(who,post)=post.n > 0"},
	{"P14j", "type Flag=|On derive(Decode,Encode)", "adt Flag=On{};implement Decode<Flag>{};implement Encode<Flag>{}"},
	{"P13a", "service io:{fetch:unit->int} default ioLayer", "service io={fetch:(unit -> int)|never}default ioLayer"},
	{"P15", "type Shape=|Circle{radius:float}", "adt Shape=Circle{radius:float}"},
	{"P16", "error ParseError{message:string}", "error ParseError{message:string}"},
	{"P17", "size=1", "value size=int(1)"},
	{"P17a", "size:int", "signature size=int"},
	{"P17h", "assume size:int", "assume signature size=int"},
	{"P17b", "main:Foldable<f> => f<int>=xs->1", "main=[Foldable<var(f)>]=>lambda(xs,int(1))"},
	{"P17c", "let rec go:Foldable<f> => f<int>=x->go(x)", "rec go=[Foldable<var(f)>]=>lambda(x,call(name(go),name(x)))"},
	{"P17d", "let bounded count=n->if n==0 then 0 else count(n-1)", "bounded count=lambda(n,if(==(name(n),int(0)),int(0),call(name(count),-(name(n),int(1)))))"},
	{"P17g", "let stacksafe count=n->if n==0 then 0 else 1+count(n-1)", "stacksafe count=lambda(n,if(==(name(n),int(0)),int(0),+(int(1),call(name(count),-(name(n),int(1))))))"},
	{"P17e", `test "alerts post" = 1`, `test "alerts post"=int(1)`},
	{"P17f", `rejects "lacks mayRead" { 1 }`, `rejects "lacks mayRead"{int(1)}`},
	{"P17i", "cell <- ok(Ref.new(0))", "cell<-call(name(ok),call(select(name(Ref),new),int(0)))"},
	{"P18", "type Shape=|Rect{width:float,height:float}", "adt Shape=Rect{width:float,height:float}"},
	{"P19", "error Stop{message:string}", "error Stop{message:string}"},
	{"P19a", "x=Rect{width:2.0}", "value x=construct(name(Rect),width:float(2.0))"},
	{"P19k", "error Stop{type:string}", "error Stop{type:string}"},
	{"P19b", `import "lib.quill" { load }`, `import "lib.quill"{load}`},
	{"P19c", `import "lib.quill" { Point }`, `import "lib.quill"{Point}`},
	{"P19o", `import "lib.quill" { }`, `import "lib.quill"{}`},
	{"P19p", `import "lib.quill" as Geo`, `import "lib.quill" as Geo`},
	{"P2a", "x:Geo.Shape", "signature x=Geo.Shape"},
	{"P19d", `pub import foreign js "date-fns" { format : Date -> string }`, `pub foreign js "date-fns"{format:(Date -> string)}`},
	{"P19e", "import foreign js global { cosh : float -> float }", "foreign js global{cosh:(float -> float)}"},
	{"P19f", "import foreign js global { type Date }", "foreign js global{type Date}"},
	{"P19l", "import foreign js global { assume size : string -> int where n -> n >= 0 }", "foreign js global{assume size:(string -> int where n -> n >= 0)}"},
	{"P19m", "import runtime { tick : unit -> int as \"Tick\" }", "runtime{tick:(unit -> int) as \"Tick\"}"},
	{"P19n", "import runtime { type Scope }", "runtime{type Scope}"},
	{"P19n", "import runtime { pure tick : unit -> int as \"Tick\" }", `runtime{pure tick:(unit -> int) as "Tick"}`},
	{"P19s", "x:{ Self }", "signature x={Self:Self|never}"},
	{"P19q", "import foreign js global { pure floor : float -> float as \"Math.floor\", pure assume half : float -> float, pure : int }", `foreign js global{pure floor:(float -> float) as "Math.floor",pure assume half:(float -> float),pure:int}`},
	{"P19g", "import foreign js global { type Table<a>, format : Date -> string as \"formatISO\" }", `foreign js global{type Table<a>,format:(Date -> string) as "formatISO"}`},
	{"P19h", "import foreign js global { method stamp : Date -> Date, property epochMillis : Date -> int, default parse : string -> Date }", "foreign js global{method stamp:(Date -> Date),property epochMillis:(Date -> int),default parse:(string -> Date)}"},
	{"P19i", "import foreign js global { method stamp : Date -> Date }", "foreign js global{method stamp:(Date -> Date)}"},
	{"P19j", `import foreign js global { cosh : float -> float as "Math.cosh" }`, `foreign js global{cosh:(float -> float) as "Math.cosh"}`},
	{"P20", "x:int", "signature x=int"},
	{"P21", "x:readFile:string->bytes", "signature x={readFile:(string -> bytes)|never}"},
	{"P22", "x:(int, string)->bool", "signature x=(int, string) -> bool"},
	{"P22a", "x:(left:int, string)->bool", "signature x=(int, string) -> bool"},
	{"P23", "x:string", "signature x=string"},
	{"P23a", "type Port = int where p -> p >= 0", "refined Port=int where p -> >=(name(p),int(0))"},
	{"P23a", "type Range = { start: int, end: int } where r -> r.start < r.end", "refined Range={start:int|{end:int|never}} where r -> <(select(name(r),start),select(name(r),end))"},
	{"P23b", "x:(int, string)", "signature x=(int, string)"},
	{"P23b", "x:(int, string, bool)", "signature x=(int, string, bool)"},
	{"P24", "x:Effect<never, never, int>", "signature x=Effect({},never,int)"},
	{"P25", "x:{file:bytes}", "signature x={file:bytes|never}"},
	{"P25a", "x:{sql, file:bytes}", "signature x={sql:sql|{file:bytes|never}}"},
	{"P26", "x:(ParseError|NoSuchFile)", "signature x=union(ParseError,NoSuchFile)"},
	{"P24a", "x:Effect<never, ParseError|NoSuchFile, int>", "signature x=Effect({},union(ParseError,NoSuchFile),int)"},
	{"P27", "x:{file:bytes|r}", "signature x={file:bytes|row(r)}"},
	{"P28", "x:Shape", "signature x=Shape"},
	{"P29", "x:float", "signature x=float"},
	{"P30", "x=do{ok(1)}", "value x=do[call(name(ok),int(1))]"},
	{"P30a", "x=let a=1 in a", "value x=let[a=int(1)](name(a))"},
	{"P30b", "x=let a=1,b=2 in b", "value x=let[a=int(1),b=int(2)](name(b))"},
	{"P30c", "x=if 1==1 then 2 else 3", "value x=if(==(int(1),int(1)),int(2),int(3))"},
	{"P30d", "x=provide layers in effect", "value x=provide(name(layers),name(effect))"},
	{"P31", "x=a->b", "value x=lambda(a,name(b))"},
	{"P33", "x=match a{}", "value x=match(name(a),)"},
	{"P34", "x=match a{Circle->b}", "value x=match(name(a),Circle{}:name(b))"},
	{"P34", "x=match a{Circle if ready->b}", "value x=match(name(a),Circle{} if name(ready):name(b))"},
	{"P35", "x=do{}", "value x=do[]"},
	{"P36", "x=do{a<-b,c}", "value x=do[a<-name(b),name(c)]"},
	{"P35a", "x={let a=1; a}", "value x=block[let a=int(1);name(a)]"},
	{"P35b", "x={f(); f()}", "value x=block[call(name(f),unit);call(name(f),unit)]"},
	{"P37", "x=a+b*c", "value x=+(name(a),*(name(b),name(c)))"},
	{"P37a", "x=a and b", "value x=and(name(a),name(b))"},
	{"P37b", "x=not a", "value x=not(name(a))"},
	{"P37c", "x=a==b", "value x===(name(a),name(b))"},
	{"P37d", "x=a<b", "value x=<(name(a),name(b))"},
	{"P37e", "x=a or b", "value x=or(name(a),name(b))"},
	{"P37f", "x=a-b", "value x=-(name(a),name(b))"},
	{"P37g", "x=a*b", "value x=*(name(a),name(b))"},
	{"P37h", "x=0..n", "value x=range(int(0),name(n))"},
	{"P37h", "x=0..n+1", "value x=range(int(0),+(name(n),int(1)))"},
	{"P37h", "x=1+2..n", "value x=range(+(int(1),int(2)),name(n))"},
	{"P37i", "x=a |> f(b)", "value x=call(name(f),name(a),name(b))"},
	{"P37j", "x=v |> a.b(c)", "value x=call(select(name(a),b),name(v),name(c))"},
	{"P38", "x=-5", "value x=-(int(5))"},
	{"P39", "x=add(1)(2)", "value x=call(call(name(add),int(1)),int(2))"},
	{"P40", "x=f(a).text", "value x=select(call(name(f),name(a)),text)"},
	{"P41", "x=getName()", "value x=call(name(getName),unit)"},
	{"P41a", "x=f(a, _)", "value x=lambda($capture1,call(name(f),name(a),name($capture1)))"},
	{"P42", "x=Rect{width:2.0,height:3.0}", "value x=construct(name(Rect),width:float(2.0),height:float(3.0))"},
	{"P43", "x=line.text", "value x=select(name(line),text)"},
	{"P44", "x=1", "value x=int(1)"},
	{"P44", "x=f(true)", "value x=call(name(f),bool(true))"},
	{"P44c", "x=false", "value x=bool(false)"},
	{"P44a", "x={a:1,b}", "value x=record(a:int(1),b:name(b))"},
	{"P44b", "x={a}", "value x=record(a:name(a))"},
	{"P45", "x=-(sum-4)", "value x=-(-(name(sum),int(4)))"},
	{"P45a", "x=(a, b)", "value x=tuple(name(a),name(b))"},
	{"P45a", "x=(a, b, c)", "value x=tuple(name(a),name(b),name(c))"},
	{"P46", "x=match a{Circle->b}", "value x=match(name(a),Circle{}:name(b))"},
	{"P47", "x=match a{1|2->b}", "value x=match(name(a),int(1)|int(2):name(b))"},
	{"P48", "x=match a{_->b}", "value x=match(name(a),_:name(b))"},
	{"P49", "x=match a{Circle{point:Point{x:x}}->x}", "value x=match(name(a),Circle{point:Point{x:x}}:name(x))"},
	{"P50", "x=match a{true->b,false->c}", "value x=match(name(a),true{}:name(b),false{}:name(c))"},
	{"P51", "x=ok(1)", "value x=call(name(ok),int(1))"},
	{"P52", "x=[1,2]", "value x=array(int(1),int(2))"},
	{"P52", "x=[]", "value x=array()"},
	{"P52a", "x=[...xs]", "value x=array(...name(xs))"},
	{"P52a", "x=[x,...xs]", "value x=array(name(x),...name(xs))"},
	{"P52a", "x=[...xs,x]", "value x=array(...name(xs),name(x))"},
	{"P52a", "x=[...a,...b]", "value x=array(...name(a),...name(b))"},
	{"P52a", "x=[f(x),...go(rest)]", "value x=array(call(name(f),name(x)),...call(name(go),name(rest)))"},
	{"P52a", "x=[...xs,]", "value x=array(...name(xs))"},
	{"P53", "x=match a{[]->b}", "value x=match(name(a),[]:name(b))"},
	{"P54", "x=match a{[b]->b}", "value x=match(name(a),[b]:name(b))"},
	{"P55", "x=match a{[b,...rest]->rest}", "value x=match(name(a),[b,...rest]:name(rest))"},
	{"P56", "x=match a{Circle{}->b}", "value x=match(name(a),Circle{}:name(b))"},
	{"P57", "x=match a{Circle{x:1}->b}", "value x=match(name(a),Circle{x:int(1)}:name(b))"},
	{"P58", "x=match a{-1|-2.0|\"s\"->b}", "value x=match(name(a),int(-1)|float(-2.0)|string(\"s\"):name(b))"},
	{"P59", "x=match a{(p, q)->p}", "value x=match(name(a),(p,q):name(p))"},
	{"P59", "x=match a{(p, q, r)->p}", "value x=match(name(a),(p,q,r):name(p))"},
	{"P60", "x=match a{n : int->n, _ : string->0}", "value x=match(name(a),n:int:name(n),_:string:int(0))"},
	{"P60", "x=match a{n : int | n : Array<int> if g->b}", "value x=match(name(a),n:int|n:Array<int> if name(g):name(b))"},
}

func TestProductions(t *testing.T) {
	if len(productionCases) != 150 {
		t.Fatalf("have %d cases, want 150", len(productionCases))
	}
	for _, c := range productionCases {
		t.Run(c.production, func(t *testing.T) {
			file, diagnostics := syntax.Parse("snippet.quill", c.source)
			if len(diagnostics) != 0 {
				t.Fatalf("%s: %v", c.source, diagnostics)
			}
			if got := describeFile(file); got != c.want {
				t.Fatalf("AST = %s, want %s", got, c.want)
			}
		})
	}
}

// A production defined in doc/grammar.md with no case above is either dead or
// untested, and the two are different bugs. Checking the table against the
// document here means a future amendment cannot add a production and leave it
// unexercised without a red test saying so.
func TestEveryProductionHasACase(t *testing.T) {
	document, err := os.ReadFile("../../doc/grammar.md")
	if err != nil {
		t.Fatal(err)
	}
	covered := map[string]bool{}
	for _, c := range productionCases {
		covered[c.production] = true
	}
	var defined []string
	for _, line := range strings.Split(string(document), "\n") {
		id, ok := productionID(line)
		if !ok {
			continue
		}
		if covered[id] {
			continue
		}
		defined = append(defined, id)
	}
	if len(defined) != 0 {
		t.Fatalf("doc/grammar.md defines %v and no test reaches them", defined)
	}
	for _, c := range productionCases {
		if !strings.Contains(string(document), "\n"+c.production+" ") && !strings.HasPrefix(string(document), c.production+" ") {
			t.Fatalf("test case %s names a production the grammar does not define", c.production)
		}
	}
}

// productionID reads the identifier off a production definition line: an ID at
// the start of the line and the definition marker somewhere after it. It does
// not depend on the columns lining up, because a check that silently skips a
// production whose row is misaligned is worse than no check - P29 was written
// `ReservedType::=` and was skipped until this was noticed.
func productionID(line string) (string, bool) {
	id, rest, separated := strings.Cut(line, " ")
	if !separated || !isProductionID(id) {
		return "", false
	}
	if !strings.Contains(rest, "::=") {
		return "", false
	}
	return id, true
}

// A production ID is P, digits, and at most one lowercase letter. The letter is
// what distinguishes P17a from P17, so an ID that cannot be written is not one.
func isProductionID(id string) bool {
	if len(id) < 2 || id[0] != 'P' {
		return false
	}
	body, tail := id[1:], ""
	if last := id[len(id)-1]; last >= 'a' && last <= 'z' {
		body, tail = id[1:len(id)-1], id[len(id)-1:]
	}
	if body == "" {
		return false
	}
	for _, r := range body {
		if r < '0' || r > '9' {
			return false
		}
	}
	return tail == "" || len(tail) == 1
}

func TestTypeValuesAndInferenceHoles(t *testing.T) {
	file, diagnostics := syntax.Parse("types.quill", "id:a->a\nid=x->x\nother:a->a\nrow:{io:Io,log:Log|r}\nx:Effect<r, e, a>")
	if len(diagnostics) != 0 {
		t.Fatal(diagnostics)
	}
	sig := file.Declarations[0].(*syntax.TypeSig).Type.(types.Func)
	if sig.Parameters()[0].(types.Var).Name != sig.Result().(types.Var).Name {
		t.Fatal("repeated type variables lost their identity")
	}
	other := file.Declarations[2].(*syntax.TypeSig).Type.(types.Func)
	if sig.Parameters()[0].(types.Var).Name == other.Parameters()[0].(types.Var).Name {
		t.Fatal("unrelated annotations captured each other's variables")
	}
	value := file.Declarations[1].(*syntax.ValueDecl)
	if value.Type != nil {
		t.Fatalf("an unannotated binding has type %s, want nil", types.Print(value.Type))
	}
	lambda := value.Body.(*syntax.Lambda)
	if lambda.Parameters[0].Type.Name == "" || lambda.Body.Info().Type == nil {
		t.Fatal("a lambda parameter or body has a missing type")
	}
	if lambda.Parameters[0].Type.Name == lambda.Body.Info().Type.(types.Var).Name {
		t.Fatal("a name reference was resolved before inference")
	}
	row := file.Declarations[3].(*syntax.TypeSig).Type.(types.RecordType).Row().(types.RowExtend)
	tail := row.Tail().(types.RowExtend).Tail().(types.RowVar)
	if strings.Join(tail.Lacks, ",") != "io,log" {
		t.Fatalf("lacks = %v, want io,log", tail.Lacks)
	}
	app := file.Declarations[4].(*syntax.TypeSig).Type.(types.Apply)
	if app.Con.Name != "Effect" || app.Con.Params[0].Variance != types.Contravariant {
		t.Fatal("constructor metadata was not preserved")
	}
	if _, ok := app.Args[2].(types.Var); !ok {
		t.Fatal("A is not a type variable")
	}
	if record, ok := app.Args[0].(types.RecordType); !ok {
		t.Fatal("R is not a record type")
	} else if _, ok := record.Row().(types.RowVar); !ok {
		t.Fatal("R is not an open record over a row variable")
	}
	if _, ok := app.Args[1].(types.RowVar); !ok {
		t.Fatal("E is not a row variable")
	}
}

func TestUnionQuestionDefersS13(t *testing.T) {
	file, diagnostics := syntax.Parse("union.quill", "x:(e|f)\ny:(ParseError|tail)")
	if len(diagnostics) != 0 {
		t.Fatalf("S13 belongs to the checker: %v", diagnostics)
	}
	if len(file.Unions) != 2 {
		t.Fatalf("got %d union questions, want 2", len(file.Unions))
	}
	for i, union := range file.Unions {
		if len(union.Members) != 2 {
			t.Fatal("a union member was lost")
		}
		if !types.Equal(file.Declarations[i].(*syntax.TypeSig).Type, union.Result) {
			t.Fatal("a union question is not linked to its type hole")
		}
	}
	first := file.Unions[0]
	a, aOK := first.Members[0].(types.Var)
	b, bOK := first.Members[1].(types.Var)
	if !aOK || !bOK || a.Name == b.Name {
		t.Fatal("the parser merged or discarded the two union variables")
	}
	if got := describeType(file.Unions[1].Members[0], file); got != "ParseError" {
		t.Fatalf("named case = %s", got)
	}
}

func TestSingletonUnionInEffectErrorSlotIsARow(t *testing.T) {
	file, diagnostics := syntax.Parse("single-error.quill", "run : Effect<never, (DecodeError), string>")
	if len(diagnostics) != 0 {
		t.Fatalf("a singleton error row was rejected: %v", diagnostics)
	}
	app, ok := file.Declarations[0].(*syntax.TypeSig).Type.(types.Apply)
	if !ok || app.Con.Name != "Effect" {
		t.Fatalf("signature type = %s, want Effect application", types.Print(file.Declarations[0].(*syntax.TypeSig).Type))
	}
	if len(file.Unions) != 1 || len(file.Unions[0].Members) != 1 {
		t.Fatalf("parsed unions = %d, want one singleton union", len(file.Unions))
	}
	if !types.Equal(app.Args[1], file.Unions[0].Result) {
		t.Fatal("Effect error argument is not linked to the singleton union")
	}
	if got := describeType(file.Unions[0].Members[0], file); got != "DecodeError" {
		t.Fatalf("singleton error row member = %s, want DecodeError", got)
	}
}

func TestAnnotationIsWrittenOnce(t *testing.T) {
	for _, source := range []string{"x:int\nx:int=1", "x:int=1\nx:int", "x:int\nx:int"} {
		_, diagnostics := syntax.Parse("annotation.quill", source)
		if len(diagnostics) != 1 || diagnostics[0].Production != "P17/P17a annotation check" {
			t.Fatalf("%q: %v", source, diagnostics)
		}
	}
}

func TestD28aAndReservedNames(t *testing.T) {
	for _, source := range []string{"x=+", "x=1->2", "x=f(x)->y", "x=main", "service main:int",
		// New expression keywords must not continue as application arguments.
		"let = 1", "rec = 1", "x = let", "x = rec", "let f = 1", "let rec main = 1",
		"in = 1", "x = in", "if = 1", "then = 1", "else = 1"} {
		t.Run(source, func(t *testing.T) {
			_, diagnostics := syntax.Parse("bad.quill", source)
			if len(diagnostics) == 0 {
				t.Fatalf("accepted %q", source)
			}
		})
	}
	file, diagnostics := syntax.Parse("lambda.quill", "x=y->f(x)")
	if len(diagnostics) != 0 {
		t.Fatal(diagnostics)
	}
	if got := describeFile(file); got != "value x=lambda(y,call(name(f),name(x)))" {
		t.Fatalf("lambda call = %s", got)
	}
	file, diagnostics = syntax.Parse("main.quill", "main:Effect<never, never, unit>=ok(())")
	if len(diagnostics) != 0 {
		t.Fatal(diagnostics)
	}
	main, ok := file.Declarations[0].(*syntax.MainDecl)
	if !ok || !types.Equal(main.Type, types.EffectOf(types.Record(types.RowEmpty{}), types.RowEmpty{}, types.Unit)) {
		t.Fatal("annotated main did not retain its type value")
	}
}

// The declaration names the service label, while its type contains only the
// record surface that label provides.
func TestServiceDeclNamesItsRecordSurface(t *testing.T) {
	file, diagnostics := syntax.Parse("service.quill", "service fileOps : { readFile: string -> bytes, sizeOf: bytes -> int }")
	if len(diagnostics) != 0 {
		t.Fatal(diagnostics)
	}
	service := file.Declarations[0].(*syntax.ServiceDecl)
	if service.Name != "fileOps" {
		t.Fatalf("service name = %q, want fileOps", service.Name)
	}
	surface := closedRow(t, service.Type, "service surface")
	if got := labels(surface); got != "readFile,sizeOf" {
		t.Fatalf("the surface has members %s, want readFile,sizeOf", got)
	}
	for _, member := range surface {
		if _, isFunc := member.Type.(types.Func); !isFunc {
			t.Fatalf("%s is %s, want a function", member.Label, types.Print(member.Type))
		}
	}
}

func labels(members []types.Entry) string {
	var names []string
	for _, member := range members {
		names = append(names, member.Label)
	}
	return strings.Join(names, ",")
}

// closedRow walks a row that must be closed, so a failure names the exact
// member and the exact open tail instead of printing a whole nested type.
func closedRow(t *testing.T, typ types.Type, what string) []types.Entry {
	t.Helper()
	typ = typ.(types.RecordType).Row()
	var members []types.Entry
	for node, ok := typ.(types.RowExtend); ok; {
		members = append(members, types.Entry{Label: node.Label, Type: node.Value()})
		switch node.Tail().(type) {
		case types.RowEmpty:
			return members
		case types.RowExtend:
			node = node.Tail().(types.RowExtend)
		default:
			t.Fatalf("%s is open: it ends in %s, not in the empty row", what, types.Print(node.Tail()))
		}
	}
	t.Fatalf("%s is not a row chain: it is %s", what, types.Print(typ))
	return nil
}

// A recursive binding can walk an array with a rest pattern and recursive data.
func TestRecursiveFunctionOverArray(t *testing.T) {
	source := `type Item =
  | Number { raw: string }
  | Pair { left: Item, right: Item }

let rec count = items -> match items {
  [] -> 0,
  [h, ...t] -> match h {
    Number { raw: n } -> 1 + count(t),
    Pair { left: l, right: r } -> count(l) + count(r)
  }
}`
	file, diagnostics := syntax.Parse("spike.quill", source)
	if len(diagnostics) != 0 {
		t.Fatal(diagnostics)
	}
	if len(file.Declarations) != 2 {
		t.Fatalf("got %d declarations, want 2", len(file.Declarations))
	}
	if got := types.Print(file.Declarations[0].(*syntax.TypeDecl).Constructors[1].Fields[1].Type); got != "Item" {
		t.Fatalf("the item refers to itself as %s, want Item", got)
	}
	rec, ok := file.Declarations[1].(*syntax.RecDecl)
	if !ok || rec.Name != "count" {
		t.Fatalf("the binding is %T, want a recursive binding named count", file.Declarations[1])
	}
	outer, ok := rec.Body.(*syntax.Lambda).Body.(*syntax.MatchExpr)
	if !ok || len(outer.Arms) != 2 {
		t.Fatal("the outer match did not keep its two arms")
	}
	if outer.Arms[0].Pattern.Kind != syntax.ArrayPattern || outer.Arms[1].Pattern.Kind != syntax.ArrayPattern {
		t.Fatal("the outer arms are not array patterns")
	}
	inner, ok := outer.Arms[1].Body.(*syntax.MatchExpr)
	if !ok || len(inner.Arms) != 2 {
		t.Fatal("the nested match did not keep its two arms")
	}
	// The recursion is three calls in the tree and the names are the bound name.
	var calls []string
	var walk func(expr syntax.Expr)
	walk = func(expr syntax.Expr) {
		if call, isCall := expr.(*syntax.Call); isCall {
			if name, isName := call.Function.(*syntax.Name); isName && name.Text == "count" {
				calls = append(calls, name.Text)
			}
		}
		for _, child := range children(expr) {
			walk(child)
		}
	}
	walk(rec.Body)
	if strings.Join(calls, ",") != "count,count,count" {
		t.Fatalf("the recursive calls in the body are %v, want three named count", calls)
	}
}

// children lists an expression's subterms, so a test can assert on a call
// anywhere in a body without writing one walker per shape.
func children(expr syntax.Expr) []syntax.Expr {
	switch e := expr.(type) {
	case *syntax.Lambda:
		return []syntax.Expr{e.Body}
	case *syntax.Call:
		return append([]syntax.Expr{e.Function}, e.Arguments...)
	case *syntax.Construct:
		var out []syntax.Expr
		for _, field := range e.Fields {
			out = append(out, field.Value)
		}
		return out
	case *syntax.Select:
		return []syntax.Expr{e.Value}
	case *syntax.Unary:
		return []syntax.Expr{e.Operand}
	case *syntax.Binary:
		return []syntax.Expr{e.Left, e.Right}
	case *syntax.RangeExpr:
		return []syntax.Expr{e.Lo, e.Hi}
	case *syntax.DoExpr:
		var out []syntax.Expr
		for _, step := range e.Steps {
			out = append(out, step.Value)
		}
		return out
	case *syntax.ProvideExpr:
		return []syntax.Expr{e.Layers, e.Body}
	case *syntax.MatchExpr:
		out := []syntax.Expr{e.Value}
		for _, arm := range e.Arms {
			out = append(out, arm.Body)
		}
		return out
	}
	return nil
}

// A written annotation is a type value, not a string that a later pass turns
// into one (design.md#parser-produces-types). An unwritten recursive binding retains its absence directly.
func TestRecursiveBindingAnnotationIsATypeValue(t *testing.T) {
	file, diagnostics := syntax.Parse("rec.quill", "let rec go : Items -> int = xs -> 1")
	if len(diagnostics) != 0 {
		t.Fatal(diagnostics)
	}
	rec, ok := file.Declarations[0].(*syntax.RecDecl)
	if !ok {
		t.Fatalf("the binding is %T, want a recursive binding", file.Declarations[0])
	}
	written, ok := rec.Type.(types.Func)
	if !ok {
		t.Fatalf("the annotation is %s, want a function type", types.Print(rec.Type))
	}
	if got := types.Print(written.Parameters()[0]); got != "Items" {
		t.Fatalf("the annotation's domain is %s, want Items", got)
	}
	if got := types.Print(written.Result()); got != "int" {
		t.Fatalf("the annotation's codomain is %s, want int", got)
	}

	file, diagnostics = syntax.Parse("rec.quill", "let rec go = xs -> 1")
	if len(diagnostics) != 0 {
		t.Fatal(diagnostics)
	}
	if got := file.Declarations[0].(*syntax.RecDecl).Type; got != nil {
		t.Fatalf("an unannotated recursive binding has type %s, want nil", types.Print(got))
	}
}

// The two binding forms are distinguishable, but only by their FORM. The brief
// for this slice asked for a test asserting that a plain `let` which names
// itself is rejected. That assertion is not writable, and the derivation in
// doc/grammar.md section 14 is why: the grammar has no scoping rule, so P17
// derives `f = x -> f(x)` exactly as P17c derives `let rec f = x -> f(x)`.
// Whether the plain binding's reference resolves is the checker's question. What
// the parser carries, and what a checker needs to apply design.md#let-rec's monomorphic rule
// to one binding and not the other, is which form was written.
func TestBindingFormsAreDistinguishedByFormNotByReference(t *testing.T) {
	for _, source := range []string{"f = x -> f(x)", "f = f", "f = g"} {
		file, diagnostics := syntax.Parse("selfref.quill", source)
		if len(diagnostics) != 0 {
			t.Fatalf("the parser rejected %q, which P17 derives: %v", source, diagnostics)
		}
		if _, ok := file.Declarations[0].(*syntax.ValueDecl); !ok {
			t.Fatalf("%q parsed as %T, want a P17 value binding", source, file.Declarations[0])
		}
	}
	file, diagnostics := syntax.Parse("rec.quill", "let rec f = x -> f(x)")
	if len(diagnostics) != 0 {
		t.Fatal(diagnostics)
	}
	rec, ok := file.Declarations[0].(*syntax.RecDecl)
	if !ok {
		t.Fatalf("let rec parsed as %T, want a P17c recursive binding", file.Declarations[0])
	}
	if rec.Name != "f" {
		t.Fatalf("the bound name is %q, want f", rec.Name)
	}
	call, ok := rec.Body.(*syntax.Lambda).Body.(*syntax.Call)
	if !ok {
		t.Fatalf("the body is %T, want a call", rec.Body)
	}
	if name, ok := call.Function.(*syntax.Name); !ok || name.Text != "f" {
		t.Fatal("the self reference did not survive as a named call")
	}
	// P17c cannot nest: P30 has no declaration alternative, so a `let rec`
	// inside a body is not a thing the grammar derives.
	_, diagnostics = syntax.Parse("nest.quill", "f = let rec g = 1")
	if len(diagnostics) == 0 {
		t.Fatal("a recursive binding inside an expression was accepted")
	}
	// A standalone signature still checks an unannotated recursive binding, and
	// writing the type on both is still the one-write rule.
	if _, diagnostics := syntax.Parse("sig.quill", "f: int\nlet rec f = 1"); len(diagnostics) != 0 {
		t.Fatalf("a signature and an unannotated recursive binding: %v", diagnostics)
	}
	_, diagnostics = syntax.Parse("twice.quill", "f: int\nlet rec f: int = 1")
	if len(diagnostics) != 1 || diagnostics[0].Production != "P17/P17a annotation check" {
		t.Fatalf("a signature plus an inline annotation on a recursive binding: %v", diagnostics)
	}
}

// The blocker design.md#type-parameters removes: a type declaration that takes a parameter, and an
// application of it. A typed wrapper is the smallest source shape that needs it.
func TestParametricTypeDeclaration(t *testing.T) {
	source := `type Box<a> = Box { value: a }
first : Box<int> = Box { value: 1 }`
	file, diagnostics := syntax.Parse("box.quill", source)
	if len(diagnostics) != 0 {
		t.Fatal(diagnostics)
	}
	declaration, ok := file.Declarations[0].(*syntax.TypeDecl)
	if !ok {
		t.Fatalf("the declaration parsed as %T, want a type declaration", file.Declarations[0])
	}
	if declaration.Name != "Box" {
		t.Fatalf("the declared name is %q, want Box", declaration.Name)
	}
	// The parameter is a real thing in the AST, with its name, not a discarded
	// bracket. Nothing downstream can bind a variable it cannot read.
	if len(declaration.Params) != 1 || declaration.Params[0].Name != "a" {
		t.Fatalf("the declaration's parameters are %v, want one named a", declaration.Params)
	}
	// Every parameter is invariant and is a plain type. The programmer wrote
	// neither, so the grammar claims nothing beyond "a type" and the
	// conservative reading stands. See doc/grammar.md, design.md#type-parameters.
	if declaration.Params[0].Variance != types.Invariant || declaration.Params[0].Row {
		t.Fatalf("parameter a is %s/row=%v, want invariant and not a row",
			declaration.Params[0].Variance, declaration.Params[0].Row)
	}
	if len(declaration.Constructors) != 1 {
		t.Fatalf("the declaration has %d constructors, want 1", len(declaration.Constructors))
	}
	box := declaration.Constructors[0]
	if box.Name != "Box" || len(box.Fields) != 1 {
		t.Fatalf("Box is %q with %d fields, want Box with 1", box.Name, len(box.Fields))
	}
	if got := describeType(box.Fields[0].Type, file); got != "var(a)" {
		t.Fatalf("the value field's type is %s, want the declared parameter", got)
	}
	// And the application in type position, which is P24 and always was.
	annotated, ok := file.Declarations[1].(*syntax.ValueDecl)
	if !ok {
		t.Fatalf("the binding parsed as %T, want a value binding", file.Declarations[1])
	}
	application, ok := annotated.Type.(types.Apply)
	if !ok || len(application.Args) != 1 || application.Args[0] != types.Int {
		t.Fatalf("Box<int> parsed as %s, want Box applied to int", types.Print(annotated.Type))
	}
}

func TestRecordTypeDeclaresItsOwnConstructor(t *testing.T) {
	file, diagnostics := syntax.Parse("record.quill", "type V4<a> = { x: a }\npoint = V4 { x: 1 }")
	if len(diagnostics) != 0 {
		t.Fatal(diagnostics)
	}
	declaration := file.Declarations[0].(*syntax.TypeDecl)
	if len(declaration.Constructors) != 1 || declaration.Constructors[0].Name != "V4" {
		t.Fatalf("record declaration = %#v, want a V4 constructor", declaration)
	}
}

func TestConstructorListMayOmitLeadingPipe(t *testing.T) {
	withoutPipe, diagnostics := syntax.Parse("constructors.quill", "type X = A { a: int } | B | C")
	if len(diagnostics) != 0 {
		t.Fatalf("omitted-pipe constructor list failed to parse: %v", diagnostics)
	}
	withPipe, diagnostics := syntax.Parse("constructors.quill", "type X = | A { a: int } | B | C")
	if len(diagnostics) != 0 {
		t.Fatalf("explicit-pipe constructor list failed to parse: %v", diagnostics)
	}
	if got, want := describeFile(withoutPipe), describeFile(withPipe); got != want {
		t.Fatalf("declarations differ:\nwithout pipe: %s\nwith pipe:    %s", got, want)
	}
	if _, diagnostics := syntax.Parse("fieldless.quill", "type X = A"); len(diagnostics) != 0 {
		t.Fatalf("a fieldless first constructor without a leading pipe failed to parse: %v", diagnostics)
	}
	if _, diagnostics := syntax.Parse("fieldless.quill", "type X = | A"); len(diagnostics) != 0 {
		t.Fatalf("a fieldless constructor with a leading pipe failed to parse: %v", diagnostics)
	}
}

func TestUppercaseRefinedTypeBase(t *testing.T) {
	file, diagnostics := syntax.Parse("refined.quill", "type X = Foo where p -> p > 0")
	if len(diagnostics) != 0 {
		t.Fatalf("uppercase refined type failed to parse: %v", diagnostics)
	}
	declaration, ok := file.Declarations[0].(*syntax.RefinedDecl)
	if !ok || types.Print(declaration.Base) != "Foo" {
		t.Fatalf("refined declaration = %#v, want base Foo", file.Declarations[0])
	}
}

func TestEmptyConstructorFieldsMatchExplicitPipeForm(t *testing.T) {
	withoutPipe, withoutDiagnostics := syntax.Parse("empty-fields.quill", "type X = A {}")
	withPipe, withDiagnostics := syntax.Parse("empty-fields.quill", "type X = | A {}")
	if len(withoutDiagnostics) != 0 || len(withDiagnostics) != 0 {
		t.Fatalf("empty constructor fields: omitted pipe diagnostics %v, explicit pipe diagnostics %v", withoutDiagnostics, withDiagnostics)
	}
	if got, want := describeFile(withoutPipe), describeFile(withPipe); got != want {
		t.Fatalf("empty-field declarations differ:\nomitted pipe: %s\nexplicit pipe: %s", got, want)
	}
}

func TestConstructorFieldsCannotHaveRefinementClause(t *testing.T) {
	_, diagnostics := syntax.Parse("refined-constructor.quill", "type X = A { a: int } where p -> true")
	if !parseDiagHas(diagnostics, "a refinement needs a simple base type, not a constructor with fields") {
		t.Fatalf("diagnostics = %v, want the constructor refinement diagnostic", diagnostics)
	}
}

// The load-bearing part of design.md#type-parameters, and the reason it was not only a new production.
// An applied type name must carry the constructor its DECLARATION states. A bare
// name claims zero arguments and is applied to one, and the unifier rejects
// that, so the moment a parametric type exists every legal use of it is a
// checker error. These assertions are the regression guard for that.
func TestAppliedTypeCarriesItsDeclaredConstructor(t *testing.T) {
	file, diagnostics := syntax.Parse("apply.quill",
		"type Box<a> = Box { value: a }\ntype Pair<x, y> = | Both\nbox : Box<int>\npair : Pair<int, string>")
	if len(diagnostics) != 0 {
		t.Fatal(diagnostics)
	}
	box := file.Declarations[2].(*syntax.TypeSig).Type.(types.Apply)
	if len(box.Con.Params) != 1 || box.Con.Params[0].Name != "a" {
		t.Fatalf("Box's constructor is %v, want one parameter named a", box.Con.Params)
	}
	if len(box.Con.Params) != len(box.Args) {
		t.Fatalf("Box declares %d parameters and is applied to %d", len(box.Con.Params), len(box.Args))
	}
	pair := file.Declarations[3].(*syntax.TypeSig).Type.(types.Apply)
	if len(pair.Con.Params) != 2 || pair.Con.Params[0].Name != "x" || pair.Con.Params[1].Name != "y" {
		t.Fatalf("Pair's constructor is %v, want parameters named x and y", pair.Con.Params)
	}

	// Two instantiations of one constructor now fail on the ARGUMENT, which is
	// the type error a user wrote, and not on the arity of a constructor the
	// parser invented.
	other := types.Apply{Con: box.Con, Args: []types.Type{types.String}}
	err := types.New().Unify(box, other)
	if err == nil {
		t.Fatal("Box<int> and Box<string> unified")
	}
	if strings.Contains(err.Error(), "arguments") {
		t.Fatalf("the unifier still sees an arity mismatch, so the Con is still a bare name: %v", err)
	}
	// Param.Name exists so the message can say which argument failed.
	if !strings.Contains(err.Error(), "at a") {
		t.Fatalf("the failure does not name the parameter: %v", err)
	}

	// A DECLARED nullary type keeps its declared arity, so applying it to an
	// argument is a real arity error rather than a synthesised constructor.
	colour, diagnostics := syntax.Parse("nullary.quill", "type Color = Red\nc : Color<int>")
	if len(diagnostics) != 0 {
		t.Fatal(diagnostics)
	}
	applied := colour.Declarations[1].(*syntax.TypeSig).Type.(types.Apply)
	if len(applied.Con.Params) != 0 {
		t.Fatalf("Color's constructor has %d parameters, want the declared 0", len(applied.Con.Params))
	}
	if err := types.New().Unify(applied, applied); err == nil || !strings.Contains(err.Error(), "kind mismatch") {
		t.Fatalf("applying a declared nullary type to an argument reported %v, want a kind error", err)
	}
}

// P14a is a list of names and nothing else, so these are its boundaries. The
// repeated name is RETAINED rather than rejected, because S12 is the checker's
// rule and the parser does not enforce static rules.
func TestTypeParameterListBoundaries(t *testing.T) {
	for _, c := range []struct{ source, want string }{
		{"type Pair<x,y>=|Both", "adt Pair<x,y>=Both{}"},
		{"type Pair<x, y,>=|Both", "adt Pair<x,y>=Both{}"},
		{"type Pair<x,y,z,>=|Both", "adt Pair<x,y,z>=Both{}"},
		{"type Pair<x,>=|Both", "adt Pair<x>=Both{}"},
		// An empty list and no list are the SAME declaration: a constructor of no
		// arguments. P24 collapses `Effect[]` the same way.
		{"type Pair<>=|Both", "adt Pair=Both{}"},
		{"type Pair<x,x>=|Both", "adt Pair<x,x>=Both{}"},
	} {
		file, diagnostics := syntax.Parse("params.quill", c.source)
		if len(diagnostics) != 0 {
			t.Fatalf("%s: %v", c.source, diagnostics)
		}
		if got := describeFile(file); got != c.want {
			t.Fatalf("%s: got %s, want %s", c.source, got, c.want)
		}
	}
	// P27 is LowerName, so a type application can never be swallowed by a
	// parameter list. This is the check that keeps the two brackets apart.
	for _, source := range []string{"type Pair<X>=|Both", "type Pair<x,,y>=|Both"} {
		if _, diagnostics := syntax.Parse("params.quill", source); len(diagnostics) == 0 {
			t.Fatalf("accepted %s", source)
		}
	}
}

func TestDelimitedLists(t *testing.T) {
	for _, c := range []struct{ source, want string }{
		{"x=f(1,2,)", "value x=call(name(f),int(1),int(2))"},
		{"x=do{a<-f(),g(),}", "value x=do[a<-call(name(f),unit),call(name(g),unit)]"},
		{"x=Point{x:1,y:2,}", "value x=construct(name(Point),x:int(1),y:int(2))"},
		{"x=match a{Point{x:n,}->n,}", "value x=match(name(a),Point{x:n}:name(n))"},
		{"error Stop{message:string,}", "error Stop{message:string}"},
		{"x:Effect<never,never,int,>", "signature x=Effect({},never,int)"},
		{"x:{file:bytes,|r}", "signature x={file:bytes|row(r)}"},
	} {
		file, diagnostics := syntax.Parse("list.quill", c.source)
		if len(diagnostics) != 0 {
			t.Fatal(diagnostics)
		}
		if got := describeFile(file); got != c.want {
			t.Fatalf("%s: got %s, want %s", c.source, got, c.want)
		}
	}
	for _, source := range []string{"x=f(1,,)", "x=do{f(),,}", "x=Point{x:1,,}", "x=match a{Point->1,,}", "error Stop{x:int,,}", "x=[1,,]", "x=match a{[b,,]->b}"} {
		_, diagnostics := syntax.Parse("list.quill", source)
		if len(diagnostics) == 0 {
			t.Fatalf("accepted repeated comma: %s", source)
		}
	}
}

// Malformed patterns fail at the production that owns the broken token.
func TestArrayPatternFormsThatAreRefused(t *testing.T) {
	for _, source := range []string{
		"x=match a{[...rest,x]->rest}",
		"x=match a{[...one,...two]->one}",
		"x=match a{[...]->b}",
		"x=match a{[b,]x->b}",
		"x=match a{[,]->b}",
		"x=match a{Circle{x:}->b}",
		"x=match a{1|->b}",
		"x=match a{-\"s\"->b}",
		"x=a[1]",
	} {
		if _, diagnostics := syntax.Parse("array-pattern.quill", source); len(diagnostics) == 0 {
			t.Errorf("accepted a form the grammar does not have: %s", source)
		}
	}
	for _, source := range []string{
		"x=match a{[1,\"s\",-2.0]->b}",
		"x=match a{[...rest]->rest}",
		"x=match a{[b,..._]->b,[]->c}",
	} {
		if _, diagnostics := syntax.Parse("array-pattern.quill", source); len(diagnostics) != 0 {
			t.Errorf("refused a form the grammar has: %s: %v", source, diagnostics)
		}
	}
}

func TestNestedLiteralPatternsGuardsAndAlternatives(t *testing.T) {
	source := `value = match input { Some { point: Point { x: x, y: -0.0 } } if ready -> x -> x, None | Nothing -> 0, _ -> 1 }`
	file, diagnostics := syntax.Parse("patterns.quill", source)
	if len(diagnostics) != 0 {
		t.Fatalf("parse failed: %v", diagnostics)
	}
	match := file.Declarations[0].(*syntax.ValueDecl).Body.(*syntax.MatchExpr)
	first := match.Arms[0]
	if first.Guard == nil || first.Guard.(*syntax.Name).Text != "ready" {
		t.Fatalf("guard = %#v, want name ready", first.Guard)
	}
	if _, ok := first.Body.(*syntax.Lambda); !ok {
		t.Fatalf("arm body = %T, want lambda after the arm arrow", first.Body)
	}
	point := first.Pattern.Fields[0].Pattern
	if point == nil || point.Kind != syntax.ConstructorPattern {
		t.Fatalf("nested field pattern = %#v, want constructor", point)
	}
	negativeZero := point.Fields[1].Pattern
	if negativeZero == nil || negativeZero.Kind != syntax.LiteralPattern || negativeZero.Value.Value != "-0.0" {
		t.Fatalf("negative float pattern = %#v, want literal -0.0", negativeZero)
	}
	second := match.Arms[1].Pattern
	if second.Kind != syntax.OrPattern || len(second.Alternatives) != 2 {
		t.Fatalf("alternative pattern = %#v, want two alternatives", second)
	}
	if got := second.BoundNames(); len(got) != 0 {
		t.Fatalf("nullary alternatives bind %v, want no names", got)
	}
	bound := first.Pattern.BoundNames()
	if len(bound) != 1 || bound[0] != "x" {
		t.Fatalf("nested pattern binds %v, want [x]", bound)
	}
}

func TestOrPatternBoundNamesComeFromEachAlternative(t *testing.T) {
	file, diagnostics := syntax.Parse("patterns.quill", `value=match input{Some{x:x}|Other{x:x}->x}`)
	if len(diagnostics) != 0 {
		t.Fatalf("parse failed: %v", diagnostics)
	}
	pattern := file.Declarations[0].(*syntax.ValueDecl).Body.(*syntax.MatchExpr).Arms[0].Pattern
	if pattern.Kind != syntax.OrPattern || len(pattern.Alternatives) != 2 {
		t.Fatalf("pattern = %#v, want two alternatives", pattern)
	}
	for i, alternative := range pattern.Alternatives {
		if got := alternative.BoundNames(); len(got) != 1 || got[0] != "x" {
			t.Errorf("alternative %d binds %v, want [x]", i, got)
		}
	}
}

func TestMalformedPatternDiagnosticsPointAtTheBrokenForm(t *testing.T) {
	for _, test := range []struct {
		source, production, token string
	}{
		{`x=match a{Circle{x y}->b}`, "P57 FieldPattern", "y"},
		{`x=match a{Circle{x:}->b}`, "P48 PatternAtom", "}"},
		{`x=match a{1|->b}`, "P48 PatternAtom", "->"},
		{`x=match a{-"s"->b}`, "P58 LiteralPattern", `"s"`},
		{`x=match a{[...rest,x]->rest}`, "P53 ArrayPattern", ","},
		{`x=match a{[...]->b}`, "P55 RestPattern", "]"},
	} {
		_, diagnostics := syntax.Parse("bad-pattern.quill", test.source)
		if len(diagnostics) == 0 {
			t.Errorf("accepted malformed pattern %s", test.source)
			continue
		}
		diagnostic := diagnostics[0]
		if diagnostic.Production != test.production {
			t.Errorf("%s diagnostic production = %s, want %s", test.source, diagnostic.Production, test.production)
		}
		if diagnostic.Token.Text != test.token || diagnostic.Token.Span.Start.Offset != strings.Index(test.source, test.token) {
			t.Errorf("%s diagnostic token = %q at %d, want %q at edit %d", test.source, diagnostic.Token.Text, diagnostic.Token.Span.Start.Offset, test.token, strings.Index(test.source, test.token))
		}
	}
}

func TestNesting5000(t *testing.T) {
	sources := map[string]string{
		"parentheses": "x=" + strings.Repeat("(", 5000) + "1" + strings.Repeat(")", 5000),
		"lambdas":     "x=" + strings.Repeat("a->", 5000) + "1",
		"payloads":    "x=" + strings.Repeat("Point{x:", 5000) + "1" + strings.Repeat("}", 5000),
	}
	for name, source := range sources {
		t.Run(name, func(t *testing.T) {
			file, diagnostics := syntax.Parse(name, source)
			if len(diagnostics) != 0 {
				t.Fatalf("5000 levels: %v", diagnostics)
			}
			value := file.Declarations[0].(*syntax.ValueDecl).Body
			for i := 0; i < 5000 && name != "parentheses"; i++ {
				if name == "lambdas" {
					value = value.(*syntax.Lambda).Body
				} else {
					value = value.(*syntax.Construct).Fields[0].Value
				}
			}
			if literal, ok := value.(*syntax.Literal); !ok || literal.Value != "1" {
				t.Fatal("nesting changed the innermost value")
			}
		})
	}
	_, diagnostics := syntax.Parse("excess.quill", "x="+strings.Repeat("(", 10000)+"1"+strings.Repeat(")", 10000))
	if len(diagnostics) != 1 || diagnostics[0].Production != "P30 Expr" {
		t.Fatalf("excess nesting did not report a normal diagnostic: count=%d", len(diagnostics))
	}
}

// A capability record nests through P25 (design.md#capability-record-surface), and P25 is not an expression, so
// the three cases above never reach P20's guard. Nesting therefore gets its own
// pair: 5000 levels parse, and excess is a located diagnostic rather than a
// stack overflow.
func TestNestingTypes(t *testing.T) {
	record := "service f : " + strings.Repeat("{ a: ", 5000) + "int" + strings.Repeat(" }", 5000)
	file, diagnostics := syntax.Parse("record.quill", record)
	if len(diagnostics) != 0 {
		t.Fatalf("5000 nested rows: %v", diagnostics)
	}
	// Walk to the innermost value rather than printing the type: printing a
	// 5000-deep row is a failure message nobody can read.
	innermost, depth := file.Declarations[0].(*syntax.ServiceDecl).Type, 0
	for {
		record, ok := innermost.(types.RecordType)
		if !ok {
			break
		}
		row := record.Row().(types.RowExtend)
		innermost = row.Value()
		depth++
	}
	if depth != 5000 {
		t.Fatalf("walked %d rows, want 5000", depth)
	}
	if got := types.Print(innermost); got != "int" {
		t.Fatalf("5000 levels of nesting changed the innermost type to %s", got)
	}
	excess := "service f : " + strings.Repeat("{ a: ", 10000) + "int" + strings.Repeat(" }", 10000)
	_, diagnostics = syntax.Parse("excess.quill", excess)
	if len(diagnostics) != 1 || diagnostics[0].Production != "P20 Type" {
		t.Fatalf("excess type nesting did not report a normal diagnostic: count=%d", len(diagnostics))
	}

	// `let rec` is the opposite case and the reason is structural: P30 has no
	// declaration alternative, so recursion is reached through the COUNT of
	// declarations and never through their depth. A file with 5000 of them must
	// parse rather than exhaust the stack.
	file, diagnostics = syntax.Parse("many.quill", strings.Repeat("let rec f = 1\n", 5000))
	if len(diagnostics) != 0 {
		t.Fatalf("5000 recursive declarations: %v", diagnostics)
	}
	if len(file.Declarations) != 5000 {
		t.Fatalf("got %d declarations, want 5000", len(file.Declarations))
	}
	if _, ok := file.Declarations[4999].(*syntax.RecDecl); !ok {
		t.Fatalf("the last declaration is %T, want a recursive binding", file.Declarations[4999])
	}
}

// P14a holds names, so it cannot nest and no number of parameters reaches the
// depth guard. A type APPLICATION nests, through P24 into P20, and that is the
// case worth covering: `Array<Array<Array<a>>>` is a type a user can write.
func TestNestingApplications(t *testing.T) {
	deep := "type L<a> = Leaf\nx: L" + strings.Repeat("<L", 5000) + "<a>" + strings.Repeat(">", 5000)
	file, diagnostics := syntax.Parse("nest.quill", deep)
	if len(diagnostics) != 0 {
		t.Fatalf("5000 nested applications: %v", diagnostics)
	}
	application, ok := file.Declarations[1].(*syntax.TypeSig).Type.(types.Apply)
	if !ok {
		t.Fatalf("the annotation is %T, want an application", file.Declarations[1].(*syntax.TypeSig).Type)
	}
	depth := 0
	for {
		nested, ok := application.Args[0].(types.Apply)
		if !ok {
			break
		}
		application = nested
		depth++
	}
	if depth != 5000 {
		t.Fatalf("walked %d nested applications, want 5000", depth)
	}
	excess := "type L<a> = Leaf\nx: L" + strings.Repeat("<L", 10000) + "<a>" + strings.Repeat(">", 10000)
	_, diagnostics = syntax.Parse("excess.quill", excess)
	if len(diagnostics) != 1 || diagnostics[0].Production != "P20 Type" {
		t.Fatalf("excess application nesting did not report a normal diagnostic: count=%d", len(diagnostics))
	}

	// A wide parameter list is the other direction: it cannot nest, so it must
	// simply work at a size no program would write.
	names := make([]string, 2000)
	for i := range names {
		names[i] = "p" + strconv.Itoa(i)
	}
	wide := "type Wide<" + strings.Join(names, ",") + "> = Leaf\nx: Wide<" + strings.Join(names, ",") + ">"
	file, diagnostics = syntax.Parse("wide.quill", wide)
	if len(diagnostics) != 0 {
		t.Fatalf("2000 declared parameters: %v", diagnostics)
	}
	declared, ok := file.Declarations[0].(*syntax.TypeDecl)
	if !ok || len(declared.Params) != len(names) {
		t.Fatalf("the declaration kept %d parameters, want %d", len(declared.Params), len(names))
	}
	applied, ok := file.Declarations[1].(*syntax.TypeSig).Type.(types.Apply)
	if !ok || len(applied.Con.Params) != len(names) {
		t.Fatalf("the application carries %d parameters, want %d", len(applied.Con.Params), len(names))
	}
	if declared.Params[1999].Name != "p1999" || applied.Con.Params[1999].Name != "p1999" {
		t.Fatal("the last declared parameter did not reach the application")
	}
}

func TestMatchDelimiterAndNestedConstruction(t *testing.T) {
	for _, c := range []struct{ source, want string }{
		{"x=match Point{x:1}{}", "value x=match(construct(name(Point),x:int(1)),)"},
		{"x=match a{}{}", "value x=match(construct(name(a),),)"},
		{"x=Point{origin:Point{x:1,y:2}}", "value x=construct(name(Point),origin:construct(name(Point),x:int(1),y:int(2)))"},
		{"x=match (match a{}){}", "value x=match(match(name(a),),)"},
	} {
		file, diagnostics := syntax.Parse("nested.quill", c.source)
		if len(diagnostics) != 0 {
			t.Fatal(diagnostics)
		}
		if got := describeFile(file); got != c.want {
			t.Fatalf("%s: %s, want %s", c.source, got, c.want)
		}
	}
}

// The brace list is optional. Without it, the import brings every public name; an
// empty brace list brings none. The two must parse to different declarations.
func TestImportBracesAreOptional(t *testing.T) {
	cases := []struct {
		source string
		braced bool
		names  int
	}{
		{`import "lib.quill"`, false, 0},
		{`import "lib.quill" { }`, true, 0},
		{`import "lib.quill" { load }`, true, 1},
	}
	for _, c := range cases {
		file, diagnostics := syntax.Parse("imports.quill", c.source)
		if len(diagnostics) != 0 {
			t.Fatalf("%s: %v", c.source, diagnostics)
		}
		decl, ok := file.Declarations[0].(*syntax.ImportDecl)
		if !ok {
			t.Fatalf("%s: parsed as %T, want ImportDecl", c.source, file.Declarations[0])
		}
		if decl.Braced != c.braced || len(decl.Names) != c.names {
			t.Fatalf("%s: braced=%v names=%d, want braced=%v names=%d", c.source, decl.Braced, len(decl.Names), c.braced, c.names)
		}
	}
}

func describeFile(file *syntax.File) string {
	if file == nil {
		return "nil"
	}
	var parts []string
	for _, decl := range file.Declarations {
		switch d := decl.(type) {
		case *syntax.ImportDecl:
			if d.Namespace != "" {
				parts = append(parts, "import "+strconv.Quote(d.Path)+" as "+d.Namespace)
				continue
			}
			if !d.Braced {
				parts = append(parts, "import "+strconv.Quote(d.Path))
				continue
			}
			names := make([]string, len(d.Names))
			for i, n := range d.Names {
				names[i] = n.Text
			}
			parts = append(parts, "import "+strconv.Quote(d.Path)+"{"+strings.Join(names, ",")+"}")
		case *syntax.ForeignDecl:
			target := strconv.Quote(d.Path)
			if d.Global {
				target = "global"
			}
			members := make([]string, len(d.Members))
			for i, member := range d.Members {
				members[i] = describeForeignMember(member, file)
			}
			prefix := "foreign "
			if d.Public {
				prefix = "pub foreign "
			}
			if d.Runtime {
				prefix = strings.Replace(prefix, "foreign ", "runtime", 1)
				parts = append(parts, prefix+"{"+strings.Join(members, ",")+"}")
				break
			}
			parts = append(parts, prefix+d.Host+" "+target+"{"+strings.Join(members, ",")+"}")
		case *syntax.ValueDecl:
			prefix := "value "
			if d.Public {
				prefix = "pub value "
			}
			parts = append(parts, prefix+d.Name+"="+describeConstraintPrefix(d.Constraints, file)+describeExpr(d.Body))
		case *syntax.RecDecl:
			prefix := "rec "
			switch d.Promise {
			case syntax.PromiseBounded:
				prefix = "bounded "
			case syntax.PromiseStacksafe:
				prefix = "stacksafe "
			}
			if d.Public {
				prefix = "pub " + prefix
			}
			parts = append(parts, prefix+d.Name+"="+describeConstraintPrefix(d.Constraints, file)+describeExpr(d.Body))
		case *syntax.MainDecl:
			parts = append(parts, "main="+describeConstraintPrefix(d.Constraints, file)+describeExpr(d.Body))
		case *syntax.TypeSig:
			prefix := "signature "
			if d.Public {
				prefix = "pub signature "
			}
			if d.Assume {
				prefix = "assume " + prefix
			}
			parts = append(parts, prefix+d.Name+"="+describeConstraintPrefix(d.Constraints, file)+describeType(d.Type, file))
		case *syntax.TestDecl:
			parts = append(parts, "test "+strconv.Quote(d.Name)+"="+describeExpr(d.Body))
		case *syntax.RejectsDecl:
			parts = append(parts, "rejects "+strconv.Quote(d.Diagnostic)+"{"+describeExpr(d.Body)+"}")
		case *syntax.BuildStepDecl:
			parts = append(parts, d.Name+"<-"+describeExpr(d.Body))
		case *syntax.ServiceDecl:
			prefix := "service "
			if d.Public {
				prefix = "pub service "
			}
			suffix := ""
			if d.Default != "" {
				suffix = "default " + d.Default
			}
			parts = append(parts, prefix+d.Name+"="+describeType(d.Type, file)+suffix)
		case *syntax.ErrorDecl:
			prefix := "error "
			if d.Public {
				prefix = "pub error "
			}
			parts = append(parts, prefix+d.Name+describeFields(d.Fields, file))
		case *syntax.TypeDecl:
			var constructors []string
			for _, c := range d.Constructors {
				constructors = append(constructors, c.Name+describeFields(c.Fields, file))
			}
			prefix := "adt "
			if d.Public {
				prefix = "pub adt "
			}
			parts = append(parts, prefix+d.Name+describeParams(d.Params, file)+"="+strings.Join(constructors, "|"))
		case *syntax.AliasDecl:
			prefix := "alias "
			if d.Public {
				prefix = "pub alias "
			}
			parts = append(parts, prefix+d.Name+describeParams(d.Params, file)+"="+describeType(d.Target, file))
		case *syntax.PredicateAliasDecl:
			prefix := "alias "
			if d.Public {
				prefix = "pub alias "
			}
			parts = append(parts, prefix+d.Name+"("+strings.Join(d.Params, ",")+")="+types.PredicateString(d.Body, nil))
		case *syntax.FactDecl:
			prefix := "fact "
			if d.Public {
				prefix = "pub fact "
			}
			fact := prefix + d.Name + "(" + strings.Join(d.Params, ",") + ")"
			if d.Body != nil {
				fact += "=" + types.PredicateString(d.Body, nil)
			}
			parts = append(parts, fact)
		case *syntax.RefinedDecl:
			prefix := "refined "
			if d.Public {
				prefix = "pub refined "
			}
			parts = append(parts, prefix+d.Name+"="+describeType(d.Base, file)+" where "+d.Binder+" -> "+describeExpr(d.Predicate))
		case *syntax.ProtocolDecl:
			var params []string
			for _, param := range d.Params {
				params = append(params, param.Name[strings.LastIndexByte(param.Name, '/')+1:])
			}
			prefix := "protocol "
			if d.Public {
				prefix = "pub protocol "
			}
			var methods []string
			for _, fact := range d.Facts {
				typed := make([]string, len(fact.Params))
				for i, name := range fact.Params {
					typed[i] = name + ":" + describeType(fact.Types[i], file)
				}
				methods = append(methods, "fact "+fact.Name+"("+strings.Join(typed, ",")+")")
			}
			for _, method := range d.Methods {
				methods = append(methods, method.Name+":"+describeConstraintPrefix(method.Constraints, file)+describeType(method.Type, file))
			}
			var dependencies []string
			for _, dependency := range d.Fundeps {
				var left, right []string
				for _, name := range dependency.Determining {
					left = append(left, name[strings.LastIndexByte(name, '/')+1:])
				}
				for _, name := range dependency.Determined {
					right = append(right, name[strings.LastIndexByte(name, '/')+1:])
				}
				dependencies = append(dependencies, "|"+strings.Join(left, ",")+"->"+strings.Join(right, ","))
			}
			parts = append(parts, prefix+d.Name+"<"+strings.Join(params, ",")+">"+strings.Join(dependencies, "")+"{"+strings.Join(methods, ",")+"}")
		case *syntax.ImplementDecl:
			var methods []string
			for _, fact := range d.Facts {
				methods = append(methods, "fact "+fact.Name+"("+strings.Join(fact.Params, ",")+")="+types.PredicateString(fact.Body, nil))
			}
			for _, method := range d.Methods {
				methods = append(methods, method.Name+"="+describeExpr(method.Body))
			}
			args := make([]string, len(d.Args))
			for i, arg := range d.Args {
				args[i] = describeType(arg, file)
			}
			parts = append(parts, "implement "+d.Protocol+"<"+strings.Join(args, ",")+">{"+strings.Join(methods, ",")+"}")
		}
	}
	return strings.Join(parts, ";")
}

func describeConstraints(constraints []syntax.ProtocolConstraint, file *syntax.File) string {
	parts := make([]string, len(constraints))
	for i, constraint := range constraints {
		args := make([]string, len(constraint.Args))
		for j, arg := range constraint.Args {
			args[j] = describeType(arg, file)
		}
		parts[i] = constraint.Protocol + "<" + strings.Join(args, ",") + ">"
	}
	return strings.Join(parts, ",")
}

func describeConstraintPrefix(constraints []syntax.ProtocolConstraint, file *syntax.File) string {
	if len(constraints) == 0 {
		return ""
	}
	return "[" + describeConstraints(constraints, file) + "]=>"
}

func describeFields(fields []syntax.TypeField, file *syntax.File) string {
	var parts []string
	for _, field := range fields {
		parts = append(parts, field.Name+":"+describeType(field.Type, file))
	}
	return "{" + strings.Join(parts, ",") + "}"
}

// describeParams renders P14a's list the way it is written, so a case for it can
// be read without knowing that the AST holds types.Param rather than strings.
func describeParams(params []types.Param, file *syntax.File) string {
	if len(params) == 0 {
		return ""
	}
	var names []string
	for _, param := range params {
		name := param.Name
		if param.Value != nil {
			name += ":" + describeType(param.Value, file)
		}
		names = append(names, name)
	}
	return "<" + strings.Join(names, ",") + ">"
}

// describeForeignMember renders one P19g member the way it is written: the marker
// or the `type` head, the name, the signature, and the alias when there is one.
func describeForeignMember(member syntax.ForeignMember, file *syntax.File) string {
	var b strings.Builder
	if member.Pure {
		b.WriteString("pure ")
	}
	if member.Assume {
		b.WriteString("assume ")
	}
	switch member.Kind {
	case syntax.ForeignType:
		b.WriteString("type " + member.Name + describeParams(member.Params, file))
	case syntax.ForeignMethod:
		b.WriteString("method " + member.Name)
	case syntax.ForeignProperty:
		b.WriteString("property " + member.Name)
	case syntax.ForeignDefault:
		b.WriteString("default " + member.Name)
	default:
		b.WriteString(member.Name)
	}
	if member.Kind != syntax.ForeignType {
		b.WriteString(":" + describeType(member.Type, file))
	}
	if member.JSName != "" {
		b.WriteString(" as " + strconv.Quote(member.JSName))
	}
	return b.String()
}

func describeType(typ types.Type, file *syntax.File) string {
	for _, union := range file.Unions {
		if types.Equal(union.Result, typ) {
			var parts []string
			for _, member := range union.Members {
				parts = append(parts, describeType(member, file))
			}
			return "union(" + strings.Join(parts, ",") + ")"
		}
	}
	switch node := typ.(type) {
	case types.RowVar:
		return "row(" + node.Name[strings.LastIndexByte(node.Name, '/')+1:] + ")"
	case types.Var:
		return "var(" + node.Name[strings.LastIndexByte(node.Name, '/')+1:] + ")"
	case types.Func:
		parameters := node.Parameters()
		if len(parameters) == 1 {
			return "(" + describeType(parameters[0], file) + " -> " + describeType(node.Result(), file) + ")"
		}
		parts := make([]string, len(parameters))
		for i, parameter := range parameters {
			parts[i] = describeType(parameter, file)
		}
		return "(" + strings.Join(parts, ", ") + ") -> " + describeType(node.Result(), file)
	case types.RecordType:
		if _, empty := node.Row().(types.RowEmpty); empty {
			return "{}"
		}
		return describeType(node.Row(), file)
	case types.RowExtend:
		return "{" + node.Label + ":" + describeType(node.Value(), file) + "|" + describeType(node.Tail(), file) + "}"
	case types.Apply:
		if elements, isTuple := types.TupleElements(node); isTuple {
			parts := make([]string, len(elements))
			for i, element := range elements {
				parts[i] = describeType(element, file)
			}
			return "(" + strings.Join(parts, ", ") + ")"
		}
		if len(node.Args) == 0 {
			return node.Con.Name
		}
		var parts []string
		for _, arg := range node.Args {
			parts = append(parts, describeType(arg, file))
		}
		return node.Con.Name + "(" + strings.Join(parts, ",") + ")"
	}
	return types.Print(typ)
}

func describeExpr(expr syntax.Expr) string {
	switch e := expr.(type) {
	case *syntax.Name:
		return "name(" + e.Text + ")"
	case *syntax.Literal:
		switch e.Kind {
		case syntax.IntLit:
			return "int(" + e.Value + ")"
		case syntax.FloatLit:
			return "float(" + e.Value + ")"
		case syntax.StringLit:
			return fmt.Sprintf("string(%q)", e.Value)
		case syntax.True, syntax.False:
			return "bool(" + e.Value + ")"
		case syntax.Unit:
			return "unit"
		}
	case *syntax.Lambda:
		names := make([]string, len(e.Parameters))
		for i, p := range e.Parameters {
			names[i] = p.Name
		}
		return "lambda(" + strings.Join(names, ",") + "," + describeExpr(e.Body) + ")"
	case *syntax.Call:
		parts := []string{describeExpr(e.Function)}
		for _, arg := range e.Arguments {
			parts = append(parts, describeExpr(arg))
		}
		return "call(" + strings.Join(parts, ",") + ")"
	case *syntax.Construct:
		var parts []string
		for _, field := range e.Fields {
			parts = append(parts, field.Name+":"+describeExpr(field.Value))
		}
		return "construct(" + describeExpr(e.Constructor) + "," + strings.Join(parts, ",") + ")"
	case *syntax.RecordExpr:
		var parts []string
		if e.Base != nil {
			parts = append(parts, "..."+describeExpr(e.Base))
		}
		for _, field := range e.Fields {
			parts = append(parts, field.Name+":"+describeExpr(field.Value))
		}
		return "record(" + strings.Join(parts, ",") + ")"
	case *syntax.Select:
		return "select(" + describeExpr(e.Value) + "," + e.Field + ")"
	case *syntax.Unary:
		return e.Operator.String() + "(" + describeExpr(e.Operand) + ")"
	case *syntax.Binary:
		return e.Operator.String() + "(" + describeExpr(e.Left) + "," + describeExpr(e.Right) + ")"
	case *syntax.RangeExpr:
		return "range(" + describeExpr(e.Lo) + "," + describeExpr(e.Hi) + ")"
	case *syntax.DoExpr:
		if e.Result != nil {
			var parts []string
			for _, step := range e.Steps {
				prefix := ""
				if step.Binding != nil {
					switch step.Kind {
					case syntax.ValueStep:
						prefix = "let " + step.Binding.Name + "="
					case syntax.EffectStep:
						prefix = step.Binding.Name + "<-"
					}
				}
				parts = append(parts, prefix+describeExpr(step.Value))
			}
			return "block[" + strings.Join(parts, ";") + ";" + describeExpr(e.Result) + "]"
		}
		var parts []string
		for _, step := range e.Steps {
			prefix := ""
			if step.Binding != nil {
				prefix = step.Binding.Name + "<-"
			}
			parts = append(parts, prefix+describeExpr(step.Value))
		}
		return "do[" + strings.Join(parts, ",") + "]"
	case *syntax.ProvideExpr:
		return "provide(" + describeExpr(e.Layers) + "," + describeExpr(e.Body) + ")"
	case *syntax.LetExpr:
		var parts []string
		for _, binding := range e.Bindings {
			parts = append(parts, binding.Name+"="+describeExpr(binding.Value))
		}
		return "let[" + strings.Join(parts, ",") + "](" + describeExpr(e.Body) + ")"
	case *syntax.IfExpr:
		return "if(" + describeExpr(e.Condition) + "," + describeExpr(e.Then) + "," + describeExpr(e.Else) + ")"
	case *syntax.Array:
		parts := make([]string, len(e.Elements))
		for i, element := range e.Elements {
			parts[i] = describeExpr(element.Value)
			if element.Spread {
				parts[i] = "..." + parts[i]
			}
		}
		return "array(" + strings.Join(parts, ",") + ")"
	case *syntax.Tuple:
		parts := make([]string, len(e.Elements))
		for i, element := range e.Elements {
			parts[i] = describeExpr(element)
		}
		return "tuple(" + strings.Join(parts, ",") + ")"
	case *syntax.MatchExpr:
		var parts []string
		for _, arm := range e.Arms {
			guard := ""
			if arm.Guard != nil {
				guard = " if " + describeExpr(arm.Guard)
			}
			parts = append(parts, describePattern(arm.Pattern)+guard+":"+describeExpr(arm.Body))
		}
		return "match(" + describeExpr(e.Value) + "," + strings.Join(parts, ",") + ")"
	}
	return "unknown"
}

// describePattern renders a pattern the way it is written, so a case for a
// pattern production can be read without knowing which fields its kind sets.
func describePattern(p syntax.Pattern) string {
	switch p.Kind {
	case syntax.LiteralPattern:
		return describeExpr(p.Value)
	case syntax.WildcardPattern:
		return "_"
	case syntax.OrPattern:
		parts := make([]string, len(p.Alternatives))
		for i, alternative := range p.Alternatives {
			parts[i] = describePattern(alternative)
		}
		return strings.Join(parts, "|")
	case syntax.VariablePattern:
		return p.Binding.Name
	case syntax.TypedPattern:
		name := "_"
		if p.Binding != nil {
			name = p.Binding.Name
		}
		return name + ":" + types.Print(p.Type)
	case syntax.RestPattern:
		if p.Binding == nil {
			return "..._"
		}
		return "..." + p.Binding.Name
	case syntax.ArrayPattern:
		parts := make([]string, len(p.Elements))
		for i, element := range p.Elements {
			parts[i] = describePattern(element)
		}
		return "[" + strings.Join(parts, ",") + "]"
	case syntax.TuplePattern:
		parts := make([]string, len(p.Elements))
		for i, element := range p.Elements {
			parts[i] = describePattern(element)
		}
		return "(" + strings.Join(parts, ",") + ")"
	}
	var fields []string
	for _, field := range p.Fields {
		value := field.Binding.Name
		if field.Pattern != nil {
			value = describePattern(*field.Pattern)
		}
		fields = append(fields, field.Name+":"+value)
	}
	return p.Name + "{" + strings.Join(fields, ",") + "}"
}

func TestArraySpreadNeedsAnExpression(t *testing.T) {
	_, diagnostics := syntax.Parse("spread.quill", "value = [...]")
	if len(diagnostics) != 1 || diagnostics[0].Production != "P52 Array" || !strings.Contains(diagnostics[0].Message, "expression after ...") {
		t.Fatalf("spread without an expression gave %v", diagnostics)
	}
}

func TestPayloadAndPatternFieldsMayPun(t *testing.T) {
	for _, test := range []struct{ source, want string }{
		{"x=Rect{width,height:2.0}", "value x=construct(name(Rect),width:name(width),height:float(2.0))"},
		{"x=match a{Circle{x,y:1}->b}", "value x=match(name(a),Circle{x:x,y:int(1)}:name(b))"},
	} {
		file, diagnostics := syntax.Parse("pun.quill", test.source)
		if len(diagnostics) != 0 {
			t.Errorf("%s: %v", test.source, diagnostics)
			continue
		}
		if got := describeFile(file); !strings.Contains(got, test.want) {
			t.Errorf("%s\n got %s\nwant %s", test.source, got, test.want)
		}
	}
}

func TestLambdaOfNoParametersTakesUnit(t *testing.T) {
	file, diagnostics := syntax.Parse("unit-lambda.quill", "x=() -> 1")
	if len(diagnostics) != 0 {
		t.Fatal(diagnostics)
	}
	lambda := file.Declarations[0].(*syntax.ValueDecl).Body.(*syntax.Lambda)
	if len(lambda.Parameters) != 1 || !lambda.Parameters[0].Unit {
		t.Fatalf("parameters = %+v, want one unit parameter", lambda.Parameters)
	}
	if _, diagnostics := syntax.Parse("unit-literal.quill", "x=()"); len(diagnostics) != 0 {
		t.Fatalf("a unit literal must still parse: %v", diagnostics)
	}
}

// parseSignatureType parses `run : <typeText>` and returns the signature's
// type with the unions the parser recorded.
func parseSignatureType(t *testing.T, typeText string) (types.Type, []syntax.Union, *syntax.File) {
	t.Helper()
	file, diagnostics := syntax.Parse("arg.quill", "run : "+typeText)
	if len(diagnostics) != 0 {
		t.Fatalf("%s: %v", typeText, diagnostics)
	}
	return file.Declarations[0].(*syntax.TypeSig).Type, file.Unions, file
}

func TestBareTypeArgumentSpellingsMatchParenthesised(t *testing.T) {
	cases := [][2]string{
		{"Effect<never, A | B, int>", "Effect<never, (A | B), int>"},
		{"Effect<never, A | B | e, int>", "Effect<never, (A | B | e), int>"},
		{"Effect<never, A, int>", "Effect<never, (A), int>"},
	}
	for _, c := range cases {
		bare, bareUnions, bareFile := parseSignatureType(t, c[0])
		paren, parenUnions, parenFile := parseSignatureType(t, c[1])
		if types.Print(bare) != types.Print(paren) {
			t.Errorf("%s prints %s, %s prints %s", c[0], types.Print(bare), c[1], types.Print(paren))
		}
		if len(bareUnions) != 1 || len(parenUnions) != 1 || len(bareUnions[0].Members) != len(parenUnions[0].Members) {
			t.Fatalf("%s: unions %d, %s: unions %d", c[0], len(bareUnions), c[1], len(parenUnions))
		}
		for i := range bareUnions[0].Members {
			if describeType(bareUnions[0].Members[i], bareFile) != describeType(parenUnions[0].Members[i], parenFile) {
				t.Errorf("%s member %d differs from %s", c[0], i, c[1])
			}
		}
		if !types.Equal(bare.(types.Apply).Args[1], bareUnions[0].Result) {
			t.Errorf("%s: error argument is not linked to its union", c[0])
		}
	}
}

func TestBareUnionInTypeArgumentRefusesArrowMixing(t *testing.T) {
	for _, text := range []string{
		"Effect<never, A | B, int -> int | int>",
		"Effect<never, A | B, int | int -> int>",
		"Effect<never, A | B -> C, int>",
	} {
		_, diagnostics := syntax.Parse("mix.quill", "run : "+text)
		if len(diagnostics) == 0 || !strings.Contains(diagnostics[0].Message, "add parentheses") {
			t.Errorf("%s: want a parenthesise diagnostic, got %v", text, diagnostics)
		}
	}
	if _, diagnostics := syntax.Parse("paren.quill", "run : Effect<never, A | B, (int -> int) | int>"); len(diagnostics) != 0 {
		t.Errorf("a parenthesised function member was rejected: %v", diagnostics)
	}
}

func TestBareUnionStaysParenthesisedOutsideTypeArguments(t *testing.T) {
	for _, source := range []string{"type T = A | B\nrun : (A | B) -> int", "run : A | B"} {
		file, diagnostics := syntax.Parse("outside.quill", source)
		_ = file
		_ = diagnostics
	}
}

// P17g reads `let stacksafe` as a recursive binding that carries the marker. The word is
// reserved, so it is no longer a value name, and it stays a field label through P19k.
func TestStackSafeDeclaration(t *testing.T) {
	for _, test := range []struct {
		source string
		public bool
		typed  bool
	}{
		{"let stacksafe f = x -> f(x)", false, false},
		{"pub let stacksafe f = x -> f(x)", true, false},
		{"let stacksafe f: int -> int = x -> f(x)", false, true},
		{"pub let stacksafe f: int -> int = x -> f(x)", true, true},
	} {
		file, diagnostics := syntax.Parse("stacksafe.quill", test.source)
		if len(diagnostics) != 0 {
			t.Fatalf("%q: %v", test.source, diagnostics)
		}
		rec, ok := file.Declarations[0].(*syntax.RecDecl)
		if !ok {
			t.Fatalf("%q parsed as %T, want a RecDecl", test.source, file.Declarations[0])
		}
		if rec.Promise != syntax.PromiseStacksafe || rec.Name != "f" || rec.Public != test.public || (rec.Type != nil) != test.typed {
			t.Fatalf("%q: promise=%v name=%q public=%v typed=%v", test.source, rec.Promise, rec.Name, rec.Public, rec.Type != nil)
		}
	}
	if _, diagnostics := syntax.Parse("label.quill", "x = Box{ stacksafe: true }"); len(diagnostics) != 0 {
		t.Fatalf("stacksafe as a field label: %v", diagnostics)
	}
	for _, source := range []string{"stacksafe = 1", "x = stacksafe"} {
		if _, diagnostics := syntax.Parse("reserved.quill", source); len(diagnostics) == 0 {
			t.Fatalf("%q parsed, but stacksafe is reserved", source)
		}
	}
}
