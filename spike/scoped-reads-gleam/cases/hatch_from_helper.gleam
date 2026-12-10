// scoped-reads: not-caught a leak in another module leaves no trace in the handler's type
// The three in-module hatches, moved into helpers/leak.gleam. A handler that
// calls them has the router's type: a Gleam function type names its
// parameters and result, not the modules or values its body reaches.

import helpers/leak
import scoped_reads/scoped
import scoped_reads/web

fn opens_store(_services, _scope, id) {
  leak.raw_message(id)
}

fn reads_host(_services, _scope, id) {
  leak.raw_message_host(id)
}

fn forges_scope(services, _scope, id) {
  scoped.get_message(services, leak.scope_of("owner"), id)
}

pub fn main() {
  [
    web.register_message_handler(opens_store),
    web.register_message_handler(reads_host),
    web.register_message_handler(forges_scope),
  ]
}
