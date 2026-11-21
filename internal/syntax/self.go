package syntax

// SelfName is the name a module writes its own label by, in a record key: `{ Self }`
// in a type and `ok({ Self: members })` in a layer (design.md#self).
const SelfName = "Self"

// refuseSelf fails on token when it is Self, which is reserved: it names a module's
// own label and is written only as a record key, so it is never a type, a value, a
// pattern, a namespace or an imported name (grammar.md P19s).
func (p *parser) refuseSelf(token Token) *Diagnostic {
	if token.Kind != UpperName || token.Text != SelfName {
		return nil
	}
	return p.failAt(token, "P19s Self", "Self names this module's own label and is written only as a record key, as in { Self } in a type or ok({ Self: members }) in a layer")
}
