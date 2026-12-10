// scoped-reads: compiles
// The same edit with the view check: the proof check_message returns names the
// scope and the message, and the write takes it.

import scoped_reads/chat
import scoped_reads/scoped

pub fn edit(services, scope, id, body) {
  case scoped.check_message(services, scope, id) {
    Ok(proof) -> scoped.edit_message(services, proof, body)
    Error(Nil) -> Error(chat.Forbidden)
  }
}
