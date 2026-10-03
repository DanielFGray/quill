package runtime

import "reflect"

// Defaults is the run's table of service defaults. Effect 4.0.0 Context.ts get
// falls back to a Reference's default; Layer.ts MemoMap builds a layer once.
// The table maps a service type to (its layer, how to pick the service out of
// the layer's record). The memo maps a layer to its Deferred, so one layer that
// provides two services is built once. A completed failure stays in the
// Deferred: a later reader of the same run sees that failure and does not
// retry, matching MemoMapImpl.getOrElseMemoize completing the Deferred with the
// build's Exit. Effect's MemoMap also tracks an observer count to release an
// entry for rebuilding across scopes; one Run never rebuilds after main ends,
// so this table has no observer count.
type Defaults struct {
	services map[reflect.Type]defaultBinding
	memo     map[*DefaultLayer]*Deferred[any, any]
}

// DefaultLayer is one layer Effect identity for memoization. Two service
// bindings that share a *DefaultLayer share one build. Effect 4.0.0 Layer.ts
// MemoMap keys by Layer object identity.
type DefaultLayer struct {
	build Effect[any, any]
}

type defaultBinding struct {
	layer *DefaultLayer
	pick  func(any) (any, error)
}

// NewDefaults is an empty table. MemoMap.ts makeMemoMapUnsafe.
func NewDefaults() *Defaults {
	return &Defaults{
		services: map[reflect.Type]defaultBinding{},
		memo:     map[*DefaultLayer]*Deferred[any, any]{},
	}
}

// NewDefaultLayer wraps a layer Effect that produces a record (or a single
// service value). Pointer identity is the memo key.
func NewDefaultLayer[A, E any](build Effect[A, E]) *DefaultLayer {
	return &DefaultLayer{build: fromProgram[any, any](Map(build, func(v A) any { return v }).program)}
}

// SetDefaultFrom registers T as picked from the layer's built record. A pick
// error defects the lookup instead of returning a zero service value.
func SetDefaultFrom[T any](d *Defaults, layer *DefaultLayer, pick func(any) (T, error)) {
	d.services[reflect.TypeFor[T]()] = defaultBinding{
		layer: layer,
		pick: func(v any) (any, error) {
			return pick(v)
		},
	}
}

// SetDefault registers a single-service layer: the build's value is T itself.
func SetDefault[T any](d *Defaults, build Effect[T, any]) {
	SetDefaultFrom(d, NewDefaultLayer(build), func(v any) (T, error) { return asValue[T](v), nil })
}

func (d *Defaults) lookup(typ reflect.Type) (defaultBinding, bool) {
	binding, ok := d.services[typ]
	return binding, ok
}

func defaultService[T any](f *fiber, binding defaultBinding) program {
	d := f.scheduler.defaults
	entry, exists := d.memo[binding.layer]
	picked := func(record any) Effect[T, any] {
		value, err := binding.pick(record)
		if err != nil {
			return Die[T, any](err)
		}
		return Succeed[T, any](asValue[T](value))
	}
	if !exists {
		entry = NewDeferred[any, any]()
		d.memo[binding.layer] = entry
		build := OnExit(withRootScope(binding.layer.build), func(exit Exit[any, any]) Effect[any, any] {
			return Map(entry.Done(exit), func(bool) any { return nil })
		})
		started := FlatMap(ForkIn(build, f.scheduler.rootScope), func(*Fiber[any, any]) Effect[any, any] {
			return entry.Await()
		})
		return FlatMap(started, func(record any) Effect[T, any] { return picked(record) }).program
	}
	return FlatMap(entry.Await(), func(record any) Effect[T, any] { return picked(record) }).program
}

// withRootScope runs self against the run's root Scope. A default's
// acquireRelease registers there and is released when Run closes that scope
// after main, not when a nested provide's scope ends. The scheduler creates its
// root Scope at construction, so a build always has one.
func withRootScope[A, E any](self Effect[A, E]) Effect[A, E] {
	return fromProgram[A, E](stepProgram(func(f *fiber) program {
		root := f.scheduler.rootScope
		previous := f.provided
		f.provided = []any{root}
		f.onLeave(func(outcome program) program {
			f.provided = previous
			return outcome
		})
		return self.program
	}))
}
