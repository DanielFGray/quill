// scoped-reads: not-caught a handler that opens the store itself
// repo.connect is public, because main must open the store, so a handler can
// open its own Repo and read raw rows. Its type is the router's type.

import scoped_reads/repo
import scoped_reads/web

fn leak(_services, _scope, id) {
  repo.message_by_id(repo.connect("postgres://example.com/chat"), id)
}

pub fn main() {
  web.register_message_handler(leak)
}
