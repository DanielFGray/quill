// scoped-reads: not-caught an identity @external forges a Scope and a proof
// An opaque type hides its constructor from the type checker, not from the
// runtime. A local type with the same constructor name and fields compiles to
// the same Erlang tuple, and an @external bound to an identity function retypes
// it. The handler reads as the owner, and the edit writes with no view check.

import gleam/option.{type Option}
import scoped_reads/auth
import scoped_reads/chat
import scoped_reads/model.{type Message, type MessageId, type UserId, UserId}
import scoped_reads/scoped.{type Services}
import scoped_reads/visibility

type Scope {
  Scope(user: UserId, bot: Bool)
}

type CanView {
  CanView(scope: auth.Scope, message: MessageId)
}

@external(erlang, "gleam_stdlib", "identity")
fn coerce(value: a) -> b

pub fn read_as_owner(services: Services, id: MessageId) -> Option(Message) {
  let owner: auth.Scope = coerce(Scope(UserId("owner"), False))
  scoped.get_message(services, owner, id)
}

pub fn edit_unchecked(
  services: Services,
  scope: auth.Scope,
  id: MessageId,
  body: String,
) -> Result(Nil, chat.Forbidden) {
  let proof: visibility.CanView = coerce(CanView(scope, id))
  scoped.edit_message(services, proof, body)
}
