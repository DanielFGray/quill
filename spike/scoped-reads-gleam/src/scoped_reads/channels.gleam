//// A scoped channel read: a manager sees and changes only a channel they can
//// view.

import gleam/option.{type Option, None, Some}
import scoped_reads/auth.{type Scope}
import scoped_reads/model.{type Channel, type ChannelId}
import scoped_reads/repo.{type Repo}
import scoped_reads/visibility

pub fn get(repo: Repo, scope: Scope, id: ChannelId) -> Option(Channel) {
  case repo.channel_by_id(repo, id) {
    None -> None
    Some(channel) -> {
      let permissions =
        repo.member_channel_permissions(repo, auth.user_id(scope))
      case visibility.may_view(channel.id, permissions) {
        True -> Some(channel)
        False -> None
      }
    }
  }
}
