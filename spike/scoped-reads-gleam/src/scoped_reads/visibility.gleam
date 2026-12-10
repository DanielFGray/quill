//// The one place a view decision is made, and the only module that builds a
//// CanView proof. Reads call the pure decision; the edit write takes the proof
//// that only check_message builds.

import gleam/list
import gleam/option.{None, Some}
import scoped_reads/auth.{type Scope}
import scoped_reads/model.{
  type ChannelId, type ChannelPermissions, type MessageId,
}
import scoped_reads/repo.{type Repo}

/// Leave to act on one message, decided for one scope. The proof carries its
/// subject, so a write that takes it cannot be pointed at another message or
/// another member.
pub opaque type CanView {
  CanView(scope: Scope, message: MessageId)
}

const view_channel = "view_channel"

/// The decision over permissions the caller already loaded: the channel's
/// entry names the view permission.
pub fn may_view(
  channel: ChannelId,
  permissions: List(ChannelPermissions),
) -> Bool {
  list.any(permissions, fn(p) {
    p.channel == channel && list.contains(p.permissions, view_channel)
  })
}

/// The decision a write needs. A hidden message answers as a missing one.
pub fn check_message(
  repo: Repo,
  scope: Scope,
  id: MessageId,
) -> Result(CanView, Nil) {
  case repo.message_by_id(repo, id) {
    None -> Error(Nil)
    Some(message) -> {
      let permissions =
        repo.member_channel_permissions(repo, auth.user_id(scope))
      case may_view(message.channel, permissions) {
        True -> Ok(CanView(scope, id))
        False -> Error(Nil)
      }
    }
  }
}

pub fn scope(proof: CanView) -> Scope {
  proof.scope
}

pub fn message(proof: CanView) -> MessageId {
  proof.message
}
