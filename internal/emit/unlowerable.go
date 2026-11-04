package emit

import (
	"fmt"
	"slices"

	"quill/internal/syntax"
)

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

// attempt runs one unit of a checked build's work, a demand or a result guard, and
// records an Unlowerable refusal that it raises in place of stopping the emission. The
// unit leaves nothing behind when it refuses, so the emission can go on and report every
// unit it cannot test. Any other panic is a defect and goes on up. A unit reached twice
// records its refusal once.
func (e *emitter) attempt(unit func()) (completed bool) {
	defer func() {
		value := recover()
		if value == nil {
			return
		}
		refusal, isRefusal := value.(Unlowerable)
		if !isRefusal {
			panic(value)
		}
		if refusal.File == "" {
			refusal.File = e.moduleName
		}
		if !slices.Contains(e.refused, refusal) {
			e.refused = append(e.refused, refusal)
		}
	}()
	unit()
	return true
}
