//// The chat data these cases read. Each id is its own one-constructor type, so
//// a MessageId is never passed where a ChannelId is wanted.

pub type UserId {
  UserId(String)
}

pub type MessageId {
  MessageId(String)
}

pub type ChannelId {
  ChannelId(String)
}

pub type ThreadId {
  ThreadId(String)
}

pub type RoleId {
  RoleId(String)
}

pub type Message {
  Message(id: MessageId, channel: ChannelId, author: UserId, body: String)
}

pub type Channel {
  Channel(id: ChannelId, parent: Result(ChannelId, Nil))
}

pub type Thread {
  Thread(id: ThreadId, channel: ChannelId)
}

pub type Member {
  Member(user: UserId, role: RoleId)
}

/// A permission is a name, not a bit, as in the Quill program, so the two
/// authorities compare the same values.
pub type Role {
  Role(id: RoleId, permissions: List(String))
}

/// One role's overwrite on one channel: the permissions it allows and the ones
/// it denies, in that channel.
pub type Overwrite {
  Overwrite(
    role: RoleId,
    channel: ChannelId,
    allow: List(String),
    deny: List(String),
  )
}

/// A member's effective permissions in one channel.
pub type ChannelPermissions {
  ChannelPermissions(channel: ChannelId, permissions: List(String))
}
