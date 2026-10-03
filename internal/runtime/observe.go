package runtime

// An observer is how a host watches what a program does with its failures and its
// services, without the program knowing. It reports four events, and every one of
// them is something the program said, never something the interpreter did to get
// there: a failure or a defect raised, a CatchTag that handled a failure, a
// CatchTag that saw a failure and let it through, and a service read. The steps
// between a raise and its handler, the frames a failure unwinds through, report
// nothing, so a trace is as long as the program's decisions and not as long as its
// run.
//
// The observer is installed before the program is built, because it is the
// constructors that read it. Fail, Die, CatchTag and Service each take the
// observer and a site, the value the observer's Site function returns at that
// moment, into the node they build. A node built with no observer installed holds
// neither and reports nothing, whatever is installed when it runs, and costs what
// it cost before observers existed. The runtime never looks inside a site: the
// host decides what a place in its program is, and gets it back on every event
// that node reports.

// EventKind says which of the four things happened.
type EventKind int

const (
	// Raised: a Fail or Die node ran. Value is the typed error or the defect, and
	// Defect says which.
	Raised EventKind = iota + 1
	// Caught: a CatchTag handled a typed failure. Tag is the tag it handled.
	Caught
	// Passed: a CatchTag saw a typed failure and let it through. Tag is the
	// failure's own tag, empty when the failure carries none, and Handles is the
	// tag the CatchTag was waiting for, which is what makes "this handler saw
	// ParseError and let it through" a thing the host can say.
	Passed
	// Lookup: a Service node ran. Label names what it reads, the Go type here.
	Lookup
)

// Event is one thing a program did. Only the fields its kind names are set.
type Event struct {
	Kind    EventKind
	Value   any
	Defect  bool
	Tag     string
	Handles string
	Label   string
	// Site is whatever the observer's Site function returned when the node that
	// reported this event was built.
	Site any
}

// Observer is what a host installs. Report receives every event in the order the
// interpreter produced them. Site is called once per node built while the observer
// is installed and may be nil, which gives every event a nil site.
type Observer struct {
	Site   func() any
	Report func(Event)
}

// observer is the installed observer, or nil. It is package-level because a
// top-level Effect is built at import and no Run exists yet to hand it to. That
// makes it process-wide state: Observe is not safe to call while another goroutine
// builds programs, and two hosts in one process take turns.
var observer *Observer

// Observe installs o and returns the call that puts back whatever was installed
// before it. A host that runs several programs in one process calls the restore
// after each, and the next program starts with a clean observer. Programs built
// while o was installed keep reporting to o after the restore: a node holds its
// observer from construction, so the restore decides what is built next and cannot
// reach what is already built.
func Observe(o Observer) (restore func()) {
	previous := observer
	observer = &o
	return func() { observer = previous }
}

// watch is what a node built under an observer holds. A node built with none holds
// a nil watch, and the nil is the whole of the unobserved cost: one pointer.
type watch struct {
	observer *Observer
	site     any
}

func watching() *watch {
	if observer == nil {
		return nil
	}
	w := &watch{observer: observer}
	if observer.Site != nil {
		w.site = observer.Site()
	}
	return w
}

func (w *watch) report(e Event) {
	e.Site = w.site
	w.observer.Report(e)
}

// raising is the program a Fail or Die builds. Observed, it is a step that reports
// the raise and then continues with the failure, so the failure travels exactly as
// it would have.
func raising(c Cause[any]) program {
	w := watching()
	if w == nil {
		return failureProgram{cause: c}
	}
	return stepProgram(func(*fiber) program {
		if e, ok := c.Typed(); ok {
			w.report(Event{Kind: Raised, Value: e})
		} else {
			defect, _ := c.Defect()
			w.report(Event{Kind: Raised, Value: defect, Defect: true})
		}
		return failureProgram{cause: c}
	})
}
