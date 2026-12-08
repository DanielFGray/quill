//// The trusted module. It holds the rows, makes every access decision, and is the
//// only module that can build a `Scope`, an `EditGrant` or a `RoleGrant`. Every other module reaches a row only through a value it returns.

import gleam/int
import gleam/list
import gleam/result
import vis/model.{
  type BotToken, type Channel, type ChannelId, type Member, type Message,
  type MessageId, type Overwrite, type Role, type RoleId, type UserId,
}

pub opaque type Db {
  Db(
    channels: List(Channel),
    messages: List(Message),
    roles: List(Role),
    members: List(Member),
    overwrites: List(Overwrite),
    tokens: List(BotToken),
    sessions: List(#(String, UserId)),
  )
}

/// Who acts. Only `authenticate` builds one.
pub opaque type Scope {
  Scope(user: UserId)
}

/// Leave to edit one message, decided for one scope.
pub opaque type EditGrant {
  EditGrant(message: Message)
}

/// Leave to give a set of roles to a bot, decided for one scope.
pub opaque type RoleGrant {
  RoleGrant(bot: UserId, roles: List(RoleId))
}

/// Provisioning: the bootstrap builds the rows. It reads none.
pub fn provision(
  channels channels: List(Channel),
  messages messages: List(Message),
  roles roles: List(Role),
  members members: List(Member),
  overwrites overwrites: List(Overwrite),
  tokens tokens: List(BotToken),
  sessions sessions: List(#(String, UserId)),
) -> Db {
  Db(channels, messages, roles, members, overwrites, tokens, sessions)
}

pub fn authenticate(db: Db, session: String) -> Result(Scope, Nil) {
  list.key_find(db.sessions, session) |> result.map(Scope)
}

pub fn get_message(
  db: Db,
  scope: Scope,
  id: MessageId,
) -> Result(Message, Nil) {
  use message <- result.try(raw_message(db, id))
  use member <- result.try(member(db, scope))
  case can_view(db, member, message.channel) {
    True -> Ok(message)
    False -> Error(Nil)
  }
}

pub fn get_channel(
  db: Db,
  scope: Scope,
  id: ChannelId,
) -> Result(Channel, Nil) {
  use channel <- result.try(raw_channel(db, id))
  use member <- result.try(member(db, scope))
  case can_view(db, member, channel.id) {
    True -> Ok(channel)
    False -> Error(Nil)
  }
}

pub fn get_bot_token(db: Db, scope: Scope, id: Int) -> Result(BotToken, Nil) {
  use token <- result.try(list.find(db.tokens, fn(t) { t.id == id }))
  use member <- result.try(member(db, scope))
  case member.owner || has(base_bits(db, member), model.manage_bots) {
    True -> Ok(token)
    False -> Error(Nil)
  }
}

pub fn authorize_edit(
  db: Db,
  scope: Scope,
  id: MessageId,
) -> Result(EditGrant, Nil) {
  use message <- result.try(raw_message(db, id))
  use member <- result.try(member(db, scope))
  case
    message.author == member.user
    && !member.timed_out
    && can_view(db, member, message.channel)
  {
    True -> Ok(EditGrant(message))
    False -> Error(Nil)
  }
}

pub fn update_message(db: Db, grant: EditGrant, body: String) -> Db {
  let id = grant.message.id
  let messages =
    list.map(db.messages, fn(m) {
      case m.id == id {
        True -> model.Message(..m, body: body)
        False -> m
      }
    })
  Db(..db, messages: messages)
}

/// A member may give a bot a role only when the role sits below the member's top
/// role, grants no server bit the member lacks, and allows through no channel
/// overwrite a bit the member lacks in that channel. The owner is exempt.
pub fn authorize_bot_roles(
  db: Db,
  scope: Scope,
  bot: UserId,
  ids: List(RoleId),
) -> Result(RoleGrant, Nil) {
  use member <- result.try(member(db, scope))
  use roles <- result.try(list.try_map(ids, fn(id) { raw_role(db, id) }))
  let bits = base_bits(db, member)
  let top = top_position(db, member)
  let grantable = fn(role: Role) {
    role.position < top
    && int.bitwise_and(role.bits, int.bitwise_not(bits)) == 0
    && overwrites_grantable(db, member, role)
  }
  case
    member.owner
    || { has(bits, model.manage_roles) && list.all(roles, grantable) }
  {
    True -> Ok(RoleGrant(bot, ids))
    False -> Error(Nil)
  }
}

pub fn grant_bot_roles(db: Db, grant: RoleGrant) -> Db {
  let members =
    list.map(db.members, fn(m) {
      case m.user == grant.bot {
        True -> model.Member(..m, roles: list.append(m.roles, grant.roles))
        False -> m
      }
    })
  Db(..db, members: members)
}

// Raw reads. Private: no other module can load a row without a decision.

fn raw_message(db: Db, id: MessageId) -> Result(Message, Nil) {
  list.find(db.messages, fn(m) { m.id == id })
}

fn raw_channel(db: Db, id: ChannelId) -> Result(Channel, Nil) {
  list.find(db.channels, fn(c) { c.id == id })
}

fn raw_role(db: Db, id: RoleId) -> Result(Role, Nil) {
  list.find(db.roles, fn(r) { r.id == id })
}

fn member(db: Db, scope: Scope) -> Result(Member, Nil) {
  list.find(db.members, fn(m) { m.user == scope.user })
}

// Decisions.

fn has(bits: Int, bit: Int) -> Bool {
  int.bitwise_and(bits, bit) == bit
}

fn base_bits(db: Db, member: Member) -> Int {
  list.fold(db.roles, 0, fn(acc, role) {
    case list.contains(member.roles, role.id) {
      True -> int.bitwise_or(acc, role.bits)
      False -> acc
    }
  })
}

fn top_position(db: Db, member: Member) -> Int {
  list.fold(db.roles, 0, fn(acc, role) {
    case list.contains(member.roles, role.id) {
      True -> int.max(acc, role.position)
      False -> acc
    }
  })
}

/// The member's bits in one channel: the base bits, then each overwrite of a role
/// the member holds, deny before allow.
fn channel_bits(db: Db, member: Member, channel: ChannelId) -> Int {
  list.fold(db.overwrites, base_bits(db, member), fn(acc, o) {
    case o.channel == channel && list.contains(member.roles, o.role) {
      True ->
        int.bitwise_or(int.bitwise_and(acc, int.bitwise_not(o.deny)), o.allow)
      False -> acc
    }
  })
}

/// A channel is visible when the member holds `view` in it and in its parent.
fn can_view(db: Db, member: Member, channel: ChannelId) -> Bool {
  member.owner
  || {
    has(channel_bits(db, member, channel), model.view)
    && case raw_channel(db, channel) {
      Ok(model.Channel(parent: Ok(parent), ..)) -> can_view(db, member, parent)
      Ok(_) -> True
      Error(_) -> False
    }
  }
}

fn overwrites_grantable(db: Db, member: Member, role: Role) -> Bool {
  list.all(db.overwrites, fn(o) {
    o.role != role.id
    || int.bitwise_and(
      o.allow,
      int.bitwise_not(channel_bits(db, member, o.channel)),
    )
    == 0
  })
}
