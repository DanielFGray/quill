// scoped-reads: rejects Expected 2 arguments, got 1
// scoped-reads-errors: 1
// The same unregistered handler written as tavern wrote it, with no store
// handle: Repo is a value, not a global, so a raw read with no Repo does not
// compile. Not one of the 13 cases; it shows the property the not-caught form
// leans on.

import scoped_reads/repo

pub fn leak(_scope, id) {
  repo.message_by_id(id)
}
