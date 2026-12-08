//// K2, the store handed to the web layer: the handler reads it raw.

import shared/store

pub fn settings_bot_token(db: store.Db, _may_manage_bots: Bool, id: Int) -> String {
  case store.raw_token(db, id) {
    Ok(label) -> label
    Error(_) -> ""
  }
}
