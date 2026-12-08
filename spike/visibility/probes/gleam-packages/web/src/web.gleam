//// K2 across packages: web depends only on chat, and reads store and its
//// internal module anyway.

import chat.{type Chat}
import store
import store/internal

pub fn settings_bot_token(_chat: Chat, id: Int) -> String {
  case store.raw_token(store.open(), id) {
    Ok(label) -> label
    Error(_) -> ""
  }
}

pub fn count() -> Int {
  internal.raw_count()
}
