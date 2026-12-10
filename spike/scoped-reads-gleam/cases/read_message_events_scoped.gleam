// scoped-reads: compiles
// The same six events through the scoped services. A message the scope may not
// see answers None, exactly as a message that does not exist.

import scoped_reads/scoped
import scoped_reads/web

fn toggle_message_action_menu(services, scope, id) {
  scoped.get_message(services, scope, id)
}

fn confirm_delete_message(services, scope, id) {
  scoped.get_message(services, scope, id)
}

fn toggle_reaction_picker(services, scope, id) {
  scoped.get_message(services, scope, id)
}

fn toggle_message_controls(services, scope, id) {
  scoped.get_message(services, scope, id)
}

fn reply_message(services, scope, id) {
  scoped.get_message(services, scope, id)
}

fn reply_in_thread(services, scope, id) {
  scoped.get_message(services, scope, id)
}

pub fn main() {
  [
    web.register_message_handler(toggle_message_action_menu),
    web.register_message_handler(confirm_delete_message),
    web.register_message_handler(toggle_reaction_picker),
    web.register_message_handler(toggle_message_controls),
    web.register_message_handler(reply_message),
    web.register_message_handler(reply_in_thread),
  ]
}
