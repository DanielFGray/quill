package conformance

import (
	"fmt"
	"quill/internal/runtime"
)

func renderReasons[E any](cause runtime.Cause[E]) []map[string]any {
	reasons := make([]map[string]any, 0, len(cause.Reasons()))
	for _, r := range cause.Reasons() {
		switch {
		case r.IsFailure():
			e, _ := r.Typed()
			v, err := renderValue(e)
			if err != nil {
				v = err.Error()
			}
			reasons = append(reasons, map[string]any{"kind": "typed-failure", "value": v})
		case r.IsDefect():
			defect, _ := r.Defect()
			reasons = append(reasons, map[string]any{"kind": "defect", "payload": fmt.Sprint(defect)})
		case r.IsInterrupted():
			by, _ := r.InterruptedBy()
			reasons = append(reasons, map[string]any{"kind": "interruption", "by": int(by)})
		}
	}
	return reasons
}
func (b *builder) concurrency(n Node, arg any) (runtime.Effect[any, corpusError], bool) {
	if effect, ok := b.combinator(n, arg); ok {
		return effect, true
	}
	return b.kernelNode(n, arg)
}

func (b *builder) kernelNode(n Node, arg any) (runtime.Effect[any, corpusError], bool) {
	switch n.Tag {
	case "deferred":
		cell := runtime.NewDeferred[any, corpusError]()
		completion := deref(n.Completion)
		if completion == "await" {
			name, err := need(n.Name, n.Tag, "name")
			if err != nil {
				return b.broken(err), true
			}
			if b.deferreds == nil {
				b.deferreds = make(map[string]*runtime.Deferred[any, corpusError])
			}
			b.deferreds[name] = cell
			return cell.Await(), true
		}
		var complete runtime.Effect[bool, corpusError]
		switch completion {
		case "fail", "failCause":
			error, err := buildError(n.Error, n.Tag, "error")
			if err != nil {
				return b.broken(err), true
			}
			if completion == "fail" {
				complete = cell.Fail(error)
			} else {
				complete = cell.FailCause(runtime.FailCause[corpusError](error))
			}
		case "die":
			if n.Defect == nil {
				return b.broken(fmt.Errorf("the deferred node has no defect")), true
			}
			complete = cell.Die(*n.Defect)
		case "interrupt":
			complete = cell.Interrupt()
		default:
			value, err := buildValue(n.Value, n.Tag, "value")
			if err != nil {
				return b.broken(err), true
			}
			complete = cell.Done(runtime.Succeeded[any, corpusError](value))
		}
		return runtime.FlatMap(complete, func(bool) runtime.Effect[any, corpusError] {
			return cell.Await()
		}), true
	case "throw":
		panic(deref(n.Throw))
	case "scoped":
		return runtime.Scoped(b.build(*n.Of, arg)), true
	case "uninterruptible":
		return runtime.Uninterruptible(b.build(*n.Of, arg)), true
	case "interruptible":
		return runtime.Interruptible(b.build(*n.Of, arg)), true
	case "mask":
		return runtime.UninterruptibleMask(func(restore runtime.Restore) runtime.Effect[any, corpusError] {
			previous := b.restore
			b.restore = &restore
			body := b.build(*n.Of, arg)
			b.restore = previous
			return body
		}), true
	case "restore":
		if b.restore == nil {
			return b.broken(fmt.Errorf("restore outside a mask")), true
		}
		return b.restore.Apply(b.build(*n.Of, arg)), true
	case "onExit":
		return runtime.OnExit(b.build(*n.Of, arg), func(exit runtime.Exit[any, corpusError]) runtime.Effect[any, corpusError] {
			return b.build(*n.Finalizer, exit)
		}), true
	case "addFinalizer":
		return runtime.AddFinalizer(func(exit runtime.Exit[any, any]) runtime.Effect[any, corpusError] { return b.build(*n.Finalizer, exit) }), true
	case "acquireRelease":
		return runtime.AcquireRelease(b.build(*n.Acquire, arg), func(resource any, exit runtime.Exit[any, any]) runtime.Effect[any, corpusError] {
			return b.build(*n.Release, resource)
		}), true
	case "forkChild", "forkDetach", "forkScoped", "forkIn":
		self := b.build(*n.Of, arg)
		remember := func(f *runtime.Fiber[any, corpusError]) any {
			if n.Name != nil {
				if b.fibers == nil {
					b.fibers = map[string]*runtime.Fiber[any, corpusError]{}
				}
				b.fibers[*n.Name] = f
			}
			return nil
		}
		switch n.Tag {
		case "forkChild":
			return runtime.Map(runtime.ForkChild(self), remember), true
		case "forkDetach":
			return runtime.Map(runtime.ForkDetach(self), remember), true
		case "forkScoped":
			return runtime.Map(runtime.ForkScoped(self), remember), true
		case "forkIn":
			return runtime.FlatMap(serviceEffect(runtime.Service[*runtime.Scope]()), func(v any) runtime.Effect[any, corpusError] {
				return runtime.Map(runtime.ForkIn(self, v.(*runtime.Scope)), remember)
			}), true
		}
	case "join", "await", "interruptFiber":
		lookup := runtime.Sync(func() runtime.Result[*runtime.Fiber[any, corpusError], corpusError] {
			f := b.fibers[deref(n.Name)]
			if f == nil {
				panic("unknown fiber " + deref(n.Name))
			}
			return runtime.Ok[*runtime.Fiber[any, corpusError], corpusError](f)
		})
		return runtime.FlatMap(lookup, func(f *runtime.Fiber[any, corpusError]) runtime.Effect[any, corpusError] {
			switch n.Tag {
			case "join":
				return f.Join()
			case "await":
				return runtime.Map(f.Await(), func(exit runtime.Exit[any, corpusError]) any { return kindOf(exit) })
			default:
				return f.Interrupt()
			}
		}), true
	case "interruptAll":
		return runtime.FlatMap(runtime.Sync(func() runtime.Result[[]runtime.FiberHandle, corpusError] {
			fibers := make([]runtime.FiberHandle, len(n.Names))
			for i, name := range n.Names {
				f := b.fibers[name]
				if f == nil {
					panic("unknown fiber " + name)
				}
				fibers[i] = f
			}
			return runtime.Ok[[]runtime.FiberHandle, corpusError](fibers)
		}), func(fibers []runtime.FiberHandle) runtime.Effect[any, corpusError] {
			return runtime.InterruptAll[corpusError](fibers...)
		}), true
	}
	return runtime.Effect[any, corpusError]{}, false
}

func (b *builder) combinator(n Node, arg any) (runtime.Effect[any, corpusError], bool) {
	switch n.Tag {
	case "orDie":
		return b.orDieNode(n, arg), true
	case "all", "allResults", "forEach", "withConcurrency":
		return b.listNode(n, arg), true
	case "zipWith":
		return b.zipWithNode(n), true
	case "race", "raceFirst", "raceAll":
		return b.raceNode(n), true
	default:
		return runtime.Effect[any, corpusError]{}, false
	}
}

func (b *builder) orDieNode(n Node, arg any) runtime.Effect[any, corpusError] {
	of, err := needNode(n.Of, n.Tag, "of")
	if err != nil {
		return b.broken(err)
	}
	return runtime.Catch(runtime.OrDie(b.build(of, arg)), func(error runtime.Never) runtime.Effect[any, corpusError] {
		return runtime.Die[any, corpusError](error)
	})
}

func (b *builder) listNode(n Node, arg any) runtime.Effect[any, corpusError] {
	concurrency, err := buildConcurrency(n)
	if err != nil {
		return b.broken(err)
	}
	if n.Tag == "withConcurrency" {
		of, err := needNode(n.Of, n.Tag, "of")
		if err != nil {
			return b.broken(err)
		}
		return runtime.WithConcurrency(concurrency, b.build(of, arg))
	}
	if n.Tag == "forEach" {
		return runtime.Map(runtime.ForEach(concurrency, n.Effects, func(item Node, _ int) runtime.Effect[any, corpusError] {
			return b.build(item, nil)
		}), func(values []any) any { return values })
	}
	effects := buildEffects(b, n.Effects)
	if n.Tag == "all" {
		return runtime.Map(runtime.All(concurrency, effects), func(values []any) any { return values })
	}
	return runtime.Map(runtime.AllResults(concurrency, effects), func(exits []runtime.Exit[any, corpusError]) any {
		out := make([]any, len(exits))
		for i, exit := range exits {
			out[i] = summarizeExit(exit)
		}
		return out
	})
}

func (b *builder) zipWithNode(n Node) runtime.Effect[any, corpusError] {
	concurrency, err := buildConcurrency(n)
	if err != nil {
		return b.broken(err)
	}
	if len(n.Effects) != 2 {
		return b.broken(fmt.Errorf("zipWith needs two effects, found %d", len(n.Effects)))
	}
	effects := buildEffects(b, n.Effects)
	return runtime.ZipWith(concurrency, effects[0], effects[1], func(left, right any) any {
		a, leftErr := asInt(left, n.Tag)
		bb, rightErr := asInt(right, n.Tag)
		if leftErr != nil {
			b.complain(leftErr)
			return nil
		}
		if rightErr != nil {
			b.complain(rightErr)
			return nil
		}
		return a + bb
	})
}

func (b *builder) raceNode(n Node) runtime.Effect[any, corpusError] {
	concurrency, err := buildConcurrency(n)
	if err != nil {
		return b.broken(err)
	}
	effects := buildEffects(b, n.Effects)
	if n.Tag == "raceAll" {
		return runtime.RaceAll(concurrency, effects)
	}
	if len(effects) != 2 {
		return b.broken(fmt.Errorf("%s needs two effects, found %d", n.Tag, len(effects)))
	}
	if n.Tag == "race" {
		return runtime.Race(concurrency, effects[0], effects[1])
	}
	return runtime.RaceFirst(concurrency, effects[0], effects[1])
}

func buildConcurrency(n Node) (runtime.Concurrency, error) {
	name, err := need(n.Concurrency, n.Tag, "concurrency")
	if err != nil {
		return runtime.Sequential(), err
	}
	switch name {
	case "sequential":
		return runtime.Sequential(), nil
	case "unbounded":
		return runtime.Unbounded(), nil
	case "inherit":
		return runtime.Inherit(), nil
	case "bounded":
		limit, err := need(n.Limit, n.Tag, "limit")
		if err != nil {
			return runtime.Sequential(), err
		}
		if limit < 1 {
			return runtime.Sequential(), fmt.Errorf("the %s node has a non-positive limit %d", n.Tag, limit)
		}
		return runtime.Bounded(limit), nil
	default:
		return runtime.Sequential(), fmt.Errorf("the %s node names unknown concurrency %q", n.Tag, name)
	}
}

func buildEffects(b *builder, nodes []Node) []runtime.Effect[any, corpusError] {
	effects := make([]runtime.Effect[any, corpusError], len(nodes))
	for i, node := range nodes {
		effects[i] = b.build(node, nil)
	}
	return effects
}

func summarizeExit(exit runtime.Exit[any, corpusError]) map[string]any {
	if value, ok := exit.Value(); ok {
		return map[string]any{"kind": "success", "value": value}
	}
	cause, _ := exit.Cause()
	if cause.IsFailure() && !cause.IsDefect() && !cause.IsInterrupted() {
		failure, _ := cause.Typed()
		return map[string]any{"kind": "typed-failure", "value": failure}
	}
	if cause.IsDefect() && !cause.IsFailure() && !cause.IsInterrupted() {
		defect, _ := cause.Defect()
		return map[string]any{"kind": "defect", "value": fmt.Sprint(defect)}
	}
	if cause.IsInterrupted() && !cause.IsFailure() && !cause.IsDefect() {
		by, _ := cause.InterruptedBy()
		return map[string]any{"kind": "interruption", "by": int(by)}
	}
	return map[string]any{"kind": "multi-cause", "reasons": renderReasons(cause)}
}
