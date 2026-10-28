package gen

import "testing"

// The same bytes give the same choices and the same program, and a program is a pure
// function of its bytes: nothing outside the input decides a choice.
func TestSourceAndGenerationAreDeterministic(t *testing.T) {
	a, b := NewSource([]byte{7, 200, 3}), NewSource([]byte{7, 200, 3})
	for i := 0; i < 5; i++ {
		if x, y := a.Pick(10), b.Pick(10); x != y {
			t.Fatalf("pick %d differs: %d, %d", i, x, y)
		}
	}
	data := seedBytes(42, 150)
	first, _, err := Generate(data)
	if err != nil {
		t.Fatal(err)
	}
	second, _, _ := Generate(data)
	if first.Program.Source() != second.Program.Source() {
		t.Fatal("the same bytes gave two different programs")
	}
}

// When the bytes run out every choice is option 0 and consumes nothing, which each
// rule list orders as its smallest option; a single option never consumes a byte.
func TestSourceTakesTheSmallestOptionWhenExhausted(t *testing.T) {
	s := NewSource([]byte{9})
	if got := s.Pick(1); got != 0 || s.Consumed() != 0 {
		t.Fatalf("a one-option pick must be 0 and free; got %d, consumed %d", got, s.Consumed())
	}
	if got := s.Pick(4); got != 1 || s.Consumed() != 1 {
		t.Fatalf("Pick(4) of byte 9 = %d, consumed %d, want 1 and 1", got, s.Consumed())
	}
	for i := 0; i < 3; i++ {
		if got := s.Pick(7); got != 0 {
			t.Fatalf("an exhausted pick must be 0, got %d", got)
		}
	}
	empty, _, err := Generate(nil)
	if err != nil {
		t.Fatalf("empty input must still give a program: %v", err)
	}
	if err := empty.Program.Validate(); err != nil {
		t.Fatal(err)
	}
}

// One flipped byte changes one decision, and the rest of the program follows the
// bytes after it: two inputs that differ in one byte share their choices before it.
func TestOneByteChangesOneDecision(t *testing.T) {
	a, b := NewSource([]byte{1, 2, 3, 4}), NewSource([]byte{1, 2, 9, 4})
	for i := 0; i < 4; i++ {
		x, y := a.Pick(256), b.Pick(256)
		if (x != y) != (i == 2) {
			t.Fatalf("pick %d: %d vs %d; only pick 2 may differ", i, x, y)
		}
	}
}
