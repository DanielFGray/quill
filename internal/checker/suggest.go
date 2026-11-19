package checker

import (
	"slices"

	"quill/internal/types"
)

// suggestName is the in-scope name closest to want by Damerau-Levenshtein
// distance, or "" when nothing is close enough. A candidate counts only when
// its distance is at most 2 and at most a third of want's length in
// characters; ties go to the first name in sorted order.
func suggestName(want string, candidates []string) string {
	limit := min(len([]rune(want))/3, 2)
	if limit < 1 {
		return ""
	}
	sorted := slices.Clone(candidates)
	slices.Sort(sorted)
	best, bestDistance := "", limit+1
	for _, candidate := range sorted {
		if candidate == want {
			continue
		}
		if distance := damerauLevenshtein(want, candidate); distance < bestDistance {
			best, bestDistance = candidate, distance
		}
	}
	return best
}

// valueNamesInScope is every value name an unbound name could have meant: the
// locals and module bindings the lookup reads. The core's err, expect and proof
// are left out, because each one alone is a different error, not a fix.
func (c *Checker) valueNamesInScope(local map[string]localBinding) []string {
	names := newNameSet()
	for name := range local {
		names.add(name)
	}
	for name, id := range c.scope.names() {
		if o := c.objects[id]; o == nil || o.typ == nil {
			continue
		}
		switch id {
		case coreErr, coreExpect, coreProof:
			continue
		}
		names.add(name)
	}
	return names.list
}

// typeNamesInScope is every type name an undeclared type could have meant.
func (c *Checker) typeNamesInScope() []string {
	names := newNameSet()
	for _, name := range builtinTypeNames {
		names.add(name)
	}
	names.add(types.Effect.Name)
	for id := range c.typeParams {
		names.add(id.Name)
	}
	for id := range c.adtNames {
		names.add(id.Name)
	}
	for name, id := range c.scope.names() {
		if o := c.objects[id]; o != nil && (o.alias != nil || o.refinement != nil) {
			names.add(name)
		}
	}
	return names.list
}

// damerauLevenshtein is the optimal-string-alignment distance over characters:
// insertions, deletions, substitutions, and transposition of two adjacent
// characters.
func damerauLevenshtein(left, right string) int {
	a, b := []rune(left), []rune(right)
	// d[i][j] is the distance between a[:i] and b[:j].
	d := make([][]int, len(a)+1)
	for i := range d {
		d[i] = make([]int, len(b)+1)
		d[i][0] = i
	}
	for j := range d[0] {
		d[0][j] = j
	}
	for i := 1; i <= len(a); i++ {
		for j := 1; j <= len(b); j++ {
			cost := 1
			if a[i-1] == b[j-1] {
				cost = 0
			}
			d[i][j] = min(d[i-1][j]+1, d[i][j-1]+1, d[i-1][j-1]+cost)
			if i > 1 && j > 1 && a[i-1] == b[j-2] && a[i-2] == b[j-1] {
				d[i][j] = min(d[i][j], d[i-2][j-2]+1)
			}
		}
	}
	return d[len(a)][len(b)]
}

// nameSet keeps names in insertion order without duplicates.
type nameSet struct {
	seen map[string]bool
	list []string
}

func newNameSet() *nameSet { return &nameSet{seen: map[string]bool{}} }

func (s *nameSet) add(name string) {
	if name == "" || s.seen[name] {
		return
	}
	s.seen[name] = true
	s.list = append(s.list, name)
}
