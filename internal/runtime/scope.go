package runtime

// AcquireRelease is the bracket: acquire a resource, use it, and release it on
// every way out. Release runs on success, on a typed failure, on a defect, and on
// an interruption.
//
// The release sits on the failure path of the use, and is tied to no one kind of
// failure. A typed failure, a defect, and an interruption all arrive at the same
// place, because an interruption is a cause in the flow like the other two and
// needs no case of its own. There is therefore no way for a cancellation to fall
// through the release, and none to add later by accident. A resource leaked on the
// interruption path is a bug in every program that brackets, and this is the shape
// that does not have that bug.
func AcquireRelease[A, B, E any](acquire Effect[A, E], use func(A) Effect[B, E], release func(A) Effect[any, E]) Effect[B, E] {
	return FlatMap(acquire, func(a A) Effect[B, E] {
		// The use and the release are both called here, where the resource is in
		// hand, and both are called to build a description rather than to do
		// anything: an Effect does not run until a fiber reaches it. The release
		// is called on the release path alone, so a release that is never needed
		// is never even built.
		return fromProgram[B, E](bracket(use(a).program, func() program { return release(a).program }))
	})
}

// bracket runs body and then the release, whatever body does. The outcome of the
// use carries on once the release has run: its value stays a value, and its cause
// is raised again. The release is a thunk because calling it is building a
// description, and a description for a step that never runs is work nobody asked
// for.
func bracket(body program, release func() program) program {
	return bind(body,
		func(v any) program { return releaseThen(release(), valueProgram{value: v}) },
		func(c Cause[any]) program { return releaseThen(release(), failureProgram{cause: c}) },
	)
}

// releaseThen runs the release and then carries on with the outcome the use had.
// The release has no failure path of its own, so a release that fails is the
// outcome instead: a failure in cleanup is not something to hide behind the
// outcome the cleanup was for. The frame for the use has already been popped by
// the time the release runs, so no second cause can reach it and the release
// cannot run twice.
func releaseThen(release, outcome program) program {
	return bind(release, func(any) program { return outcome }, nil)
}
