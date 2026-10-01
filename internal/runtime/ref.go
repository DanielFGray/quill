package runtime

// Ref is a mutable cell. The pointed-to Ref value is the cell identity; keeping
// the value inline makes the cell itself a one-field wrapper.
type Ref[T any] struct {
	value T
}

// RefNew allocates a cell containing value.
func RefNew[T any](value T) *Ref[T] { return &Ref[T]{value: value} }

// RefGet returns the cell's current value.
func RefGet[T any](ref *Ref[T]) T { return ref.value }

// RefSet replaces the cell's current value.
func RefSet[T any](ref *Ref[T], value T) struct{} {
	ref.value = value
	return struct{}{}
}

// RefEq reports whether left and right are the same cell.
func RefEq[T any](left, right *Ref[T]) bool { return left == right }

func (ref *Ref[T]) refIdentity() any { return ref }
