//// The rows of a chat server, as plain data. Any module may read and build them;
//// what keeps a row from a member is that only `visibility` loads rows.

pub type UserId {
  UserId(Int)
}

pub type ChannelId {
  ChannelId(Int)
}

pub type MessageId {
  MessageId(Int)
}

pub type RoleId {
  RoleId(Int)
}

/// One channel overwrite: the bits it allows and denies to members of a role.
pub type Overwrite {
  Overwrite(channel: ChannelId, role: RoleId, allow: Int, deny: Int)
}

pub type Channel {
  Channel(id: ChannelId, parent: Result(ChannelId, Nil), name: String)
}

pub type Message {
  Message(id: MessageId, channel: ChannelId, author: UserId, body: String)
}

pub type Role {
  Role(id: RoleId, position: Int, bits: Int)
}

/// A bot token's metadata. The secret is never a row field.
pub type BotToken {
  BotToken(id: Int, bot: UserId, label: String)
}

pub type Member {
  Member(user: UserId, roles: List(RoleId), timed_out: Bool, owner: Bool)
}

pub const view = 1

pub const send = 2

pub const manage_roles = 4

pub const manage_bots = 8
