package checker

import (
	"fmt"
	"strings"

	"quill/internal/types"
)

// localizeImportedExport rewrites producer-unifier variable names in an export
// into fresh names owned by the importing checker. Instantiate resolves variables
// by name in the importer's unifier; leaving producer aN/rN strings would capture
// whatever the importer already bound under those names. One shared
// mapping covers the value type, qualified predicates, and constructor fields.
func (c *Checker) localizeImportedExport(ex export) (types.Type, types.Qualified, *constructor) {
	roots := []types.Type{ex.typ, ex.qualified.Type}
	for _, predicate := range ex.qualified.Predicates {
		roots = append(roots, predicate.Args...)
	}
	if ex.ctor != nil {
		roots = append(roots, ex.ctor.typ)
		for _, field := range ex.ctor.fields {
			roots = append(roots, field)
		}
	}
	replacements := c.importVariableReplacements(roots...)
	if len(replacements) == 0 {
		return ex.typ, ex.qualified, ex.ctor
	}
	typ := ex.typ
	if typ != nil {
		typ = types.Substitute(typ, replacements)
	}
	qualified := ex.qualified
	if qualified.Type != nil || len(qualified.Predicates) > 0 {
		qualified = types.SubstituteQualified(qualified, replacements)
	}
	var ctor *constructor
	if ex.ctor != nil {
		localized := *ex.ctor
		localized.typ = types.Substitute(ex.ctor.typ, replacements)
		if len(ex.ctor.fields) > 0 {
			fields := make(map[string]types.Type, len(ex.ctor.fields))
			for label, field := range ex.ctor.fields {
				fields[label] = types.Substitute(field, replacements)
			}
			localized.fields = fields
		}
		ctor = &localized
	}
	return typ, qualified, ctor
}

// isDeclarationRigid reports whether a variable name is a declared type or
// alias parameter (rigid/<DeclarationID>/<param>). Those names are keyed by the
// declaration's module and name, so every reader resolves them by the same
// name; renaming them would detach a constructor or alias target from the
// parameters instantiateConstructor / expandAlias replace.
func isDeclarationRigid(name string) bool {
	return strings.HasPrefix(name, "rigid/")
}

func (c *Checker) importVariableReplacements(roots ...types.Type) map[string]types.Type {
	replacements := map[string]types.Type{}
	for _, root := range roots {
		if root == nil {
			continue
		}
		types.ContainsType(root, func(part types.Type) bool {
			switch v := part.(type) {
			case types.Var:
				if isDeclarationRigid(v.Name) {
					return false
				}
				if _, ok := replacements[v.Name]; !ok {
					c.fresh++
					replacements[v.Name] = types.Var{
						Name:  fmt.Sprintf("%s/import/t%d", c.file, c.fresh),
						Level: v.Level,
					}
				}
			case types.RowVar:
				if isDeclarationRigid(v.Name) {
					return false
				}
				if _, ok := replacements[v.Name]; !ok {
					c.fresh++
					replacements[v.Name] = types.RowVar{
						Name:  fmt.Sprintf("%s/import/r%d", c.file, c.fresh),
						Level: v.Level,
						Lacks: append([]string(nil), v.Lacks...),
					}
				}
			case types.ApplyVar:
				if isDeclarationRigid(v.Head.Name) {
					return false
				}
				if _, ok := replacements[v.Head.Name]; !ok {
					c.fresh++
					replacements[v.Head.Name] = types.Var{
						Name:  fmt.Sprintf("%s/import/t%d", c.file, c.fresh),
						Level: v.Head.Level,
					}
				}
			}
			return false
		})
	}
	return replacements
}
