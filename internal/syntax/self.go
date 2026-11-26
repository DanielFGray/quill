package syntax

// SelfName is the name a module writes its own label by, in a record key: `{ Self }`
// in a type and `ok({ Self: members })` in a layer (design.md#self).
const SelfName = "Self"

// SelfLayer is the name of a module's own default layer, as `Ns.layer` names an
// imported module's (design.md#self).
const SelfLayer = SelfName + ".layer"

// refuseSelf fails on token when it is Self, which is reserved: it names a module's
// own label and is written only as a record key or in Self.layer, so it is never a
// type, a pattern, a namespace or an imported name, and never a value alone
// (grammar.md P19s).
func (p *parser) refuseSelf(token Token) *Diagnostic {
	if token.Kind != UpperName || token.Text != SelfName {
		return nil
	}
	return p.failAt(token, "P19s Self", "Self names this module's own label and is written only as a record key, as in { Self } in a type or ok({ Self: members }) in a layer, or as Self.layer, the module's default layer")
}

// readSelfLayer reads `Self.layer` at token, a module's own default layer, and
// refuses Self in any other expression.
func (p *parser) readSelfLayer(token Token) (Expr, *Diagnostic) {
	if p.peek(1).Kind != Dot || p.peek(2).Kind != LowerName || p.peek(2).Text != "layer" {
		return nil, p.refuseSelf(token)
	}
	end := p.peek(2).Span.End
	p.pos += 3
	return &Name{ExprInfo: p.info(token.Span.Start, end), Text: SelfLayer, Kind: LowerName}, nil
}
