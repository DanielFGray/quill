package gen

// Source is the single stream of choices a generation reads. Each Pick consumes
// one input byte, so a mutation of one byte changes one decision and the same bytes
// always give the same program. When the bytes run out every choice takes option 0,
// which each rule list orders as its smallest option, so a short input still ends
// in a finished program.
type Source struct {
	data []byte
	pos  int
	// made records the node a mutation chose and replay is the node to choose
	// instead (mutate_site.go).
	made   *chosenTarget
	replay *chosenTarget
}

// NewSource reads choices from data.
func NewSource(data []byte) *Source { return &Source{data: data} }

// Pick returns a choice in [0, n). It returns 0 for n <= 1 without consuming a byte.
func (s *Source) Pick(n int) int {
	if n <= 1 || s.pos >= len(s.data) {
		return 0
	}
	b := s.data[s.pos]
	s.pos++
	return int(b) % n
}

// Consumed reports how many input bytes the generation has read.
func (s *Source) Consumed() int { return s.pos }
