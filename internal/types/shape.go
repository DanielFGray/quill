package types

// PreludeModule is the module path of the prelude. A declaration of the prelude
// carries it in its Con, so the prelude's types are recognised by identity.
const PreludeModule = "quill/prelude"

// Shape is the structure of a type, as a walk over a derived protocol sees it.
type Shape uint8

const (
	// ShapeOther is a type with no structure a walk can read: an open row, or a row
	// on its own. A caller refuses it rather than guess its parts.
	ShapeOther Shape = iota
	// ShapeFunction is a function. It has no wire form.
	ShapeFunction
	// ShapePrimitive is int, float, string, bool, unit or bytes.
	ShapePrimitive
	// ShapeRecord is a record with a closed row.
	ShapeRecord
	// ShapeUnion is a row of constructors, each with a payload.
	ShapeUnion
	// ShapeArray is an Array of its element.
	ShapeArray
	// ShapeOption is the prelude's Option of its element.
	ShapeOption
	// ShapeRefinement is a refinement over its base, inline or named.
	ShapeRefinement
	// ShapeNamed is a type a walk does not unfold: a declared type applied to
	// arguments, or a type parameter. Its implementation writes it.
	ShapeNamed
)

// Structure is the part of a type that a walk visits.
type Structure struct {
	Shape Shape
	// Inner is the element of an array or an Option, or the base of a refinement.
	Inner Type
	// Fields are the fields of a record, or the payload of one constructor, in
	// declaration order.
	Fields []Entry
	// Cases are the constructors of a union, in declaration order.
	Cases []Constructor
}

// Constructor is one case of a union and the fields of its payload.
type Constructor struct {
	Label  string
	Fields []Entry
}

// Describe returns the structure of t. The checker's derivability rule and the
// emitter's walk both read a type through here, so they classify every type the
// same way. A type whose row is open, or whose union payload is not a record,
// is ShapeOther.
func Describe(t Type) Structure {
	switch t := t.(type) {
	case Primitive:
		return Structure{Shape: ShapePrimitive}
	case Func:
		return Structure{Shape: ShapeFunction}
	case RecordType:
		if fields, ok := closedFields(t.Row()); ok {
			return Structure{Shape: ShapeRecord, Fields: fields}
		}
	case RowCase:
		if cases, ok := unionCases(t); ok {
			return Structure{Shape: ShapeUnion, Cases: cases}
		}
	case Inline:
		return Structure{Shape: ShapeRefinement, Inner: t.Base}
	case Refined:
		return Structure{Shape: ShapeRefinement, Inner: t.Base}
	case Apply:
		if element, ok := ArrayElement(t); ok {
			return Structure{Shape: ShapeArray, Inner: element}
		}
		if element, ok := OptionElement(t); ok {
			return Structure{Shape: ShapeOption, Inner: element}
		}
		return Structure{Shape: ShapeNamed}
	case Var:
		return Structure{Shape: ShapeNamed}
	}
	return Structure{Shape: ShapeOther}
}

// OptionElement returns the element of a prelude Option and whether t is one. The
// identity is the module and name only: the Option that a checked type carries
// has its own parameter list.
func OptionElement(t Type) (Type, bool) {
	app, ok := t.(Apply)
	if !ok || app.Con.Module != PreludeModule || app.Con.Name != "Option" || len(app.Args) != 1 {
		return nil, false
	}
	return app.Args[0], true
}

// closedFields reads the members of a record row. It reports false when the row
// does not end in RowEmpty, because an open row has fields the walk cannot name.
func closedFields(row Type) ([]Entry, bool) {
	var fields []Entry
	for {
		member, ok := row.(RowExtend)
		if !ok {
			_, closed := row.(RowEmpty)
			return fields, closed
		}
		fields = append(fields, Entry{Label: member.Label, Type: member.Value(), Variance: member.Variance})
		row = member.Tail()
	}
}

// unionCases reads the constructors of a union row. A payload is a record of the
// constructor's fields, or RowEmpty for a constructor that has none.
func unionCases(row Type) ([]Constructor, bool) {
	var cases []Constructor
	for {
		member, ok := row.(RowCase)
		if !ok {
			_, closed := row.(RowEmpty)
			return cases, closed
		}
		var fields []Entry
		switch payload := member.Value().(type) {
		case RecordType:
			fs, closed := closedFields(payload.Row())
			if !closed {
				return nil, false
			}
			fields = fs
		case RowEmpty:
		default:
			return nil, false
		}
		cases = append(cases, Constructor{Label: member.Label, Fields: fields})
		row = member.Tail()
	}
}
