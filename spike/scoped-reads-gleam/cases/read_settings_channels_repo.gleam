// scoped-reads: rejects fn(repo.Repo,
// scoped-reads-errors: 2
// SettingsLive's channel edit and delete loaded any channel by the id the
// client sent. Each handler takes the Repo; the router refuses both.

import scoped_reads/repo
import scoped_reads/web

fn edit_channel(db, _scope, id) {
  repo.channel_by_id(db, id)
}

fn delete_channel(db, _scope, id) {
  repo.channel_by_id(db, id)
}

pub fn main() {
  [
    web.register_channel_handler(edit_channel),
    web.register_channel_handler(delete_channel),
  ]
}
