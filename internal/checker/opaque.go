package checker

import (
	"path"
	"strings"

	"quill/internal/syntax"
)

// refuseOpaque reports a use of a constructor of an opaque type declared in
// another module, and says whether it did. Construction, field access and a
// pattern all go through it, so the three refusals share one diagnostic
// (design.md#opaque-types).
func (c *Checker) refuseOpaque(span syntax.Span, con constructor) bool {
	if !c.foreignOpaque(con) {
		return false
	}
	owner := strings.TrimSuffix(path.Base(con.parent.Module), ".quill")
	c.report(span, con.parent.Name, con.parent.Name+" is opaque: only "+owner+" builds or reads it", nil, nil)
	return true
}

// foreignOpaque says the constructor belongs to an opaque type that another
// module declared. The declaring module uses it as it uses any constructor.
func (c *Checker) foreignOpaque(con constructor) bool {
	return con.opaque && con.parent.Module != c.file
}
