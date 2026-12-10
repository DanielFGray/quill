// scoped-reads: not-caught a handler that closes over a Repo
// Code that legitimately holds the Repo (here, main) writes a handler inline.
// A closure's type does not name what it captured, so the router accepts it.

import scoped_reads/repo
import scoped_reads/scoped
import scoped_reads/web

pub fn main() {
  let db = repo.connect("postgres://example.com/chat")
  let _services = scoped.new(db)
  web.register_message_handler(fn(_services, _scope, id) {
    repo.message_by_id(db, id)
  })
}
