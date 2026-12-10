// scoped-reads: not-caught only a function that is given a Repo can read raw rows
// A handler that reads the raw store and never reaches the router compiles. It
// needs a Repo argument, so only code that holds a Repo can call it: main and
// the domain modules. A handler holds only the scoped services, so it cannot
// pass one (cases/read_unregistered_no_repo.gleam for the form with no Repo).

import scoped_reads/repo

pub fn leak(db, _scope, id) {
  repo.message_by_id(db, id)
}
