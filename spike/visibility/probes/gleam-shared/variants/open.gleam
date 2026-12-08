//// K2, closures only: the handler opens the store itself.

import shared/chat.{type Chat}
import shared/store

pub fn settings_bot_token(_chat: Chat, _may_manage_bots: Bool, id: Int) -> String {
  case store.raw_token(store.open(), id) {
    Ok(label) -> label
    Error(_) -> ""
  }
}
