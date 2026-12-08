//// The context package: the only package that depends on store.

import store

pub type Chat {
  Chat(token_label: fn(Int) -> Result(String, Nil))
}

pub fn new(db: store.Db) -> Chat {
  Chat(fn(id) { store.raw_token(db, id) })
}
