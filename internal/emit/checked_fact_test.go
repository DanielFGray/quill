package emit

import (
	"strings"
	"testing"

	"quill/internal/checker"
	"quill/internal/syntax"
)

const checkedFactSource = `import "quill/prelude"
type Privacy = Public | Private
type Post = { owner: int, privacy: Privacy }
fact canSee(who, post) = post.privacy == Public or post.owner == who
fact isOwnerOf(who, org)

pub show : (who: int, post: Post) -> int requires canSee(who, post)
show = (who, post) -> 1

pub portal : (who: int, org: int) -> int requires isOwnerOf(who, org) and org > 0
portal = (who, org) -> 2

pub open : (who: int, org: int) -> int requires isOwnerOf(who, org)
open = (who, org) -> 3
`

// A checked build tests the body of a fact where a `requires` names it, and leaves a
// conjunct that names a bodiless fact untested: no body decides it at run time
// (design.md#assume).
func TestCheckedRunTestsFactBodiesAndSkipsBodilessFacts(t *testing.T) {
	js := EmitModule(checkSource(t, "app.quill", checkedFactSource), absRuntime(t), Origin{Name: "app.quill", Source: checkedFactSource}, Options{Checked: true}).JS
	if !strings.Contains(js, "show requires post.privacy == Public or post.owner == who") {
		t.Errorf("the body of canSee is not tested:\n%s", js)
	}
	if strings.Contains(js, "isOwnerOf") {
		t.Errorf("a bodiless fact reached the emitted JavaScript:\n%s", js)
	}
	if !strings.Contains(js, "portal requires org > 0") {
		t.Errorf("the testable conjunct next to a bodiless fact is not tested:\n%s", js)
	}
	runner := `import * as m from "./program.mjs";
console.log(m.show(1, { owner: 2, privacy: "Public" }), m.portal(1, 2), m.open(1, 2));
try { m.show(1, { owner: 2, privacy: "Private" }); } catch (e) { console.log(e.name); }
try { m.portal(1, 0); } catch (e) { console.log(e.name); }
`
	out, err := runNodeOn(t, js, runner)
	if err != nil {
		t.Fatalf("node: %v\n%s", err, out)
	}
	if want := "1 2 3\nRefinementViolation\nRefinementViolation\n"; string(out) != want {
		t.Errorf("printed:\n%s\nwant:\n%s", out, want)
	}
}

// Two modules each declare isOwnerOf, one without a body. A checked build leaves the
// bodiless one's conjunct untested in its own module and still tests the body of the other
// module's fact: facts are told apart by module, not by name.
func TestCheckedRunTellsSameNameFactsApartByModule(t *testing.T) {
	const libSource = `pub fact isOwnerOf(who, org)

pub guarded : (who: int, org: int) -> int requires isOwnerOf(who, org) and org > 0
pub guarded = (who, org) -> 1
`
	const appSource = `import "lib.quill" { guarded }

fact isOwnerOf(who, org) = who == org

pub own : (who: int, org: int) -> int requires isOwnerOf(who, org)
pub own = (who, org) -> 1
`
	lib, errs := syntax.Parse("lib.quill", libSource)
	if len(errs) != 0 {
		t.Fatal(errs)
	}
	app, errs := syntax.Parse("app.quill", appSource)
	if len(errs) != 0 {
		t.Fatal(errs)
	}
	programs, diagnostics := checker.CheckAll([]*syntax.File{lib, app})
	if len(diagnostics) != 0 {
		t.Fatal(diagnostics)
	}
	emit := func(name, source string) string {
		return EmitModule(programs[name], absRuntime(t), Origin{Name: name, Source: source}, Options{Checked: true}).JS
	}
	libJS, appJS := emit("lib.quill", libSource), emit("app.quill", appSource)
	if strings.Contains(libJS, "isOwnerOf") || !strings.Contains(libJS, "guarded requires org > 0") {
		t.Errorf("the bodiless fact's conjunct is not dropped, or its neighbour is not tested:\n%s", libJS)
	}
	if !strings.Contains(appJS, "own requires who == org") {
		t.Errorf("the body of the app's own isOwnerOf is not tested:\n%s", appJS)
	}
}

const protocolFactSource = `type Rational = Frac { num: int, den: int }

protocol Quotient<a> {
  fact nonzero(y: a),
  quot: (x: a, y: a) -> a requires nonzero(y)
}

implement Quotient<Rational> {
  fact nonzero(y) = y.den != 0,
  quot = (x, y) -> x
}

pub wrap : Quotient<a> => (x: a, y: a) -> a requires Quotient.nonzero(y)
wrap = (x, y) -> Quotient.quot(x, y)

pub half = n -> n / 2
halved = half(8)

main = ok(())
`

// A fact is erased in a normal build: no dictionary carries it and no function tests it.
// A checked build adds it to each dictionary, the inline operator dictionaries included,
// and calls it through the dictionary the function receives (design.md#protocol-facts).
func TestProtocolFactReachesDictionariesOnlyInACheckedBuild(t *testing.T) {
	program := checkSource(t, "app.quill", protocolFactSource)
	origin := Origin{Name: "app.quill", Source: protocolFactSource}
	normal := EmitModule(program, absRuntime(t), origin, Options{}).JS
	if strings.Contains(normal, "$fact_") || strings.Contains(normal, "RefinementViolation") {
		t.Errorf("a normal build carries a fact:\n%s", normal)
	}
	checked := EmitModule(program, absRuntime(t), origin, Options{Checked: true}).JS
	for _, want := range []string{
		"$fact_nonzero: (",                  // the Rational dictionary defines the fact
		".$fact_nonzero(y)",                 // the wrapper calls it through its dictionary
		"$fact_divisible: ($fact",           // the inline int Div dictionary defines it too
		"half requires Div.divisible(n, 2)", // the inferred precondition is tested
	} {
		if !strings.Contains(checked, want) {
			t.Errorf("a checked build lacks %q:\n%s", want, checked)
		}
	}
}

// A checked build keeps the specialised copies a normal build has, and a copy that the
// specialiser made at int tests its fact against the int dictionary it knows. A zero
// divisor through the copy fails the check (design.md#checked-run).
func TestCheckedRunTestsFactInSpecialisedCopy(t *testing.T) {
	const source = `pub divide = (a, b) -> a / b
quotient = divide(6, 3)
main = ok(())
`
	program := checkSource(t, "app.quill", source)
	origin := Origin{Name: "app.quill", Source: source}
	normal := EmitModule(program, absRuntime(t), origin, Options{}).JS
	checked := EmitModule(program, absRuntime(t), origin, Options{Checked: true}).JS
	for _, js := range []string{normal, checked} {
		if !strings.Contains(js, "export const divide$int = ") {
			t.Fatalf("the specialised copy is missing:\n%s", js)
		}
	}
	runner := `import * as m from "./program.mjs";
const attempt = (run) => { try { return String(run()); } catch (e) { return e.name; } };
console.log(attempt(() => m.divide$int(7, 2)), attempt(() => m.divide$int(7, 0)));
`
	out, err := runNodeOn(t, checked, runner)
	if err != nil {
		t.Fatalf("node: %v\n%s", err, out)
	}
	if want := "3 RefinementViolation\n"; string(out) != want {
		t.Errorf("printed %q, want %q", out, want)
	}
}
