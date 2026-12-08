//// The chat context: domain operations. Untrusted: it reaches rows only through
//// `visibility`, so a mistake here cannot skip a decision.

import gleam/result
import vis/model.{
  type ChannelId, type Message, type MessageId, type RoleId, type UserId,
}
import vis/visibility.{type Db, type Scope}

pub fn get_message(
  db: Db,
  scope: Scope,
  id: MessageId,
) -> Result(Message, Nil) {
  visibility.get_message(db, scope, id)
}

pub fn get_channel(
  db: Db,
  scope: Scope,
  id: ChannelId,
) -> Result(model.Channel, Nil) {
  visibility.get_channel(db, scope, id)
}

pub fn edit_message(
  db: Db,
  scope: Scope,
  id: MessageId,
  body: String,
) -> Result(Db, Nil) {
  use grant <- result.map(visibility.authorize_edit(db, scope, id))
  visibility.update_message(db, grant, body)
}

pub fn give_bot_roles(
  db: Db,
  scope: Scope,
  bot: UserId,
  roles: List(RoleId),
) -> Result(Db, Nil) {
  use grant <- result.map(visibility.authorize_bot_roles(db, scope, bot, roles))
  visibility.grant_bot_roles(db, grant)
}
