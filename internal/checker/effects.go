package checker

import (
	"slices"
	"strings"

	"quill/internal/syntax"
	"quill/internal/types"
)

// headName is the label a row case takes for its resolved type: its case label
// (types.CaseLabel), or a type variable's declared name (a signature's `f` in
// `(e | f)`). A type with neither, such as a record, a function or an inference
// variable with no written name, has the empty label, which no case label equals;
// err gives such a value a union (design.md#value-unions), not a label.
func headName(t types.Type) string {
	if label, ok := types.CaseLabel(t); ok {
		return label
	}
	if v, ok := t.(types.Var); ok {
		if separator := strings.LastIndexByte(v.Name, '/'); separator >= 0 {
			return v.Name[separator+1:]
		}
		return v.Name
	}
	return ""
}

// caseLabel names a row case for matching from its current value type. A variable
// case keeps its binding name while unresolved, then takes the type's name if
// unification resolves it to a constructor (design.md#one-row-variable-per-union).
func caseLabel(row types.RowCase) string {
	return headName(row.Value())
}

func findCase(row types.Type, label string) (types.Type, bool) {
	for {
		switch x := row.(type) {
		case types.RowCase:
			if caseLabel(x) == label {
				return x.Value(), true
			}
			row = x.Tail()
		case types.RowVar:
			return nil, false
		default:
			return nil, false
		}
	}
}

func (c *Checker) makeUnion(names []string, cases []types.Type, tail types.Type) types.Type {
	row := tail
	for i := len(cases) - 1; i >= 0; i-- {
		row = types.Case(headName(cases[i]), cases[i], row)
	}
	for i := len(names) - 1; i >= 0; i-- {
		name := names[i]
		// A row label is the declared name (design.md#namespace-imports).
		row = types.Case(c.declaredName(name), types.Apply{Con: c.namedConstructor(name)}, row)
	}
	return row
}

func rowWithTail(entries []types.Entry, tail types.Type) types.Type {
	for i := len(entries) - 1; i >= 0; i-- {
		entry := entries[i]
		member := types.Member(entry.Label, entry.Type, tail)
		member.Variance = entry.Variance
		tail = member
	}
	return tail
}
func fieldType(fields map[string]types.Type, name string) types.Type { return fields[name] }

// effectRows splits an Effect into its R as a row, its E and its A. A variable R is
// made an open record first.
func (c *Checker) effectRows(t types.Type) (r, e, a types.Type, ok bool) {
	return c.splitRows(types.EffectParts, t)
}

// layerRows is effectRows for a Layer: its R as a row, its E and its members.
func (c *Checker) layerRows(t types.Type) (r, e, a types.Type, ok bool) {
	return c.splitRows(types.LayerParts, t)
}

func (c *Checker) splitRows(parts func(types.Type) (types.Type, types.Type, types.Type, bool), t types.Type) (r, e, a types.Type, ok bool) {
	requirements, e, a, ok := parts(c.u.Resolve(t))
	if !ok {
		return nil, nil, nil, false
	}
	if _, variable := requirements.(types.Var); variable {
		record := types.Record(c.freshRow())
		if err := c.u.Unify(requirements, record); err != nil {
			return nil, nil, nil, false
		}
		requirements = c.u.Resolve(record)
	}
	record, ok := requirements.(types.RecordType)
	if !ok {
		return nil, nil, nil, false
	}
	return record.Row(), e, a, true
}

func (c *Checker) composeRows(span syntax.Span, rows []types.Type) types.Type {
	// Compose the rows into one fresh row without growing a rigid row variable in
	// place (design.md#e-scoped-labels): the members are read and prepended, and the
	// variables standing behind them are unified afterwards, so a row that names a
	// signature variable is referenced, not extended. Growing it in place would
	// make a declared result such as `(e | f)` re-wrap the already-extended `e`.
	var members []types.Entry
	var tails []types.RowVar
	union := false
	for _, row := range rows {
		// Synthetic closed rows (layer dependencies and handler residuals) need
		// the same extension that ordinary effect instances receive.
		row = c.u.OpenEffectRow(c.u.Resolve(row))
		var walk func(types.Type)
		walk = func(r types.Type) {
			switch x := r.(type) {
			case types.RowEmpty:
			case types.RowVar:
				tails = append(tails, x)
			case types.RowExtend:
				members = append(members, types.Entry{Label: x.Label, Type: x.Value(), Variance: x.Variance})
				walk(x.Tail())
			case types.RowCase:
				union = true
				members = append(members, types.Entry{Label: x.Label, Type: x.Value(), Variance: x.Variance})
				walk(x.Tail())
			}
		}
		walk(row)
	}
	if len(members) > 1 {
		// Both row kinds merge members sharing a label: their types unify and
		// one member stands for the label. For R this is the set rule
		// (design.md#r-lacks-set). For E this is row unification (Leijen 2005,
		// "Extensible records with scoped labels"; design.md#e-scoped-labels):
		// composing do-block rows unifies the open rows, so sequencing two
		// steps that raise the same tag leaves one member, and one handler
		// arm handles every raise site. A label repeats only when a row is
		// explicitly extended with a label it already holds.
		slices.SortStableFunc(members, func(a, b types.Entry) int { return strings.Compare(a.Label, b.Label) })
		merged := members[:0]
		for _, member := range members {
			if len(merged) > 0 && merged[len(merged)-1].Label == member.Label {
				if merged[len(merged)-1].Variance != member.Variance {
					c.report(span, "effect composition", "row label "+member.Label+" has different variance declarations", nil, nil)
				}
				c.unify(span, "effect composition", merged[len(merged)-1].Type, member.Type)
				continue
			}
			merged = append(merged, member)
		}
		members = merged
	}
	tail := c.freshRow()
	if !union {
		// A record row's tail lacks every label already present, so no label repeats
		// (design.md#r-lacks-set).
		var lacks []string
		for _, t := range tails {
			lacks = append(lacks, t.Lacks...)
		}
		for _, m := range members {
			lacks = append(lacks, m.Label)
		}
		slices.Sort(lacks)
		lacks = slices.Compact(lacks)
		tail.Lacks = lacks
	}
	result := types.Type(tail)
	for i := len(members) - 1; i >= 0; i-- {
		member := members[i]
		if union {
			cell := types.Case(member.Label, member.Type, result)
			cell.Variance = member.Variance
			result = cell
		} else {
			cell := types.Member(member.Label, member.Type, result)
			cell.Variance = member.Variance
			result = cell
		}
	}
	for _, t := range tails {
		c.unify(span, "effect composition", tail, t)
	}
	return result
}

func filterRow(row types.Type, handled map[string]bool) types.Type {
	entries := []types.Entry{}
	removed := map[string]bool{}
	var tail types.Type = types.RowEmpty{}
	for {
		switch x := row.(type) {
		case types.RowCase:
			label := caseLabel(x)
			if handled[label] && !removed[label] {
				removed[label] = true
			} else {
				entries = append(entries, types.Entry{Label: label, Type: x.Value()})
			}
			row = x.Tail()
		case types.RowVar:
			tail = x
			row = types.RowEmpty{}
		case types.RowEmpty:
			row = nil
		default:
			row = nil
		}
		if row == nil {
			break
		}
	}
	for i := len(entries) - 1; i >= 0; i-- {
		tail = types.Case(entries[i].Label, entries[i].Type, tail)
	}
	return tail
}

func (c *Checker) closeEffects(span syntax.Span, name string, t types.Type) {
	if err := c.u.CloseEffectRows(t); err != nil {
		c.reportUnify(span, name, err.Error(), t, nil, err)
	}
}

func (c *Checker) simplifyEffects(span syntax.Span, name string, t types.Type, constraints []types.Predicate) {
	if err := c.u.SimplifyEffectRows(t, constraints); err != nil {
		c.reportUnify(span, name, err.Error(), t, nil, err)
	}
}

// carryHost keeps the Host mark of any branch on the type that joins the branches:
// unification ignores the mark, so the join has the type of whichever branch came
// first (design.md#foreign-host-type).
func (c *Checker) carryHost(joined types.Type, branches ...Expr) types.Type {
	for _, branch := range branches {
		if t := c.u.Resolve(branch.Info().Type); types.ContainsHost(t) {
			joined = types.CarryHost(c.u.Resolve(joined), t)
		}
	}
	return joined
}
