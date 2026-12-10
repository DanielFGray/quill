// scoped-reads: rejects Expected 3 arguments, got 2
// scoped-reads-errors: 1
// A handler given only the client's id has no Scope to pass. It cannot build
// one either: Scope is opaque and only the auth module builds it.

import scoped_reads/scoped

pub fn open_message(services, id) {
  scoped.get_message(services, id)
}
