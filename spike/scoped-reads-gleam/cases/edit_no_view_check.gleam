// scoped-reads: rejects Expected 3 arguments, got 4
// scoped-reads-errors: 1
// An edit with no view check, the ts-f070c7 bug, written against tavern's
// update_message(scope, message_id, attrs). The write takes a CanView proof and
// a body, and only the visibility module builds the proof.

import scoped_reads/scoped

pub fn edit(services, scope, id, body) {
  scoped.edit_message(services, scope, id, body)
}
