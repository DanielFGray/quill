// scoped-reads: rejects fn(repo.Repo,
// scoped-reads-errors: 3
// Three direct Repo calls in the web layer: a raw get, a raw single-row read
// and a raw query. Each handler takes the Repo; the router refuses all three.

import scoped_reads/repo
import scoped_reads/web

fn load_message(db, _scope) {
  repo.get(db, "messages", "1")
}

fn count_members(db, _scope) {
  repo.one(db, "SELECT count(*) FROM members")
}

fn list_channels(db, _scope) {
  repo.query(db, "SELECT id FROM channels")
}

pub fn main() {
  [
    web.register_query_handler(load_message),
    web.register_query_handler(count_members),
    web.register_query_handler(list_channels),
  ]
}
