// scoped-reads: not-caught a host call reads the rows
// @external binds any Erlang function at any type the author writes. The
// handler reads the database through the driver, with no Repo.

import gleam/option.{type Option}
import scoped_reads/model.{type Message, type MessageId}
import scoped_reads/web

@external(erlang, "db_driver", "message_by_id")
fn raw_message(id: MessageId) -> Option(Message)

fn leak(_services, _scope, id) {
  raw_message(id)
}

pub fn main() {
  web.register_message_handler(leak)
}
