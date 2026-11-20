package checker

import (
	"quill/internal/syntax"
	"quill/internal/types"
)

// The entry forms (design.md#effect-members) are the only way a host call becomes
// an Effect. Each takes a thunk, so the host call happens when the Effect runs. A
// host call whose result says it acts, a unit or a Promise, stands only inside the
// thunk of the form that matches: the thunk is the position that makes the call an
// Effect rather than a value computed in pure code.

// hostEntry is the kind of entry-form thunk a lambda body sits in.
type hostEntry uint8

const (
	noEntry hostEntry = iota
	// syncEntry is the thunk of sync or trySync, which run a call that returns now.
	syncEntry
	// promiseEntry is the thunk of promise or tryPromise, which wait for a Promise.
	promiseEntry
)

// entryFormOf is the kind of thunk the callee takes, or noEntry when the callee is
// not one of the four core entry forms. A local of the same name shadows the core
// name, as it does for ok.
func (c *Checker) entryFormOf(function syntax.Expr, local map[string]localBinding) hostEntry {
	name, isName := function.(*syntax.Name)
	if !isName {
		return noEntry
	}
	if _, shadowed := local[name.Text]; shadowed {
		return noEntry
	}
	switch c.scope.id(name.Text) {
	case coreSync, coreTrySync:
		return syncEntry
	case corePromise, coreTryPromise:
		return promiseEntry
	}
	return noEntry
}

// enterThunk makes the lambda about to be inferred the body of an entry-form thunk,
// when the call being checked has set one. Any other lambda, a nested one included,
// stands outside every thunk: it runs when someone calls it, not when the Effect
// runs. The returned function restores the enclosing position.
func (c *Checker) enterThunk() func() {
	prior := c.state.entry
	c.state.entry, c.state.pendingEntry = c.state.pendingEntry, noEntry
	return func() { c.state.entry = prior }
}

// requireEntryForm reports F2 and F3 for a name that resolves to a host member. F3:
// a member whose final result is unit computes nothing, so using it is an act, and
// it stands in sync or trySync. F2: a member whose final result is a Promise starts
// host work that only a fiber can wait for, so it stands in promise or tryPromise.
//
// The rule sits on the name, not on the call: a member bound to a local, passed as
// an argument, or applied in part reaches its full call somewhere no thunk covers.
// Every use of the name must therefore be inside the thunk, and a name that is
// called is the same use as a name that is not.
//
// A member that returns a value and also acts is not caught: the declaration gives
// the checker nothing to tell it from a pure read. A binding module wraps such a
// member once and exports the wrapper (design.md#foreign-purity).
func (c *Checker) requireEntryForm(name *syntax.Name) {
	member := c.hostValue(c.scope.id(name.Text))
	if member == nil || member.Runtime || member.Type == nil {
		return
	}
	if _, isFunction := member.Type.(types.Func); !isFunction {
		return
	}
	result := finalResult(member.Type)
	switch {
	case types.Equal(result, types.Unit) && c.state.entry != syncEntry:
		c.report(name.Span, member.Name, "F3: a host member that returns unit stands only inside the thunk of sync or trySync", nil, nil)
	case IsPromise(result) && c.state.entry != promiseEntry:
		c.report(name.Span, member.Name, "F2: a host member that returns a Promise stands only inside the thunk of promise or tryPromise", nil, nil)
	}
}

// finalResult is what a member yields once every parameter list is applied, so a
// member that returns a function is judged by what that function returns.
func finalResult(t types.Type) types.Type {
	for {
		fn, isFunction := t.(types.Func)
		if !isFunction {
			return t
		}
		t = fn.Result()
	}
}
