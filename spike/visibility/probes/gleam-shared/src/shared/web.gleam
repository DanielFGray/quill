//// The web layer receives only the context's closures, never the store.

import shared/chat.{type Chat}

pub fn settings_bot_token(chat: Chat, may_manage_bots: Bool, id: Int) -> String {
  case chat.token_label(may_manage_bots, id) {
    Ok(label) -> label
    Error(_) -> ""
  }
}
