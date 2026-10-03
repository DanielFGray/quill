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
	switch n.Tag {
	case "deferred":
		cell := runtime.NewDeferred[any, corpusError]()
		completion := deref(n.Completion)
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
