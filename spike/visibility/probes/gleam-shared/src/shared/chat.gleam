//// A trusted context. It holds the store and hands the web layer closures that
//// decide first. `may_manage_bots` stands in for the scope's decision.

import shared/store

pub type Chat {
  Chat(token_label: fn(Bool, Int) -> Result(String, Nil))
}

pub fn new(db: store.Db) -> Chat {
  Chat(fn(may_manage_bots, id) {
    case may_manage_bots {
      True -> store.raw_token(db, id)
      False -> Error(Nil)
    }
  })
}
