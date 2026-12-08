//// Raw rows, in a package of their own.

import gleam/list

pub opaque type Db {
  Db(tokens: List(#(Int, String)))
}

pub fn open() -> Db {
  Db([#(7, "deploy bot")])
}

pub fn raw_token(db: Db, id: Int) -> Result(String, Nil) {
  list.key_find(db.tokens, id)
}
