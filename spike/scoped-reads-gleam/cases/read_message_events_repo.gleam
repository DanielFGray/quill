// scoped-reads: rejects fn(repo.Repo,
// scoped-reads-errors: 6
// The six GuildLive message events of ts-0da67b loaded any message by the id
// the client sent. Written the way Wisp's examples pass a database handle, each
// handler takes the Repo where the router passes the scoped services. The
// handlers carry no annotation; the router's parameter type refuses each one.

import scoped_reads/repo
import scoped_reads/web

fn toggle_message_action_menu(db, _scope, id) {
  repo.message_by_id(db, id)
}

fn confirm_delete_message(db, _scope, id) {
  repo.message_by_id(db, id)
}

fn toggle_reaction_picker(db, _scope, id) {
  repo.message_by_id(db, id)
}

fn toggle_message_controls(db, _scope, id) {
  repo.message_by_id(db, id)
}

fn reply_message(db, _scope, id) {
  repo.message_by_id(db, id)
}

fn reply_in_thread(db, _scope, id) {
  repo.message_by_id(db, id)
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
