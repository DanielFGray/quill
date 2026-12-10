// scoped-reads: compiles
// The same two channel handlers through the scoped read: a manager sees and
// changes only a channel they can view.

import scoped_reads/scoped
import scoped_reads/web

fn edit_channel(services, scope, id) {
  scoped.get_channel(services, scope, id)
}

fn delete_channel(services, scope, id) {
  scoped.get_channel(services, scope, id)
}

pub fn main() {
  [
    web.register_channel_handler(edit_channel),
    web.register_channel_handler(delete_channel),
  ]
}
