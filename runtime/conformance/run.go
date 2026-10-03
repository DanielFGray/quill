// Package conformance runs one corpus of programs through the Go runtime and
// reports what each case ended in. differential.js runs the same corpus through
// the JavaScript port and reports the same shape, and differential_test.go
// compares the two reports and checks both against the corpus's own account of
// what each case should be.
//
// The vocabulary of program nodes is written down at the top of cases.json and
// nowhere else. This file and differential.js are the two interpreters of that
// one description, and neither of them gets to have a word of its own about what
// a node means.
package conformance

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"

	"quill/internal/runtime"
)

// The corpus's own error channel. A Go program is written in one error type, so a
// case that fails fails with a value of the channel the program was built with,
// and the tag is what a catchTag narrows on. One interface with one method is the
// whole of the union the corpus needs, and it has to be an interface: Go's
// assertion reads a value of a concrete type as an interface it satisfies, which
// is how a case says which case of the union it failed with.
type corpusError interface{ Tag() string }

type notFound struct{ Key string }

type invalid struct{ Why string }

func (notFound) Tag() string { return "NotFound" }
func (invalid) Tag() string  { return "Invalid" }

// Clock and Log are the host primitives the corpus supplies. The Go runtime finds
// an entry by asserting the row to the type the program asked for, so on this side
// the type name is the lookup key, and the case carries the JavaScript side's key
// beside it.
type Clock struct{ Hour int }

type Log struct{ Level int }

// primitive is one host primitive as the harness knows it: the Go type the
// runtime finds it by, the key the JavaScript runtime finds it by, a read of it
// into the corpus's error channel, and the two ways a case hands one over.
type primitive struct {
	key            string
	read           func() runtime.Effect[any, corpusError]
	build          func(json.RawMessage) (any, error)
	provide        func(runtime.Effect[any, corpusError], json.RawMessage) runtime.Effect[any, corpusError]
	setDefault     func(*runtime.Defaults, runtime.Effect[any, corpusError])
	setDefaultFrom func(*runtime.Defaults, *runtime.DefaultLayer, string)
}

// primitiveOf describes one host primitive, with the type the Go runtime finds it
// by as the type parameter. The type stays in the signature rather than being
// widened to any, because a provided value is pushed onto the row as the type it
// is and read back by asserting the row to the type a read asks for: a value that
// went in as an any is a value no read could ever find.
func primitiveOf[T any](goType, key string) primitive {
	typed := func(raw json.RawMessage) (T, error) {
		var zero T
		value, err := decodeValue(raw)
		if err != nil {
			return zero, err
		}
		held, ok := value.(T)
		if !ok {
			return zero, fmt.Errorf("a case supplies a %s as %T", goType, value)
		}
		return held, nil
	}
	return primitive{
		key:  key,
		read: func() runtime.Effect[any, corpusError] { return serviceEffect(runtime.Service[T]()) },
		build: func(raw json.RawMessage) (any, error) {
			return typed(raw)
		},
		provide: func(self runtime.Effect[any, corpusError], raw json.RawMessage) runtime.Effect[any, corpusError] {
			held, err := typed(raw)
			if err != nil {
				return runtime.Die[any, corpusError](err.Error())
			}
			return runtime.Provide(self, held)
		},
		setDefault: func(defaults *runtime.Defaults, build runtime.Effect[any, corpusError]) {
			typed := runtime.FlatMap(build, func(v any) runtime.Effect[T, corpusError] {
				held, ok := v.(T)
				if !ok {
					return runtime.Die[T, corpusError](fmt.Sprintf("a default for %s produced %T", goType, v))
				}
				return runtime.Succeed[T, corpusError](held)
			})
			runtime.SetDefault(defaults, runtime.Catch(typed, func(err corpusError) runtime.Effect[T, any] {
				return runtime.Fail[T, any](err)
			}))
		},
		setDefaultFrom: func(defaults *runtime.Defaults, layer *runtime.DefaultLayer, key string) {
			runtime.SetDefaultFrom(defaults, layer, func(value any) (T, error) {
				var zero T
				record, ok := value.(map[string]any)
				if !ok {
					return zero, fmt.Errorf("a default for %s expected a record containing %q, found %T (%#v)", goType, key, value, value)
				}
				picked, found := record[key]
				if !found {
					return zero, fmt.Errorf("a default for %s expected a record containing %q, found %T (%#v)", goType, key, record, record)
				}
				result, ok := picked.(T)
				if !ok {
					return zero, fmt.Errorf("a default for %s expected field %q to have type %s, found %T (%#v)", goType, key, goType, picked, picked)
				}
				return result, nil
			})
		},
	}
}

// primitives is the corpus's host primitives, by the Go type. A case that names a
// type not in here is refused, so the two halves of a service cannot drift apart
// without the loader saying so.
var primitives = map[string]primitive{
	"Clock": primitiveOf[Clock]("Clock", "clock"),
	"Log":   primitiveOf[Log]("Log", "log"),
}

// serviceEffect lifts the runtime's Service[T] into the corpus's error channel.
// Service returns Effect[T, any], and a corpus program is written in the tagged
// channel, so the value has to cross over and Catch is the combinator the spec
// offers for it. Service can only succeed or die, so nothing is handled here: a
// defect passes through untouched and a value is carried on. The type parameter
// the Go runtime needs and the JavaScript port has no way to express is the whole
// of what this call is doing.
func serviceEffect[T any](s runtime.Effect[T, any]) runtime.Effect[any, corpusError] {
	widened := runtime.Map(s, func(v T) any { return v })
	return runtime.Catch(widened, func(e any) runtime.Effect[any, corpusError] {
		if err, ok := e.(corpusError); ok {
			return runtime.Fail[any, corpusError](err)
		}
		return runtime.Die[any, corpusError](e)
	})
}

// Outcome is one case of the corpus and what the Go runtime did with it.
type Outcome struct {
	Spec   Spec
	Result Result
}

// Result is what one case ended in, in the shape the JavaScript side reports too,
// so the two can be compared without either knowing what the other did. A field is
// present only when the case asks about it, which is what lets a mismatch be about
// a difference and not about one report being longer than the other.
type Result map[string]any

// Run executes every case in the corpus through the Go runtime. It refuses a
// corpus it cannot run at all before running any of it, so a case that is broken
// is a failure with the case's name on it and not a run that half happened.
func Run(corpus []byte) ([]Outcome, error) {
	cases, err := parse(corpus)
	if err != nil {
		return nil, err
	}
	outcomes := make([]Outcome, 0, len(cases))
	for i, spec := range cases {
		result, err := runCase(spec)
		if err != nil {
			return nil, fmt.Errorf("case %d (%s): %w", i, spec.Name, err)
		}
		outcomes = append(outcomes, Outcome{Spec: spec, Result: result})
	}
	return outcomes, nil
}

// Spec is one case of the corpus.
type Spec struct {
	Name     string
	Why      string
	Observed bool
	Services []Service
	Defaults []Default
	Script   []Step
	Program  Node
	Expected Expect
}

// Default is one entry of the run's default table. GoType and Key match a
// Service; Program is the layer that produces that value on first read.
type Default struct {
	GoType  string
	Key     string
	Layer   string
	Program Node
}

// Service is one entry the host's row carries. GoType is the Go type the Go
// runtime finds the entry by and Key is the name the JavaScript runtime finds it
// by, and a case carries both because the two languages do not share a way to name
// a service.
type Service struct {
	GoType string
	Key    string
	Value  json.RawMessage
}

// Step is one thing the harness does between scheduler runs.
type Step struct {
	Wake   *Wake
	Cancel bool
}

// Wake is the outcome a parked operation is handed. A host operation reports a
// value or a typed failure, and nothing else.
type Wake struct {
	Name  string
	Value json.RawMessage
	Error json.RawMessage
}

// Expect is the corpus's account of what a case ends in.
type Expect struct {
	Reasons              []map[string]any
	Kind                 string
	Value                json.RawMessage
	Message              *Message
	By                   *int
	Releases             map[string]int
	ReleasesAfterEachRun map[string][]int
	Order                *[]string
	Events               []EventExpect
}

// EventExpect is one event an observed case's program reports, as the corpus
// states it and as both runtimes report it, without its site: a site is whatever
// the host made of a place in its program, and the two hosts do not share one. Only
// the fields the kind uses are set. A raised event carries the value raised and
// whether it was a defect, a caught event the tag it handled, a passed event the
// failure's tag and the tag the catchTag was waiting for, and a lookup event the
// label of what it read, which is stated per runtime for the reason a service is.
type EventExpect struct {
	Kind    string          `json:"kind"`
	Value   json.RawMessage `json:"value,omitempty"`
	Defect  bool            `json:"defect,omitempty"`
	Tag     string          `json:"tag,omitempty"`
	Handles string          `json:"handles,omitempty"`
	Label   *Message        `json:"label,omitempty"`
}

// reported is the event in the shape a result carries it, for the runtime named.
func (e EventExpect) reported(runtime string) map[string]any {
	out := map[string]any{"kind": e.Kind}
	if e.Value != nil {
		out["value"] = e.Value
	}
	if e.Defect {
		out["defect"] = true
	}
	if e.Tag != "" {
		out["tag"] = e.Tag
	}
	if e.Handles != "" {
		out["handles"] = e.Handles
	}
	if e.Label != nil {
		out["label"] = e.Label.For(runtime)
	}
	return out
}

// Message is a defect the runtime raised, in the words each runtime raises it in.
// The Go runtime names the type it found nothing of and the JavaScript port names
// the key it found nothing under, because a Go type is what one language looks a
// row up by and a name is all the other has. Every other message the two write is
// the same text, and a case says so by giving one text for both.
type Message struct {
	Go string
	JS string
}

// For is the text one runtime raises.
func (m Message) For(runtime string) string {
	if runtime == "js" {
		return m.JS
	}
	return m.Go
}

// ExpectedFor is the corpus's account of the case in the shape a result is
// reported in, for the runtime named. A defect the runtime raised has a payload
// the corpus states per runtime, because that is the one value the two cannot
// produce alike and the corpus is where that difference belongs.
func (s Spec) ExpectedFor(runtime string) Result {
	want := Result{"name": s.Name, "kind": s.Expected.Kind}
	switch s.Expected.Kind {
	case "multi-cause":
		want["reasons"] = s.Expected.Reasons
	case "success", "typed-failure":
		want["value"] = s.Expected.Value
	case "defect":
		if s.Expected.Message != nil {
			want["payload"] = s.Expected.Message.For(runtime)
		} else {
			want["payload"] = s.Expected.Value
		}
	case "interruption":
		want["by"] = s.Expected.By
	}
	if s.Expected.Releases != nil {
		want["releases"] = s.Expected.Releases
	}
	if s.Expected.ReleasesAfterEachRun != nil {
		want["releasesAfterEachRun"] = s.Expected.ReleasesAfterEachRun
	}
	if s.Expected.Order != nil {
		want["order"] = s.Expected.Order
	}
	if s.Observed {
		events := make([]map[string]any, len(s.Expected.Events))
		for i, e := range s.Expected.Events {
			events[i] = e.reported(runtime)
		}
		want["events"] = events
	}
	return want
}

// Node is one program in the corpus's vocabulary. Only the fields the tag uses are
// set, and the tag's own builder says which those are, so a case carrying a field
// its tag ignores is caught where it is read.
//
// A note and a continuation are the same two fields, so then is one field. For a
// note it is the program to carry on with, and for a flatMap, a catch or a catchTag
// it is what the continuation does: a note and a program to return, which is a
// node with no tag of its own. The tag that owns the field says which it is.
// A node's value and error are raw rather than pointers to raw, because a pointer
// cannot tell a field that is absent from a field that says null, and a corpus
// value may be null. An empty field is the one that is not there.
type Node struct {
	Names       []string        `json:"names,omitempty"`
	Effects     []Node          `json:"effects,omitempty"`
	Tag         string          `json:"tag"`
	Value       json.RawMessage `json:"value,omitempty"`
	Error       json.RawMessage `json:"error,omitempty"`
	Defect      *string         `json:"defect,omitempty"`
	Throw       *string         `json:"throw,omitempty"`
	Of          *Node           `json:"of,omitempty"`
	With        *Node           `json:"with,omitempty"`
	Then        *Node           `json:"then,omitempty"`
	Return      *Node           `json:"return,omitempty"`
	Finalizer   *Node           `json:"finalizer,omitempty"`
	Acquire     *Node           `json:"acquire,omitempty"`
	Use         *Node           `json:"use,omitempty"`
	Release     *Node           `json:"release,omitempty"`
	Note        *string         `json:"note,omitempty"`
	Name        *string         `json:"name,omitempty"`
	Text        *string         `json:"text,omitempty"`
	On          *string         `json:"on,omitempty"`
	GoType      *string         `json:"goType,omitempty"`
	Key         *string         `json:"key,omitempty"`
	By          *int            `json:"by,omitempty"`
	Links       *int            `json:"links,omitempty"`
	Depth       *int            `json:"depth,omitempty"`
	Ending      *string         `json:"ending,omitempty"`
	Completion  *string         `json:"completion,omitempty"`
	Concurrency *string         `json:"concurrency,omitempty"`
	Limit       *int            `json:"limit,omitempty"`
}

type corpusFile struct {
	About string     `json:"about"`
	Cases []caseSpec `json:"cases"`
}

type caseSpec struct {
	Name     string          `json:"name"`
	Why      string          `json:"why"`
	Observed bool            `json:"observed,omitempty"`
	Services []serviceSpec   `json:"services,omitempty"`
	Defaults []defaultSpec   `json:"defaults,omitempty"`
	Script   []stepSpec      `json:"script,omitempty"`
	Program  Node            `json:"program"`
	Expected jsonExpectation `json:"expected"`
}

type serviceSpec struct {
	GoType string          `json:"goType"`
	Key    string          `json:"key"`
	Value  json.RawMessage `json:"value"`
}

type defaultSpec struct {
	GoType  string `json:"goType"`
	Key     string `json:"key"`
	Layer   string `json:"layer,omitempty"`
	Program Node   `json:"program"`
}

type stepSpec struct {
	Wake   *wakeSpec `json:"wake,omitempty"`
	Cancel *bool     `json:"cancel,omitempty"`
}

type wakeSpec struct {
	Name  string          `json:"name,omitempty"`
	Value json.RawMessage `json:"value,omitempty"`
	Error json.RawMessage `json:"error,omitempty"`
}

type jsonExpectation struct {
	Reasons              []map[string]any `json:"reasons,omitempty"`
	Kind                 string           `json:"kind"`
	Value                json.RawMessage  `json:"value,omitempty"`
	Message              *Message         `json:"message,omitempty"`
	By                   *int             `json:"by,omitempty"`
	Releases             map[string]int   `json:"releases,omitempty"`
	ReleasesAfterEachRun map[string][]int `json:"releasesAfterEachRun,omitempty"`
	Order                *[]string        `json:"order,omitempty"`
	Events               []EventExpect    `json:"events,omitempty"`
}

// parse reads the corpus and checks the parts that hold whichever runtime runs it,
// so a case that cannot be run at all is refused before either side sees it.
func parse(corpus []byte) ([]Spec, error) {
	var file corpusFile
	if err := strictUnmarshal(corpus, &file); err != nil {
		return nil, err
	}
	if file.About == "" {
		return nil, errors.New("the corpus has no about, and that is where its vocabulary is written down")
	}
	specs := make([]Spec, 0, len(file.Cases))
	seen := make(map[string]bool, len(file.Cases))
	for i, c := range file.Cases {
		spec, err := check(c)
		if err != nil {
			return nil, fmt.Errorf("case %d: %w", i, err)
		}
		if seen[spec.Name] {
			return nil, fmt.Errorf("two cases are named %q, and a name is how a result is matched to a case", spec.Name)
		}
		seen[spec.Name] = true
		specs = append(specs, spec)
	}
	if len(specs) == 0 {
		return nil, errors.New("the corpus has no cases")
	}
	return specs, nil
}

// check is one case's own consistency: the name and the reason it exists, the
// channel it ends in with what that channel has to state, and the two halves of
// every service it supplies.
func check(c caseSpec) (Spec, error) {
	if c.Name == "" {
		return Spec{}, errors.New("a case has no name")
	}
	if c.Why == "" {
		return Spec{}, fmt.Errorf("case %q has no why, and a case that does not say what it settles settles nothing", c.Name)
	}
	spec := Spec{Name: c.Name, Why: c.Why, Observed: c.Observed, Program: c.Program, Expected: Expect(c.Expected)}
	if err := checkEvents(c); err != nil {
		return Spec{}, err
	}
	switch want := c.Expected; want.Kind {
	case "multi-cause":
		if len(want.Reasons) < 2 {
			return Spec{}, fmt.Errorf("case %q needs at least two reasons", c.Name)
		}
	case "success", "typed-failure":
		if want.Value == nil {
			return Spec{}, fmt.Errorf("case %q ends in a %s, so it states the value it ends in", c.Name, want.Kind)
		}
		if want.Message != nil {
			return Spec{}, fmt.Errorf("case %q ends in a %s, which the corpus raised, so it states no runtime message", c.Name, want.Kind)
		}
	case "defect":
		if (want.Value == nil) == (want.Message == nil) {
			return Spec{}, fmt.Errorf("case %q ends in a defect, so it states either the value the corpus raised or the message each runtime raised, not both and not neither", c.Name)
		}
		if want.Message != nil && (want.Message.Go == "" || want.Message.JS == "") {
			return Spec{}, fmt.Errorf("case %q states a runtime message, so it states what both runtimes raise", c.Name)
		}
	case "interruption":
		if want.By == nil {
			return Spec{}, fmt.Errorf("case %q ends in an interruption, so it states the fiber the cause names", c.Name)
		}
	default:
		return Spec{}, fmt.Errorf("case %q ends in %q, which is not a channel: a computation ends in a success, a typed failure, a defect or an interruption", c.Name, want.Kind)
	}
	if spec.Expected.ReleasesAfterEachRun != nil && spec.Expected.Releases == nil {
		return Spec{}, fmt.Errorf("case %q counts a release after each run, so it states the count it ends on as well", c.Name)
	}

	// The Go host row is a single value, so it can hold one primitive and no more:
	// a Service read asserts the whole row to the type it wants, so a second entry
	// would be a value the row has nowhere to keep. A case that supplies one is
	// refused here rather than quietly run without the others.
	if len(c.Services) > 1 {
		return Spec{}, fmt.Errorf("case %q supplies %d primitives, and the Go host row is one value that holds one", c.Name, len(c.Services))
	}
	for _, entry := range c.Services {
		known, ok := primitives[entry.GoType]
		if !ok {
			return Spec{}, fmt.Errorf("case %q supplies the primitive %q, and this harness has no Go type for it", c.Name, entry.GoType)
		}
		if known.key != entry.Key {
			return Spec{}, fmt.Errorf("case %q supplies the Go type %s under the key %q, and the Go type %s is read under the key %q", c.Name, entry.GoType, entry.Key, entry.GoType, known.key)
		}
		if _, err := known.build(entry.Value); err != nil {
			return Spec{}, fmt.Errorf("case %q supplies a primitive the harness cannot build: %w", c.Name, err)
		}
		spec.Services = append(spec.Services, Service{GoType: entry.GoType, Key: entry.Key, Value: entry.Value})
	}
	for _, entry := range c.Defaults {
		known, ok := primitives[entry.GoType]
		if !ok {
			return Spec{}, fmt.Errorf("case %q defaults the primitive %q, and this harness has no Go type for it", c.Name, entry.GoType)
		}
		if known.key != entry.Key {
			return Spec{}, fmt.Errorf("case %q defaults the Go type %s under the key %q, and the Go type %s is read under the key %q", c.Name, entry.GoType, entry.Key, entry.GoType, known.key)
		}
		if entry.Program.Tag == "" {
			return Spec{}, fmt.Errorf("case %q defaults %s with no program", c.Name, entry.Key)
		}
		spec.Defaults = append(spec.Defaults, Default{GoType: entry.GoType, Key: entry.Key, Layer: entry.Layer, Program: entry.Program})
	}
	for i, step := range c.Script {
		switch {
		case step.Cancel != nil:
			if *step.Cancel {
				spec.Script = append(spec.Script, Step{Cancel: true})
			}
		case step.Wake != nil:
			wake, err := checkWake(c.Name, i, *step.Wake)
			if err != nil {
				return Spec{}, err
			}
			spec.Script = append(spec.Script, Step{Wake: &wake})
		default:
			return Spec{}, fmt.Errorf("case %q has a script step that is neither a wake nor a cancel", c.Name)
		}
	}
	if len(c.Script) > 0 {
		for name, want := range spec.Expected.ReleasesAfterEachRun {
			if len(want) != len(c.Script)+1 {
				return Spec{}, fmt.Errorf("case %q counts %q after each run, and a case with %d script steps has %d runs to count after", c.Name, name, len(c.Script), len(c.Script)+1)
			}
		}
	}
	return spec, nil
}

// checkEvents is an observed case's account of its own events. A case that is
// observed states them, even when the statement is that there are none, which is a
// list with nothing in it and not a list that is missing; and a case that is not
// observed has no events to state, because the observer is what hears them.
func checkEvents(c caseSpec) error {
	if !c.Observed {
		if c.Expected.Events != nil {
			return fmt.Errorf("case %q states events and is not observed, so nothing would report them", c.Name)
		}
		return nil
	}
	if c.Expected.Events == nil {
		return fmt.Errorf("case %q is observed, so it states the events it reports", c.Name)
	}
	for i, e := range c.Expected.Events {
		switch e.Kind {
		case "raised":
			if e.Value == nil {
				return fmt.Errorf("case %q event %d is raised, so it states the value raised", c.Name, i)
			}
		case "caught":
			if e.Tag == "" {
				return fmt.Errorf("case %q event %d is caught, so it states the tag it handled", c.Name, i)
			}
		case "passed":
			if e.Tag == "" || e.Handles == "" {
				return fmt.Errorf("case %q event %d is passed, so it states the failure's tag and the tag the catchTag handles", c.Name, i)
			}
		case "lookup":
			if e.Label == nil || e.Label.Go == "" || e.Label.JS == "" {
				return fmt.Errorf("case %q event %d is a lookup, so it states the label each runtime reads it under", c.Name, i)
			}
		default:
			return fmt.Errorf("case %q event %d is %q, which is not an event: raised, caught, passed or lookup", c.Name, i, e.Kind)
		}
	}
	return nil
}

// checkWake is the outcome a wake reports. It is a value or a typed failure and
// never both, because a host operation that reports two things has reported once
// and then reported again, and that is a case's own subject rather than a shape
// this vocabulary has.
func checkWake(caseName string, index int, w wakeSpec) (Wake, error) {
	hasValue, hasError := len(w.Value) > 0, len(w.Error) > 0
	if hasValue == hasError {
		return Wake{}, fmt.Errorf("case %q step %d wakes with neither a value nor an error, or with both", caseName, index)
	}
	return Wake{Name: w.Name, Value: w.Value, Error: w.Error}, nil
}

func strictUnmarshal(raw []byte, into any) error {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	return decoder.Decode(into)
}

// runCase is one case: build the program, do what the script does, and report what
// the computation ended in. A case with no script goes through Run, which is the
// entry a program reaches and which reports a computation that will never finish
// as a defect rather than waiting for it. A case with a script is forked, because
// waking an operation or cancelling a fiber is something a caller does to a fiber
// that is already running.
func runCase(spec Spec) (Result, error) {
	b := &builder{log: &eventLog{}}
	if spec.Observed {

		// Held for the whole case and not only the build, because a continuation
		// builds the nodes of its own program when it runs.
		defer b.log.observe()()
	}
	program := b.build(spec.Program, nil)
	host, err := hostRow(spec)
	if err != nil {
		return nil, err
	}
	defaults := runtime.NewDefaults()
	layers := map[string]*runtime.DefaultLayer{}
	for _, entry := range spec.Defaults {
		service := primitives[entry.GoType]
		if entry.Layer == "" {
			service.setDefault(defaults, b.build(entry.Program, nil))
			continue
		}
		layer := layers[entry.Layer]
		if layer == nil {
			layer = runtime.NewDefaultLayer(b.build(entry.Program, nil))
			layers[entry.Layer] = layer
		}
		service.setDefaultFrom(defaults, layer, entry.Key)
	}

	if len(spec.Script) == 0 {
		scheduler := runtime.NewScheduler(host, defaults)
		fiber := scheduler.ForkMain(program)
		scheduler.Run()
		exit, finished := fiber.Exit()
		if !finished {
			exit = runtime.Failed[any, corpusError](runtime.DieCause[corpusError](errors.New("the computation parked and nothing woke it")))
		}
		result := render(spec, b.log, exit, nil)
		return result, b.problem
	}

	scheduler := runtime.NewScheduler(host, defaults)
	fiber := scheduler.ForkMain(program)
	watched := watchList(spec.Expected.ReleasesAfterEachRun)
	snapshots := make([]map[string]int, 0, len(spec.Script)+1)
	scheduler.Run()
	snapshots = append(snapshots, b.log.counts(watched))
	for i, step := range spec.Script {
		if err := b.perform(i, step, fiber, func(effect runtime.Effect[any, corpusError]) { scheduler.Fork(effect) }); err != nil {
			return nil, err
		}
		scheduler.Run()
		snapshots = append(snapshots, b.log.counts(watched))
	}
	exit, finished := fiber.Exit()
	if !finished {
		return nil, errors.New("the fiber is still parked after the last step of the script, so there is nothing to report")
	}
	return render(spec, b.log, exit, snapshots), b.problem
}

// hostRow is the host's own row of primitives, which the Go runtime holds as one
// value. A case with no services has no row at all, and a Service read against no
// row is a defect, which is the case the corpus wants.
func hostRow(spec Spec) (runtime.Services, error) {
	if len(spec.Services) == 0 {
		return nil, nil
	}
	entry := spec.Services[0]
	value, err := primitives[entry.GoType].build(entry.Value)
	if err != nil {
		return nil, err
	}
	return value, nil
}

// render is what one case ended in, in the shape the JavaScript side reports too.
// The fields that come from the case, the counts and the order, are projected
// through the case, so the two sides report the same fields whether or not a
// runtime said anything extra.
func render(spec Spec, log *eventLog, exit runtime.Exit[any, corpusError], snapshots []map[string]int) Result {
	out := Result{"name": spec.Name, "kind": kindOf(exit)}
	switch kind, _ := out["kind"].(string); kind {
	case "multi-cause":
		cause, _ := exit.Cause()
		out["reasons"] = renderReasons(cause)
	case "success":
		value, _ := exit.Value()
		rendered, err := renderValue(value)
		if err != nil {
			rendered = err.Error()
		}
		out["value"] = rendered
	case "typed-failure":
		cause, _ := exit.Cause()
		err, _ := cause.Typed()
		rendered, renderErr := renderValue(err)
		if renderErr != nil {
			rendered = renderErr.Error()
		}
		out["value"] = rendered
	case "defect":
		cause, _ := exit.Cause()
		defect, _ := cause.Defect()
		out["payload"] = fmt.Sprintf("%v", defect)
	case "interruption":
		cause, _ := exit.Cause()
		by, _ := cause.InterruptedBy()
		out["by"] = int(by)
	}
	if spec.Expected.Releases != nil {
		out["releases"] = log.counts(namesOf(spec.Expected.Releases))
	}
	if spec.Expected.ReleasesAfterEachRun != nil {
		perRun := map[string][]int{}
		for name := range spec.Expected.ReleasesAfterEachRun {
			counts := make([]int, len(snapshots))
			for i, snapshot := range snapshots {
				counts[i] = snapshot[name]
			}
			perRun[name] = counts
		}
		out["releasesAfterEachRun"] = perRun
	}
	if spec.Expected.Order != nil {
		out["order"] = log.order()
	}
	if spec.Observed {
		out["events"] = log.heard
	}
	return out
}

// kindOf is the channel a computation ended in, which is the one thing this whole
// corpus exists to compare. A cause that no constructor built is not one of the
// three channels, and saying so is better than calling it one of them.
func kindOf(exit runtime.Exit[any, corpusError]) string {
	if exit.IsSuccess() {
		return "success"
	}
	cause, _ := exit.Cause()
	if len(cause.Reasons()) > 1 {
		return "multi-cause"
	}
	switch {
	case cause.IsFailure():
		return "typed-failure"
	case cause.IsDefect():
		return "defect"
	case cause.IsInterrupted():
		return "interruption"
	}
	return "no cause"
}

// eventLog records the order things happened in. A case asserts the order and the
// counts from it, so nothing in the corpus depends on time passing.
type eventLog struct {
	entries []string

	// heard is what the observer reported, in the shape a result carries it.
	heard []map[string]any
}

func (l *eventLog) note(name string) { l.entries = append(l.entries, name) }

// observe is the runtime's observer for a case, installed while the program is
// built because the constructors are what read it. The site is left nil: the
// runtimes do not share a notion of a place in a program, so the sites are not what
// the corpus compares, and runtime/observe_test.go is where they are checked.
func (l *eventLog) observe() (restore func()) {
	l.heard = []map[string]any{}
	return runtime.Observe(runtime.Observer{Report: func(e runtime.Event) {
		l.heard = append(l.heard, reportedEvent(e))
	}})
}

// reportedEvent is an event in the shape the JavaScript side reports too.
func reportedEvent(e runtime.Event) map[string]any {
	switch e.Kind {
	case runtime.Raised:
		rendered, err := renderValue(e.Value)
		if err != nil {
			rendered = err.Error()
		}
		out := map[string]any{"kind": "raised", "value": rendered}
		if e.Defect {
			out["defect"] = true
		}
		return out
	case runtime.Caught:
		return map[string]any{"kind": "caught", "tag": e.Tag}
	case runtime.Passed:
		return map[string]any{"kind": "passed", "tag": e.Tag, "handles": e.Handles}
	}
	return map[string]any{"kind": "lookup", "label": e.Label}
}

func (l *eventLog) count(name string) int {
	total := 0
	for _, entry := range l.entries {
		if entry == name {
			total++
		}
	}
	return total
}

// counts is the count of each named event, and an event nobody named is not
// reported, so a case says what it is about.
func (l *eventLog) counts(names []string) map[string]int {
	out := make(map[string]int, len(names))
	for _, name := range names {
		out[name] = l.count(name)
	}
	return out
}

// order is what happened, in the order it happened, and it is empty rather than
// absent when nothing did, because a case that says nothing ran is asserting that.
func (l *eventLog) order() []string {
	return append([]string{}, l.entries...)
}

func namesOf(counts map[string]int) []string {
	names := make([]string, 0, len(counts))
	for name := range counts {
		names = append(names, name)
	}
	return names
}

// watchList is every event a case counts after each run.
func watchList(perRun map[string][]int) []string {
	names := make([]string, 0, len(perRun))
	for name := range perRun {
		names = append(names, name)
	}
	return names
}

// builder is one case being run: the program it is building, the log its notes go
// to, and the host operations it has parked on.
//
// A corpus the harness cannot build is a bug in the corpus. The spec's
// continuations take a value and return an Effect, so they have no way to report
// an error, which means the error is kept here and the program becomes a defect
// carrying it. The case then fails against its own expectation with a payload that
// says what was wrong, which is what a reader needs at three in the morning.
type builder struct {
	namedParked map[string]runtime.Done[any, corpusError]
	deferreds   map[string]*runtime.Deferred[any, corpusError]
	log         *eventLog
	parked      []runtime.Done[any, corpusError]
	problem     error
	fibers      map[string]*runtime.Fiber[any, corpusError]
	restore     *runtime.Restore
}

// build is one node of the corpus's vocabulary, as the program it stands for. A
// value node becomes a computation of that value, because a continuation that
// returns a value is a continuation that returns the computation of it.
func (b *builder) build(n Node, arg any) runtime.Effect[any, corpusError] {
	restore := b.restore
	if effect, ok := b.concurrency(n, arg); ok {
		return effect
	}
	switch n.Tag {
	case "dataMap":
		return b.dataMap(n)
	case "ref":
		initialValue, err := buildValue(n.Value, n.Tag, "value")
		if err != nil {
			return b.broken(err)
		}
		initial, err := asInt(initialValue, n.Tag)
		if err != nil {
			return b.broken(err)
		}
		updated, err := need(n.By, n.Tag, "by")
		if err != nil {
			return b.broken(err)
		}
		cell := runtime.RefNew(initial)
		operation, err := need(n.Name, n.Tag, "name")
		if err != nil {
			return b.broken(err)
		}
		var result any
		switch operation {
		case "get":
			result = runtime.RefGet(cell)
		case "set":
			runtime.RefSet(cell, updated)
			result = runtime.RefGet(cell)
		case "eq-same":
			result = runtime.RefEq(cell, cell)
		case "eq-distinct":
			equalCell := runtime.RefNew(initial)
			result = runtime.RefEq(cell, equalCell)
		default:
			return b.broken(fmt.Errorf("the ref node names unknown operation %q", operation))
		}
		return runtime.Succeed[any, corpusError](result)
	case "succeed":
		value, err := buildValue(n.Value, n.Tag, "value")
		if err != nil {
			return b.broken(err)
		}
		return runtime.Succeed[any, corpusError](value)
	case "fail":
		err, buildErr := buildError(n.Error, n.Tag, "error")
		if buildErr != nil {
			return b.broken(buildErr)
		}
		return runtime.Fail[any, corpusError](err)
	case "die":
		defect, err := need(n.Defect, n.Tag, "defect")
		if err != nil {
			return b.broken(err)
		}
		return runtime.Die[any, corpusError](defect)
	case "interrupt":
		return runtime.Interrupt[any, corpusError]()
	case "zeroEffect":

		// The zero Effect of a function that returned one. A description with no
		// program in it is a bug, and the machine has to survive it: Go reads the
		// nil interface as no case of its type switch, so the fiber parks and Run
		// reports a park as a defect. The JavaScript port reaches the same answer
		// only if it tests for a missing program before reading a tag off it.
		return runtime.Effect[any, corpusError]{}
	case "step":
		return b.buildStep(n)
	case "callback":
		return runtime.Callback[any, corpusError](func(done runtime.Done[any, corpusError]) runtime.Effect[any, corpusError] {
			b.parked = append(b.parked, done)
			if n.Name != nil {
				if b.namedParked == nil {
					b.namedParked = map[string]runtime.Done[any, corpusError]{}
				}
				b.namedParked[*n.Name] = done
			}
			return runtime.Effect[any, corpusError]{}
		})
	case "note":
		name, err := need(n.Name, n.Tag, "name")
		if err != nil {
			return b.broken(err)
		}
		carries := runtime.Succeed[any, corpusError](nil)
		if n.Then != nil {
			if n.Then.Tag == "" {
				return b.broken(fmt.Errorf("the %s node carries on with a program, and its then is a continuation", n.Tag))
			}
			carries = b.build(*n.Then, nil)
		}
		return b.recorded(name, carries)
	case "map":
		of, err := needNode(n.Of, n.Tag, "of")
		if err != nil {
			return b.broken(err)
		}
		with, err := needNode(n.With, n.Tag, "with")
		if err != nil {
			return b.broken(err)
		}
		return runtime.Map(b.build(of, arg), func(value any) any {
			transformed, err := b.value(with, value)
			if err != nil {
				b.complain(err)
				return nil
			}
			return transformed
		})
	case "flatMap":
		of, err := needNode(n.Of, n.Tag, "of")
		if err != nil {
			return b.broken(err)
		}
		if n.Then == nil {
			return b.broken(fmt.Errorf("the %s node has no then", n.Tag))
		}
		return runtime.FlatMap(b.build(of, arg), func(value any) runtime.Effect[any, corpusError] {
			return b.continuation(*n.Then, value, restore)
		})
	case "catch":
		of, err := needNode(n.Of, n.Tag, "of")
		if err != nil {
			return b.broken(err)
		}
		if n.Then == nil {
			return b.broken(fmt.Errorf("the %s node has no then", n.Tag))
		}
		return runtime.Catch(b.build(of, arg), func(caught corpusError) runtime.Effect[any, corpusError] {
			return b.continuation(*n.Then, caught, restore)
		})
	case "catchTag":
		of, err := needNode(n.Of, n.Tag, "of")
		if err != nil {
			return b.broken(err)
		}
		on, err := need(n.On, n.Tag, "on")
		if err != nil {
			return b.broken(err)
		}
		if n.Then == nil {
			return b.broken(fmt.Errorf("the %s node has no then", n.Tag))
		}
		return runtime.CatchTag(b.build(of, arg), on, func(caught any) runtime.Effect[any, corpusError] {
			return b.continuation(*n.Then, caught, restore)
		})
	case "bracket":
		acquire, err := needNode(n.Acquire, n.Tag, "acquire")
		if err != nil {
			return b.broken(err)
		}
		use, err := needNode(n.Use, n.Tag, "use")
		if err != nil {
			return b.broken(err)
		}
		release, err := needNode(n.Release, n.Tag, "release")
		if err != nil {
			return b.broken(err)
		}
		return runtime.AcquireUseRelease(b.build(acquire, arg),
			func(held any) runtime.Effect[any, corpusError] { return b.build(use, held) },
			func(held any, _ runtime.Exit[any, any]) runtime.Effect[any, corpusError] {
				return b.build(release, held)
			},
		)
	case "provide":
		known, err := b.primitive(n)
		if err != nil {
			return b.broken(err)
		}
		of, err := needNode(n.Of, n.Tag, "of")
		if err != nil {
			return b.broken(err)
		}
		if len(n.Value) == 0 {
			return b.broken(fmt.Errorf("the %s node has no value", n.Tag))
		}

		// build says whether the value is the shape the Go type is, and provide
		// pushes it as that type. Doing both is the point of the pair: the check
		// names the case and the push keeps the type the runtime asserts on.
		if _, err := known.build(n.Value); err != nil {
			return b.broken(err)
		}
		return known.provide(b.build(of, arg), n.Value)
	case "service":
		known, err := b.primitive(n)
		if err != nil {
			return b.broken(err)
		}
		return known.read()
	case "onInterrupt":
		of, err := needNode(n.Of, n.Tag, "of")
		if err != nil {
			return b.broken(err)
		}
		finalizer, err := needNode(n.Finalizer, n.Tag, "finalizer")
		if err != nil {
			return b.broken(err)
		}
		return runtime.OnInterrupt(b.build(of, arg), func() runtime.Effect[any, corpusError] {
			return b.build(finalizer, nil)
		})
	case "nestedBrackets":
		depth, err := need(n.Depth, n.Tag, "depth")
		if err != nil {
			return b.broken(err)
		}
		how, err := need(n.Ending, n.Tag, "ending")
		if err != nil {
			return b.broken(err)
		}
		leaf, leafErr := leafOf(how)
		if leafErr != nil {
			return b.broken(leafErr)
		}
		return nest(b, depth, leaf)
	case "deepChain":
		links, err := need(n.Links, n.Tag, "links")
		if err != nil {
			return b.broken(err)
		}
		return deepChain(links)
	}
	if value, err := b.value(n, arg); err == nil {
		return runtime.Succeed[any, corpusError](value)
	}
	return runtime.Succeed[any, corpusError](nil)
}

// buildStep is a host step: a plain function that reports an outcome when the fiber
// reaches it. It is how a program under test reaches something of the harness's
// own, and the three outcomes are the three things a host operation can report.
func (b *builder) buildStep(n Node) runtime.Effect[any, corpusError] {
	switch {
	case n.Throw != nil:
		return runtime.Sync[any, corpusError](func() runtime.Result[any, corpusError] {
			panic(*n.Throw)
		})
	case len(n.Error) > 0:
		err, buildErr := buildError(n.Error, n.Tag, "error")
		if buildErr != nil {
			return b.broken(buildErr)
		}
		return runtime.Sync[any, corpusError](func() runtime.Result[any, corpusError] {
			return runtime.Err[any, corpusError](err)
		})
	case len(n.Value) > 0:
		value, err := buildValue(n.Value, n.Tag, "value")
		if err != nil {
			return b.broken(err)
		}
		return runtime.Sync[any, corpusError](func() runtime.Result[any, corpusError] {
			return runtime.Ok[any, corpusError](value)
		})
	}
	return b.broken(fmt.Errorf("a step says one of value, error or throw"))
}

// primitive is the host primitive a node names. The Go type is what the Go runtime
// finds the entry by and the key is what the JavaScript runtime finds it by, and
// the case has to carry the pair that agrees.
func (b *builder) primitive(n Node) (primitive, error) {
	goType, err := need(n.GoType, n.Tag, "goType")
	if err != nil {
		return primitive{}, err
	}
	key, err := need(n.Key, n.Tag, "key")
	if err != nil {
		return primitive{}, err
	}
	known, ok := primitives[goType]
	if !ok {
		return primitive{}, fmt.Errorf("the %s node names the Go type %q, and this harness has no such type", n.Tag, goType)
	}
	if known.key != key {
		return primitive{}, fmt.Errorf("the %s node reads the Go type %q under the key %q, and that type is read under the key %q", n.Tag, goType, key, known.key)
	}
	return known, nil
}

// continuation is what a flatMap, a catch or a catchTag does next: note a name,
// and return a program. It has no tag because it is not a program of its own;
// it is what runs after a program finishes, with the active mask restore.
func (b *builder) continuation(t Node, arg any, restore *runtime.Restore) runtime.Effect[any, corpusError] {
	previous := b.restore
	b.restore = restore
	defer func() { b.restore = previous }()
	if t.Tag != "" {
		return b.broken(fmt.Errorf("a continuation is a note and a return, and %q is neither", t.Tag))
	}
	if t.Return == nil {
		return b.broken(errors.New("a continuation has no return, and a continuation that returns nothing is a bug"))
	}
	return b.recorded(deref(t.Note), b.build(*t.Return, arg))
}

// recorded is a step that writes a name to the log and then carries on. A note is
// a step and not a side effect, so a name in the log means the fiber reached it,
// which is what both the count of a release and the order of events rest on.
func (b *builder) recorded(name string, effect runtime.Effect[any, corpusError]) runtime.Effect[any, corpusError] {
	if name == "" {
		return effect
	}
	note := runtime.Sync[any, corpusError](func() runtime.Result[any, corpusError] {
		b.log.note(name)
		return runtime.Ok[any, corpusError](nil)
	})
	return runtime.FlatMap(note, func(any) runtime.Effect[any, corpusError] { return effect })
}

// broken keeps the first thing the harness could not build and returns a program
// that ends there. The case is failed with the message once the run is over, so a
// broken corpus is a report of what is wrong and never a quiet result.
func (b *builder) broken(err error) runtime.Effect[any, corpusError] {
	b.complain(err)
	return runtime.Die[any, corpusError](err.Error())
}

// complain is broken without the program. A value node is read inside a
// continuation the spec gives no way to fail in, so the error is only kept.
func (b *builder) complain(err error) {
	if err != nil && b.problem == nil {
		b.problem = err
	}
}

// value is one value node of the corpus, read against the value its continuation
// received.
func (b *builder) value(n Node, arg any) (any, error) {
	switch n.Tag {
	case "arg":
		return arg, nil
	case "field":
		of, err := needNode(n.Of, n.Tag, "of")
		if err != nil {
			return nil, err
		}
		name, err := need(n.Name, n.Tag, "name")
		if err != nil {
			return nil, err
		}
		held, err := b.value(of, arg)
		if err != nil {
			return nil, err
		}
		return fieldOf(held, name)
	case "add":
		return b.arithmetic(n, arg, func(a, by int) int { return a + by })
	case "mul":
		return b.arithmetic(n, arg, func(a, by int) int { return a * by })
	case "prefix":
		of, err := needNode(n.Of, n.Tag, "of")
		if err != nil {
			return nil, err
		}
		text, err := need(n.Text, n.Tag, "text")
		if err != nil {
			return nil, err
		}
		held, err := b.value(of, arg)
		if err != nil {
			return nil, err
		}
		word, err := asString(held, n.Tag)
		if err != nil {
			return nil, err
		}
		return text + word, nil
	case "clock":
		of, err := needNode(n.Of, n.Tag, "of")
		if err != nil {
			return nil, err
		}
		held, err := b.value(of, arg)
		if err != nil {
			return nil, err
		}
		hour, err := asInt(held, n.Tag)
		if err != nil {
			return nil, err
		}
		return Clock{Hour: hour}, nil
	}
	return nil, fmt.Errorf("%q is not a value, so it cannot be read as one", n.Tag)
}

func (b *builder) arithmetic(n Node, arg any, apply func(int, int) int) (any, error) {
	of, err := needNode(n.Of, n.Tag, "of")
	if err != nil {
		return nil, err
	}
	by, err := need(n.By, n.Tag, "by")
	if err != nil {
		return nil, err
	}
	held, err := b.value(of, arg)
	if err != nil {
		return nil, err
	}
	number, err := asInt(held, n.Tag)
	if err != nil {
		return nil, err
	}
	return apply(number, by), nil
}

// perform is one step of the script. A wake goes to the operation the program
// parked on most recently, and parking is not undone by a wake, so a case can wake
// the same operation twice and see whether the machine drops the second.
func (b *builder) perform(index int, step Step, fiber *runtime.Fiber[any, corpusError], schedule func(runtime.Effect[any, corpusError])) error {
	if step.Cancel {
		fiber.InterruptUnsafe()
		return nil
	}
	if handled, err := b.performDeferred(step, schedule); handled || err != nil {
		return err
	}
	return b.performCallback(index, step)
}

func (b *builder) performCallback(index int, step Step) error {
	if len(b.parked) == 0 {
		return fmt.Errorf("script step %d wakes an operation that was never parked", index)
	}
	done := b.parked[len(b.parked)-1]
	if step.Wake.Name != "" {
		done = b.namedParked[step.Wake.Name]
		if done == nil {
			return fmt.Errorf("unknown parked operation %q", step.Wake.Name)
		}
	}
	if len(step.Wake.Value) > 0 {
		value, err := buildValue(step.Wake.Value, "wake", "value")
		if err != nil {
			return err
		}
		done(runtime.Succeed[any, corpusError](value))
		return nil
	}
	err, buildErr := buildError(step.Wake.Error, "wake", "error")
	if buildErr != nil {
		return buildErr
	}
	done(runtime.Fail[any, corpusError](err))
	return nil
}

func (b *builder) performDeferred(step Step, schedule func(runtime.Effect[any, corpusError])) (bool, error) {
	if step.Wake.Name != "" {
		if cell := b.deferreds[step.Wake.Name]; cell != nil {
			if len(step.Wake.Value) > 0 {
				value, err := buildValue(step.Wake.Value, "wake", "value")
				if err != nil {
					return true, err
				}
				schedule(runtime.Map(cell.Done(runtime.Succeeded[any, corpusError](value)), func(bool) any { return nil }))
				return true, nil
			}
			error, err := buildError(step.Wake.Error, "wake", "error")
			if err != nil {
				return true, err
			}
			schedule(runtime.Map(cell.Fail(error), func(bool) any { return nil }))
			return true, nil
		}
	}
	return false, nil
}

// deepChain builds a chain of links, every one of them a step that adds one, so the
// machine really does run all of them rather than collapsing them at build time.
func deepChain(links int) runtime.Effect[any, corpusError] {
	chain := runtime.Succeed[any, corpusError](0)
	for i := 0; i < links; i++ {
		chain = runtime.FlatMap(chain, func(held any) runtime.Effect[any, corpusError] {
			number, _ := held.(int)
			return runtime.Sync(func() runtime.Result[any, corpusError] {
				return runtime.Ok[any, corpusError](number + 1)
			})
		})
	}
	return chain
}

// nest builds the nesting by recursion at construction time, which is the shape a
// program of nested scopes has. Every release is a note, so the count of releases
// is the count of the scopes that ran on the way out, whatever the depth.
func nest(b *builder, depth int, leaf runtime.Effect[any, corpusError]) runtime.Effect[any, corpusError] {
	if depth == 0 {
		return leaf
	}
	return runtime.AcquireUseRelease(
		runtime.Succeed[any, corpusError]("resource"),
		func(any) runtime.Effect[any, corpusError] { return nest(b, depth-1, leaf) },
		func(any, runtime.Exit[any, any]) runtime.Effect[any, corpusError] {
			return b.recorded("release", runtime.Succeed[any, corpusError](nil))
		},
	)
}

// leafOf is the innermost use of a nest of brackets, ending in the named way.
func leafOf(how string) (runtime.Effect[any, corpusError], error) {
	switch how {
	case "success":
		return runtime.Succeed[any, corpusError]("leaf"), nil
	case "typed-failure":
		return runtime.Fail[any, corpusError](invalid{Why: "the leaf failed"}), nil
	case "defect":
		return runtime.Die[any, corpusError]("a bug in the leaf"), nil
	case "interruption":
		return runtime.Interrupt[any, corpusError](), nil
	}
	return runtime.Effect[any, corpusError]{}, fmt.Errorf("%q is not a way for a computation to end, so it cannot be the end of a nest of them", how)
}

// buildValue turns a value from the corpus into the Go value it stands for, and
// renderValue is the other way. Between them they are the whole boundary the
// corpus crosses: inside them is a Go value that Go's type system can talk about,
// and outside them is JSON that both runtimes can read.
func buildValue(raw json.RawMessage, tag, field string) (any, error) {
	if len(raw) == 0 {
		return nil, fmt.Errorf("the %s node has no %s", tag, field)
	}
	return decodeValue(raw)
}

func decodeValue(raw json.RawMessage) (any, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return nil, errors.New("the corpus has a value with nothing in it")
	}
	switch trimmed[0] {
	case 'n':
		if !bytes.Equal(trimmed, []byte("null")) {
			return nil, fmt.Errorf("%s is not a value the corpus has", trimmed)
		}
		return nil, nil
	case '"':
		var text string
		if err := json.Unmarshal(trimmed, &text); err != nil {
			return nil, err
		}
		return text, nil
	case 't', 'f':
		var boolean bool
		if err := json.Unmarshal(trimmed, &boolean); err != nil {
			return nil, err
		}
		return boolean, nil
	case '{':
		var shape valueShape
		if err := strictUnmarshal(trimmed, &shape); err != nil {
			return nil, err
		}
		return shape.value()
	}
	var number json.Number
	if err := json.Unmarshal(trimmed, &number); err != nil {
		return nil, err
	}
	whole, err := number.Int64()
	if err != nil {
		return nil, fmt.Errorf("the corpus number %s is not a whole number, and the numbers the corpus has are whole", number)
	}
	return int(whole), nil
}

func buildError(raw json.RawMessage, tag, field string) (corpusError, error) {
	if len(raw) == 0 {
		return nil, fmt.Errorf("the %s node has no %s", tag, field)
	}
	value, err := decodeValue(raw)
	if err != nil {
		return nil, err
	}
	err2, ok := value.(corpusError)
	if !ok {
		return nil, fmt.Errorf("a %s has to be a case of the error union, and %v is not one: it carries no tag", field, value)
	}
	return err2, nil
}

// valueShape is every shape a corpus value can be, in one place, so a value with a
// field no shape has is refused where it is read rather than quietly dropped.
type valueShape struct {
	Tag   string          `json:"tag"`
	Hour  int             `json:"hour,omitempty"`
	Level int             `json:"level,omitempty"`
	Key   string          `json:"key,omitempty"`
	Why   string          `json:"why,omitempty"`
	Clock json.RawMessage `json:"clock,omitempty"`
	Log   json.RawMessage `json:"log,omitempty"`
}

func (s valueShape) value() (any, error) {
	switch s.Tag {
	case "":
		record := map[string]any{}
		if len(s.Clock) > 0 {
			value, err := decodeValue(s.Clock)
			if err != nil {
				return nil, err
			}
			record["clock"] = value
		}
		if len(s.Log) > 0 {
			value, err := decodeValue(s.Log)
			if err != nil {
				return nil, err
			}
			record["log"] = value
		}
		if len(record) == 0 {
			return nil, errors.New("the corpus object has no supported fields")
		}
		return record, nil
	case "Clock":
		return Clock{Hour: s.Hour}, nil
	case "Log":
		return Log{Level: s.Level}, nil
	case "NotFound":
		return notFound{Key: s.Key}, nil
	case "Invalid":
		return invalid{Why: s.Why}, nil
	}
	return nil, fmt.Errorf("the corpus has no value of the shape %q: a value is null, a whole number, a string, or a Clock, a Log, a NotFound or an Invalid", s.Tag)
}

func renderValue(value any) (any, error) {
	switch held := value.(type) {
	case nil:
		return nil, nil
	case int:
		return held, nil
	case bool:
		return held, nil
	case string:
		return held, nil
	case Clock:
		return valueShape{Tag: "Clock", Hour: held.Hour}, nil
	case Log:
		return valueShape{Tag: "Log", Level: held.Level}, nil
	case notFound:
		return valueShape{Tag: "NotFound", Key: held.Key}, nil
	case invalid:
		return valueShape{Tag: "Invalid", Why: held.Why}, nil
	case []any:
		out := make([]any, len(held))
		for i, item := range held {
			rendered, err := renderValue(item)
			if err != nil {
				return nil, err
			}
			out[i] = rendered
		}
		return out, nil
	case map[string]any:
		out := make(map[string]any, len(held))
		for key, item := range held {
			rendered, err := renderValue(item)
			if err != nil {
				return nil, err
			}
			out[key] = rendered
		}
		return out, nil
	}
	return nil, fmt.Errorf("a corpus value the harness cannot render back: %T", value)
}

// fieldOf reads a named field off a corpus value. The corpus values are the only
// Go types the harness knows, so the read is a type switch: this is the harness
// crossing into Go's type system, and the runtime itself never does it.
func fieldOf(value any, name string) (any, error) {
	switch held := value.(type) {
	case Clock:
		if name == "hour" {
			return held.Hour, nil
		}
	case Log:
		if name == "level" {
			return held.Level, nil
		}
	case notFound:
		if name == "key" {
			return held.Key, nil
		}
	case invalid:
		if name == "why" {
			return held.Why, nil
		}
	}
	return nil, fmt.Errorf("no corpus value has a field %q, and the one read is a %T", name, value)
}

func asInt(value any, tag string) (int, error) {
	number, ok := value.(int)
	if !ok {
		return 0, fmt.Errorf("the %s node reads a whole number, and %T is not one", tag, value)
	}
	return number, nil
}

func asString(value any, tag string) (string, error) {
	word, ok := value.(string)
	if !ok {
		return "", fmt.Errorf("the %s node reads text, and %T is not text", tag, value)
	}
	return word, nil
}

func need[T any](field *T, tag, name string) (T, error) {
	var zero T
	if field == nil {
		return zero, fmt.Errorf("the %s node has no %s", tag, name)
	}
	return *field, nil
}

func needNode(field *Node, tag, name string) (Node, error) {
	if field == nil {
		return Node{}, fmt.Errorf("the %s node has no %s", tag, name)
	}
	return *field, nil
}

func deref(field *string) string {
	if field == nil {
		return ""
	}
	return *field
}
