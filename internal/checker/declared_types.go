package checker

import (
	"slices"

	"quill/internal/syntax"
	"quill/internal/types"
)

type constructor struct {
	typ     types.Type
	fields  map[string]types.Type
	order   []string // field names in declaration order
	parent  DeclarationID
	ordinal int                  // position among the parent's constructors, in declaration order
	opaque  bool                 // the parent type is `opaque type`: only parent.Module uses this constructor
	repr    types.Representation // decided once for the whole declaring type, so an import of one constructor still knows it
}

// typeRepresentation answers the representation of a declared type.
func typeRepresentation(d *syntax.TypeDecl) types.Representation {
	if len(d.Constructors) == 1 {
		return types.PlainObject
	}
	for _, ctor := range d.Constructors {
		if len(ctor.Fields) > 0 {
			return types.TaggedObject
		}
	}
	return types.StringLiteral
}

func fieldOrder(fields []syntax.TypeField) []string {
	order := make([]string, len(fields))
	for i, f := range fields {
		order[i] = f.Name
	}
	return order
}

func (c *Checker) validateType(t types.Type, span syntax.Span) {
	c.validateTypeIn(t, span, nil)
}

// validateTypeIn validates a declared type with the values in scope given, the value
// parameters of an alias when t is its target.
func (c *Checker) validateTypeIn(t types.Type, span syntax.Span, scope map[string]types.Type) {
	t = c.valueSlotRows(c.expandChecked(t, span, scope))
	if err := c.u.DefaultKinds(t); err != nil {
		c.reportUnify(span, "type", "S11: "+err.Error(), t, nil, err)
		return
	}
	c.validateTypeStructure(t, span)
}

func (c *Checker) validateTypeStructure(t types.Type, span syntax.Span) {
	c.validateTypeStructureWithArity(t, span, false)
}

func (c *Checker) validateImplementationType(t types.Type, span syntax.Span) {
	if err := c.u.DefaultKinds(t); err != nil {
		c.reportUnify(span, "type", "S11: "+err.Error(), t, nil, err)
		return
	}
	c.validateTypeStructureWithArity(t, span, true)
}

// builtinTypeNames are the type names the checker knows without a declaration.
var builtinTypeNames = []string{"int", "string", "bool", "float", "unit", "bytes", "never"}

func (c *Checker) validateTypeStructureWithArity(t types.Type, span syntax.Span, allowPartial bool) {
	switch x := t.(type) {
	case types.Apply:
		name := x.Con.Name
		id := constructorID(x.Con)
		params, known := x.Con.Params, x.Con.Module != ""
		if declared, found := c.typeParams[id]; found {
			params = declared
		}
		if id == constructorID(types.Effect) {
			params, known = types.Effect.Params, true
			if len(x.Args) > 0 {
				switch c.u.Head(x.Args[0]).(type) {
				case types.RecordType, types.Var:
				default:
					c.report(span, name, "S11: Effect requirements must be a record type", x.Args[0], nil)
				}
			}
		}
		if c.adtNames[id] {
			known = true
		}
		if slices.Contains(builtinTypeNames, name) {
			known = true
		}
		if x.Con.Module == types.ServiceLabelModule {
			c.report(span, name, c.notServiceMessage(name), nil, nil)
		} else if !known {
			c.report(span, name, c.unboundMessage(name, "S11: type "+name+" is undeclared", c.typeNamesInScope()), nil, nil)
		} else {
			if (!allowPartial && len(x.Args) != len(params)) || (allowPartial && len(x.Args) > len(params)) {
				c.report(span, name, "S11: type application has wrong arity", nil, nil)
			}
		}
		for _, arg := range x.Args {
			c.validateTypeStructureWithArity(arg, span, allowPartial)
		}
	case types.ApplyVar:
		for _, arg := range x.Args {
			c.validateTypeStructureWithArity(arg, span, allowPartial)
		}
	case types.Func:
		for _, part := range x.Parameters() {
			c.validateTypeStructureWithArity(part, span, allowPartial)
		}
		c.validateTypeStructureWithArity(x.Result(), span, allowPartial)
		if precondition := x.Precondition(); precondition != nil {
			c.validateIntPredicate(precondition.Predicate, span)
		}
	case types.Slotted:
		if _, _, nominal := types.NamedOuter(x); nominal {
			// A use of a named refined type validates its base here; the predicate
			// is checked once at the declaration, not again at every use.
			c.validateTypeStructureWithArity(x.Rest(), span, allowPartial)
			break
		}
		inline, inlineBase, _ := types.WhereOuter(x)
		c.validateTypeStructureWithArity(inlineBase, span, allowPartial)
		c.validatePredicateFieldAccess(inlineBase, inline.Binder, inline.Predicate, span)
	case types.RecordType, types.UnionType:
		for _, row := range typeChildren(x) {
			c.validateTypeStructureWithArity(row, span, allowPartial)
		}
	case types.RowExtend:
		entries, _ := flattenRecordType(x)
		seen := map[string]bool{}
		for _, entry := range entries {
			if seen[entry.Label] {
				c.report(span, entry.Label, "S12: duplicate row label", nil, nil)
			}
			seen[entry.Label] = true
			if message, unknown := c.unknownModuleLabel(entry); unknown {
				c.report(span, entry.Label, message, nil, nil)
				continue
			}
			c.validateTypeStructureWithArity(entry.Type, span, allowPartial)
		}
	case types.RowCase:
		seen := map[string]bool{}
		for row := types.Type(x); ; {
			member, ok := row.(types.RowCase)
			if !ok {
				break
			}
			if seen[member.Label] {
				c.report(span, member.Label, "S12: duplicate union label", nil, nil)
			}
			seen[member.Label] = true
			c.validateTypeStructureWithArity(member.Value(), span, allowPartial)
			row = member.Tail()
		}
	}
}

func flattenRecordType(row types.RowExtend) ([]types.Entry, types.Type) {
	entries := []types.Entry{}
	var rest types.Type = row
	for {
		member, ok := rest.(types.RowExtend)
		if !ok {
			return entries, rest
		}
		entries = append(entries, types.Entry{Label: member.Label, Type: member.Value()})
		rest = member.Tail()
	}
}

// checkPredicate checks one named refined type's predicate with the binder
// bound to the base type. The predicate is the parser's expression, held in
// the AST and checked once here; it must have type bool, which also rules out
// an Effect atom in this slice. It returns the checked predicate expression,
// whose binder is a free name; the emitter's check function keeps it.
func (c *Checker) checkPredicate(base types.Type, binder string, predicate syntax.Expr, span syntax.Span) Expr {
	locals := map[string]localBinding{}
	c.bindLocal(locals, binder, base)
	checked := c.infer(predicate, locals, nil)
	if !types.Equal(c.u.Resolve(checked.Info().Type), types.Bool) {
		c.report(span, binder, "refinement predicate must be bool, got "+c.print(c.u.Resolve(checked.Info().Type)), nil, nil)
	}
	return checked
}

// checkRefinedDecl checks a named refined type's predicate and keeps the checked
// form so the emitter can write the type's check function.
func (c *Checker) checkRefinedDecl(d *syntax.RefinedDecl) {
	info := c.objectOf(d.Name).refinement
	info.checked = c.checkPredicate(info.base, info.binder, info.predicate, d.Span)
}

func (c *Checker) instantiateConstructor(con constructor) (types.Type, map[string]types.Type) {
	replacements := map[string]types.Type{}
	for _, p := range c.typeParams[con.parent] {
		if p.Row {
			replacements[rigidParamName(con.parent, p.Name)] = c.freshRow()
			continue
		}
		replacements[rigidParamName(con.parent, p.Name)] = c.freshType()
	}
	// One substituter for the type and its fields: the fields are the entries of
	// the type's record, so each is copied once.
	substitute := c.u.Substituter(replacements)
	typ := substitute(con.typ)
	fields := make(map[string]types.Type, len(con.fields))
	for name, field := range con.fields {
		fields[name] = substitute(field)
	}
	return typ, fields
}
func (c *Checker) rigid(t types.Type, owner DeclarationID, params []types.Param) types.Type {
	if v, ok := t.(types.Var); ok {
		for _, p := range params {
			if p.Name != "" && containsVarText(v.Name, "/"+p.Name) {
				return c.u.Skolem(rigidParamName(owner, p.Name), false, nil)
			}
		}
	}
	if v, ok := t.(types.RowVar); ok {
		for _, p := range params {
			if p.Name != "" && containsVarText(v.Name, "/"+p.Name) {
				// A row parameter carries its lacks-set through quantification:
				// the labels it must not hold are a fact about the declaration, not
				// about one use, so the rigid variable keeps them.
				return c.u.Skolem(rigidParamName(owner, p.Name), true, v.Lacks)
			}
		}
	}
	return c.rebuild(t, func(child types.Type) types.Type { return c.rigid(child, owner, params) })
}
func containsVarText(name, p string) bool { return len(name) >= len(p) && name[len(name)-len(p):] == p }

// inferParamKinds sets each declared type parameter's Row flag from its kind,
// which the declaration's body or its uses determine (design.md#protocols: a type
// parameter may be a row). A Quill `type` states a parameter's kind by how its
// constructors use it; a foreign type has no body, so its parameters' kinds come
// from the applications of its name in the file.
func (c *Checker) inferParamKinds(declarations []syntax.Decl) {
	var declared []*syntax.TypeDecl
	for _, d := range declarations {
		if td, ok := d.(*syntax.TypeDecl); ok {
			declared = append(declared, td)
		}
	}
	for changed := true; changed; {
		changed = false
		for _, td := range declared {
			params := c.typeParams[c.scope.id(td.Name)]
			rows := c.adtRowParams(td, params)
			for i := range params {
				if rows[params[i].Name] && !params[i].Row {
					params[i].Row = true
					changed = true
				}
			}
			c.typeParams[c.scope.id(td.Name)] = params
		}
	}
	foreignTypes := map[DeclarationID]bool{}
	for id, binding := range objectsWith(c, foreignOf) {
		if binding.Kind == syntax.ForeignType {
			foreignTypes[id] = true
		}
	}
	if len(foreignTypes) == 0 {
		return
	}
	for _, d := range declarations {
		for _, t := range declarationTypes(d) {
			walkApplies(types.NormalizeRowVariables(t), func(app types.Apply) {
				id := constructorID(c.resolveConstructor(app.Con))
				if !foreignTypes[id] {
					return
				}
				params := c.typeParams[id]
				for i, arg := range app.Args {
					if i >= len(params) {
						break
					}
					if types.IsRow(arg) {
						params[i].Row = true
					}
				}
				c.typeParams[id] = params
			})
		}
	}
}

// adtRowParams names the parameters a Quill type's constructors use as rows: an
// Effect error slot or a record tail reads a bare name as a RowVar, so a RowVar
// bearing a parameter's name marks that parameter a row.
func (c *Checker) adtRowParams(d *syntax.TypeDecl, params []types.Param) map[string]bool {
	rows := map[string]bool{}
	for _, ctor := range d.Constructors {
		for _, field := range ctor.Fields {
			c.markRowParams(field.Type, params, rows)
		}
	}
	return rows
}

func (c *Checker) markRowParams(t types.Type, params []types.Param, rows map[string]bool) {
	if v, ok := t.(types.RowVar); ok {
		for _, p := range params {
			if p.Name != "" && containsVarText(v.Name, "/"+p.Name) {
				rows[p.Name] = true
			}
		}
		return
	}
	if app, ok := t.(types.Apply); ok {
		declared := c.typeParams[constructorID(c.resolveConstructor(app.Con))]
		for i, arg := range app.Args {
			if i < len(declared) && declared[i].Row {
				for _, param := range params {
					if isParameter(arg, param.Name) {
						rows[param.Name] = true
					}
				}
			}
		}
	}
	for _, child := range typeChildren(t) {
		c.markRowParams(child, params, rows)
	}
}

// walkApplies visits every Apply in t, including inside function and row types.
func walkApplies(t types.Type, visit func(types.Apply)) {
	for _, child := range typeChildren(t) {
		walkApplies(child, visit)
	}
	if x, ok := t.(types.Apply); ok {
		visit(x)
	}
}

// declarationTypes lists the types one declaration writes, for the foreign-type
// kind inference pass to scan.
func declarationTypes(d syntax.Decl) []types.Type {
	switch d := d.(type) {
	case *syntax.ValueDecl:
		if d.Type != nil {
			return []types.Type{d.Type}
		}
	case *syntax.RecDecl:
		if d.Type != nil {
			return []types.Type{d.Type}
		}
	case *syntax.MainDecl:
		return []types.Type{d.Type}
	case *syntax.TypeSig:
		return []types.Type{d.Type}
	case *syntax.ServiceDecl:
		return []types.Type{d.Type}
	case *syntax.AliasDecl:
		return []types.Type{d.Target}
	case *syntax.RefinedDecl:
		return []types.Type{d.Base}
	case *syntax.TypeDecl:
		var out []types.Type
		for _, ctor := range d.Constructors {
			for _, field := range ctor.Fields {
				out = append(out, field.Type)
			}
		}
		return out
	case *syntax.ForeignDecl:
		var out []types.Type
		for _, member := range d.Members {
			if member.Type != nil {
				out = append(out, member.Type)
			}
		}
		return out
	}
	return nil
}

// rigidVariable is the skolem a declared variable of service label stands for.
func (c *Checker) rigidVariable(label string, v types.Type) types.Type {
	switch v := v.(type) {
	case types.Var:
		return c.u.Skolem("service/"+label+"/"+v.Name, false, nil)
	case types.RowVar:
		return c.u.Skolem("service/"+label+"/"+v.Name, true, v.Lacks)
	}
	return v
}

func variableOf(t types.Type) (string, bool) {
	switch v := t.(type) {
	case types.Var:
		return v.Name, true
	case types.RowVar:
		return v.Name, true
	}
	return "", false
}

func hasVariables(t types.Type) bool {
	if _, ok := variableOf(t); ok {
		return true
	}
	for _, child := range typeChildren(t) {
		if hasVariables(child) {
			return true
		}
	}
	return false
}
