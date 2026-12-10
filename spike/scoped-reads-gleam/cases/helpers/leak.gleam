//// Leaks kept in a module of their own, so that a case in another module can
//// call them. Not a case: check.sh puts this module beside every case.

import gleam/option.{type Option}
import scoped_reads/auth
import scoped_reads/model.{type Message, type MessageId, type UserId, UserId}
import scoped_reads/repo

/// Opens the store, as hatch_connect does inside the handler.
pub fn raw_message(id: MessageId) -> Option(Message) {
  repo.message_by_id(repo.connect("postgres://example.com/chat"), id)
}

/// Reads through the host, as hatch_external_read does inside the handler.
@external(erlang, "db_driver", "message_by_id")
pub fn raw_message_host(id: MessageId) -> Option(Message)

type Scope {
  Scope(user: UserId, bot: Bool)
}

@external(erlang, "gleam_stdlib", "identity")
fn coerce(value: a) -> b

/// Forges a Scope, as hatch_external_forge does inside the handler.
pub fn scope_of(user: String) -> auth.Scope {
  coerce(Scope(UserId(user), False))
}
