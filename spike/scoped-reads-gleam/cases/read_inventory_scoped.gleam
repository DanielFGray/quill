// scoped-reads: compiles
// The by-id reads the web layer makes, each through the service that owns the
// decision, and each registered at the router.

import scoped_reads/scoped
import scoped_reads/web

fn get_message(services, scope, id) {
  scoped.get_message(services, scope, id)
}

fn get_channel(services, scope, id) {
  scoped.get_channel(services, scope, id)
}

fn get_thread(services, scope, id) {
  scoped.get_thread(services, scope, id)
}

fn get_member(services, scope, id) {
  scoped.get_member(services, scope, id)
}

pub fn main() {
  [
    web.register_message_handler(get_message),
    web.register_channel_handler(get_channel),
    web.register_thread_handler(get_thread),
    web.register_member_handler(get_member),
  ]
}
