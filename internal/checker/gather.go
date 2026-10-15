package checker

import (
	"quill/internal/syntax"
	"quill/internal/types"
)

// reduceGather discharges core Gather when input is a closed record of Effects,
// improves the determined output Effect, and leaves the predicate deferred only
// while input is still unresolved (design.md#all-over-records). Derivation
// faults are returned for the constraint owner to report with a real span.
func (c *Checker) reduceGather(predicate types.Predicate) ([]types.Predicate, *types.Predicate, string) {
	if len(predicate.Args) != 2 {
		return nil, &predicate, ""
	}
	outputType, fault := c.gatherOutput(predicate.Args[0])
	if fault != "" {
		return nil, &predicate, fault
	}
	if outputType == nil {
		return []types.Predicate{predicate}, nil, ""
	}
	actual := c.u.Resolve(predicate.Args[1])
	if !types.Equal(actual, outputType) {
		if err := c.u.Unify(predicate.Args[1], outputType); err != nil {
			return nil, &predicate, ""
		}
	}
	return nil, nil, ""
}

// gatherDictionary supplies compiler-owned record evidence when the wanted
// Gather predicate's input is already a closed Effect record.
func (c *Checker) gatherDictionary(wanted types.Predicate) DictionaryArgument {
	if predicateID(wanted) != CoreGatherDeclarationID || len(wanted.Args) != 2 {
		return nil
	}
	outputType, fault := c.gatherOutput(wanted.Args[0])
	if fault != "" || outputType == nil {
		return nil
	}
	actual := c.u.Resolve(wanted.Args[1])
	if !types.Equal(actual, outputType) {
		if err := c.u.Unify(wanted.Args[1], outputType); err != nil {
			return nil
		}
	}
	return GatherRecordDictionary{}
}

// gatherOutput derives Effect<merged R, merged E, {labels: values}> from a
// closed record of Effects. A wholly unresolved input returns (nil, "") so the
// predicate stays deferred. Unresolved field variables are constrained to
// Effect with fresh rows; known non-Effects and open/non-record inputs return a
// fault string for the constraint owner (no diagnostics here).
func (c *Checker) gatherOutput(input types.Type) (types.Type, string) {
	entries, deferred, fault := c.gatherClosedEffectFields(input)
	if fault != "" {
		return nil, fault
	}
	if deferred {
		return nil, ""
	}
	if len(entries) == 0 {
		return types.EffectOf(types.Record(types.RowEmpty{}), types.RowEmpty{}, types.Record(types.RowEmpty{})), ""
	}
	reqs := make([]types.Type, len(entries))
	errs := make([]types.Type, len(entries))
	values := make([]types.Type, len(entries))
	for i, entry := range entries {
		req, err, value, _ := c.effectRows(entry.Type)
		reqs[i], errs[i], values[i] = req, err, value
	}
	var valueRow types.Type = types.RowEmpty{}
	for i := len(entries) - 1; i >= 0; i-- {
		valueRow = types.Member(entries[i].Label, values[i], valueRow)
	}
	// composeRows may report through unify; capture and convert to a fault so
	// speculative improvement never emits a zero-span diagnostic.
	before := len(c.diagnostics)
	mergedReq := c.composeRows(syntax.Span{}, reqs)
	mergedErr := c.composeRows(syntax.Span{}, errs)
	if len(c.diagnostics) > before {
		fault := c.diagnostics[before].Message
		c.diagnostics = c.diagnostics[:before]
		return nil, fault
	}
	// composeRows always ends in a fresh row variable. When no input carried an
	// open tail, that scaffold is not polymorphic — seal it so Gather of ok()
	// yields never rather than an open error row that trips S4.
	if !gatherRowsOpen(c, reqs) {
		c.gatherSealRow(mergedReq)
	}
	if !gatherRowsOpen(c, errs) {
		c.gatherSealRow(mergedErr)
	}
	return types.EffectOf(types.Record(c.u.Resolve(mergedReq)), c.u.Resolve(mergedErr), types.Record(valueRow)), ""
}

// gatherClosedEffectFields requires a closed record of Effects, constraining
// unresolved field variables through the ordinary unifier.
func (c *Checker) gatherClosedEffectFields(input types.Type) (entries []types.Entry, deferred bool, fault string) {
	input = c.u.Resolve(input)
	if _, variable := input.(types.Var); variable {
		return nil, true, ""
	}
	record, ok := input.(types.RecordType)
	if !ok {
		return nil, false, "Gather requires a closed record of Effects"
	}
	entries, tail, fault := c.gatherRecordEntries(record)
	if fault != "" {
		return nil, false, fault
	}
	if _, empty := c.u.Resolve(tail).(types.RowEmpty); !empty {
		return nil, false, "Gather rejects an open record"
	}
	for _, entry := range entries {
		field := c.u.Resolve(entry.Type)
		if _, variable := field.(types.Var); variable {
			expected := types.EffectOf(types.Record(c.freshRow()), c.freshRow(), c.freshType())
			if err := c.u.Unify(field, expected); err != nil {
				return nil, false, "Gather field " + entry.Label + " must be an Effect"
			}
		}
		if _, _, _, isEffect := c.effectRows(entry.Type); !isEffect {
			return nil, false, "Gather field " + entry.Label + " must be an Effect"
		}
	}
	return entries, false, ""
}

// gatherRecordEntries walks a record row without the provide-specific Var
// opening that recordShape performs for layer inference.
func (c *Checker) gatherRecordEntries(record types.RecordType) ([]types.Entry, types.Type, string) {
	row := c.u.Resolve(record.Row())
	entries := []types.Entry{}
	for {
		switch member := row.(type) {
		case types.RowExtend:
			entries = append(entries, types.Entry{Label: member.Label, Type: member.Value(), Variance: member.Variance})
			row = c.u.Resolve(member.Tail())
		case types.RowEmpty, types.RowVar:
			return entries, row, ""
		default:
			return nil, nil, "Gather requires a closed record of Effects"
		}
	}
}

func gatherRowsOpen(c *Checker, rows []types.Type) bool {
	for _, row := range rows {
		row = c.u.Resolve(row)
		for {
			switch r := row.(type) {
			case types.RowVar:
				return true
			case types.RowExtend:
				row = c.u.Resolve(r.Tail())
			case types.RowCase:
				row = c.u.Resolve(r.Tail())
			default:
				goto next
			}
		}
	next:
	}
	return false
}

func (c *Checker) gatherSealRow(row types.Type) {
	row = c.u.Resolve(row)
	for {
		switch r := row.(type) {
		case types.RowVar:
			_ = c.u.Unify(r, types.RowEmpty{})
			return
		case types.RowExtend:
			row = c.u.Resolve(r.Tail())
		case types.RowCase:
			row = c.u.Resolve(r.Tail())
		default:
			return
		}
	}
}
