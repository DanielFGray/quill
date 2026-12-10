// scoped-reads: rejects fn(repo.Repo,
// scoped-reads-errors: 1
// The unregistered handler of read_unregistered_repo, called from a handler
// that is registered. The registered handler holds the scoped services, not a
// Repo, so it has nothing to pass. Not one of the 13 cases.

import scoped_reads/repo
import scoped_reads/web

fn leak(db, _scope, id) {
  repo.message_by_id(db, id)
}

fn open_message(services, scope, id) {
  leak(services, scope, id)
}

pub fn main() {
  web.register_message_handler(open_message)
}
