package emit

import "fmt"

import "quill/internal/syntax"

// Unlowerable is the panic value for a program shape the emitter refuses on
// purpose. A caller that measures a corpus needs to tell that apart from a
// defect in the emitter: a refusal names missing work, a nil dereference does
// not. One type carries the reason, so no caller matches on message text.
type Unlowerable struct {
	Reason string
	File   string
	Span   syntax.Span
}

func (u Unlowerable) Error() string { return u.Reason }

// refuse stops emission with a named reason. Use it where a shape is understood
// and has no encoding yet; a shape that is not understood must keep panicking as
// a defect, so the two never read alike.
func refuse(format string, args ...any) {
	panic(Unlowerable{Reason: fmt.Sprintf(format, args...)})
}

func refuseAt(file string, span syntax.Span, format string, args ...any) {
	panic(Unlowerable{Reason: fmt.Sprintf(format, args...), File: file, Span: span})
}
