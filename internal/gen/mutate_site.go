package gen

// This file names a mutation's site so that a shrinking program keeps it. A site
// chosen by its index in the list of candidates moves when the shrinker removes a
// node ahead of it; a site named by its path in the tree stays on the same node
// for as long as the path exists.

// Target names where a mutant's edit was made.
type Target struct {
	Path Path
	// Within is which of the operator's edits at that node was made, in the order
	// the operator lists them: an operator may offer several edits at one node, such
	// as one per tag or per arm.
	Within int
	// Skip is how many input bytes the choice of the edit consumed. A replay reads
	// the later choices of the operator from the same bytes.
	Skip int
}

// Path is the position of a node in a program. Root says which declaration holds
// the node. It names the declaration, not its index, because the shrinker drops
// declarations. Steps lists, from the root, the index of the child taken at each
// level, in the order children lists them.
type Path struct {
	Root  string
	Steps []int
}

// MutateAt applies op to a copy of p at the edit that at names, reading the
// operator's other choices from src. It returns NoSite when p has no such edit:
// the path no longer exists, or the operator no longer offers that edit there.
func MutateAt(p *Program, op Operator, at Target, src *Source) (*Mutant, Status) {
	return mutate(p, op, src, &at)
}

// chosenTarget is a Target whose path has been resolved in the program being
// mutated.
type chosenTarget struct {
	Target
	node *Expr
}

// selectPick chooses one of picks, each at the node that node returns. A free
// Source chooses by its bytes and records the choice as a Target. A Source that
// replays a Target chooses the pick at that node, and reports false when the
// operator offers fewer edits there than the Target's Within.
func selectPick[T any](src *Source, picks []T, node func(T) *Expr) (T, bool) {
	var none T
	if len(picks) == 0 {
		return none, false
	}
	if src.replay == nil {
		before := src.pos
		i := src.Pick(len(picks))
		within := 0
		for _, earlier := range picks[:i] {
			if node(earlier) == node(picks[i]) {
				within++
			}
		}
		src.made = &chosenTarget{Target: Target{Within: within, Skip: src.pos - before}, node: node(picks[i])}
		return picks[i], true
	}
	src.pos = min(src.pos+src.replay.Skip, len(src.data))
	within := src.replay.Within
	for _, pick := range picks {
		if node(pick) != src.replay.node {
			continue
		}
		if within == 0 {
			return pick, true
		}
		within--
	}
	return none, false
}

// rootNodes lists every declaration root that a mutation can edit, with its name.
func rootNodes(p *Program) (names []string, roots []*Expr) {
	for _, f := range p.Funcs {
		names, roots = append(names, "func "+f.Name), append(roots, f.Body)
	}
	for _, l := range p.Lemmas {
		names, roots = append(names, "lemma "+l.Name), append(roots, l.Claim)
	}
	for _, e := range p.Entries {
		names, roots = append(names, "entry "+e.Name), append(roots, e.Body)
	}
	for i, step := range p.Main {
		if i >= len(p.Entries) {
			break
		}
		names, roots = append(names, "main "+p.Entries[i].Name), append(roots, step)
	}
	return names, roots
}

// pathOf finds node in p. It reports false for a node that p does not hold.
func pathOf(p *Program, node *Expr) (Path, bool) {
	names, roots := rootNodes(p)
	for i, root := range roots {
		if steps, found := stepsTo(root, node); found {
			return Path{Root: names[i], Steps: steps}, true
		}
	}
	return Path{}, false
}

func stepsTo(root, node *Expr) ([]int, bool) {
	if root == node {
		return nil, true
	}
	for i, child := range children(root) {
		if steps, found := stepsTo(child, node); found {
			return append([]int{i}, steps...), true
		}
	}
	return nil, false
}

// resolve finds the node a path names in p, or nil when p has no such node.
func resolve(p *Program, path Path) *Expr {
	names, roots := rootNodes(p)
	for i, name := range names {
		if name != path.Root {
			continue
		}
		node := roots[i]
		for _, step := range path.Steps {
			kids := children(node)
			if step >= len(kids) {
				return nil
			}
			node = kids[step]
		}
		return node
	}
	return nil
}
