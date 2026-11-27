package syntax

// SelfName is the name a module writes itself by, as a namespace names an imported
// module: its label in R and in a record key, `Effect<Self, e, a>` and `{ Self }`, and
// its members elsewhere in a type, `Layer<never, never, Self>` (design.md#self).
const SelfName = "Self"

// SelfLayer is the name of a module's own default layer, as `Ns.layer` names an
// imported module's (design.md#self).
const SelfLayer = SelfName + ".layer"

// refuseSelf fails on token when it is Self, which is reserved: it names the module
// itself and is written only in a type, as a provide key or as Self.layer, so it is
// never a pattern, a namespace, an imported name or a declared name, and never a value
// alone (grammar.md P19s).
func (p *parser) refuseSelf(token Token) *Diagnostic {
	if token.Kind != UpperName || token.Text != SelfName {
		return nil
	}
	return p.failAt(token, "P19s Self", "Self names this module and is written only in a type, as in Layer<never, never, Self>, as a provide key, or as Self.layer, the module's default layer")
}

// selfType reports whether token, just read in a type, is Self with no type arguments.
// A namespace in a type is the checker's to read, because a type of the same name wins
// (design.md#namespace-shares-type-name).
func (p *parser) selfType(token Token) bool {
	return token.Kind == UpperName && token.Text == SelfName && p.token().Kind != Less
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
