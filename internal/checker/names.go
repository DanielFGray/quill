package checker

import (
	"quill/internal/syntax"
)

func (c *Checker) declare(name string, span syntax.Span, module string) {
	if existing, ok := c.identities[name]; ok && !c.shadowableCore[existing] {
		c.report(span, name, "S7: duplicate declaration", nil, nil)
	}
	id := DeclarationID{Module: module, Name: name}
	c.identities[name] = id
}

func (c *Checker) declarationOrigin(declaration syntax.Decl) string {
	if c.isCoreDecl(declaration) {
		return coreModule
	}
	return c.file
}
