//// The web layer: one function per event or request. Untrusted. A row the scope
//// may not see answers as a missing row does: the empty string or an Error.

import gleam/list
import vis/chat
import vis/model.{ChannelId, MessageId, RoleId, UserId}
import vis/visibility.{type Db, type Scope}

/// A message event (menu, reply, reaction picker) names a message by the id the
/// client sent.
pub fn message_event(db: Db, scope: Scope, client_id: Int) -> String {
  case chat.get_message(db, scope, MessageId(client_id)) {
    Ok(message) -> message.body
    Error(_) -> ""
  }
}

pub fn settings_edit_channel(db: Db, scope: Scope, channel_id: Int) -> String {
  case chat.get_channel(db, scope, ChannelId(channel_id)) {
    Ok(channel) -> channel.name
    Error(_) -> ""
  }
}

pub fn settings_bot_token(db: Db, scope: Scope, token_id: Int) -> String {
  case visibility.get_bot_token(db, scope, token_id) {
    Ok(token) -> token.label
    Error(_) -> ""
  }
}

pub fn save_edit(
  db: Db,
  scope: Scope,
  client_id: Int,
  body: String,
) -> Result(Db, Nil) {
  chat.edit_message(db, scope, MessageId(client_id), body)
}

pub fn bot_roles(
  db: Db,
  scope: Scope,
  bot: Int,
  roles: List(Int),
) -> Result(Db, Nil) {
  chat.give_bot_roles(db, scope, UserId(bot), list.map(roles, RoleId))
}
