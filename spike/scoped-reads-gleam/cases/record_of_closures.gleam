// scoped-reads: rejects Unknown type for record access
// scoped-reads-errors: 1
// Why scoped.gleam offers module functions and not a record of closures: a
// handler with no annotation cannot read a field of its parameter, because
// Gleam infers a record's type from its constructor or an annotation, not
// from a field name. Every handler would need `services: Services`.

import gleam/option.{type Option}
import scoped_reads/auth.{type Scope}
import scoped_reads/model.{type Message, type MessageId}

pub type Services {
  Services(get_message: fn(Scope, MessageId) -> Option(Message))
}

pub fn open_message(services, scope, id) {
  services.get_message(scope, id)
}
