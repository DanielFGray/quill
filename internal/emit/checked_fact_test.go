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
