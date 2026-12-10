//// A scoped read: a member reads a message only in a channel they can view. A
//// row the scope may not see answers None, as a row that does not exist does.

import gleam/option.{type Option, None, Some}
import scoped_reads/auth.{type Scope}
import scoped_reads/model.{type Message, type MessageId}
import scoped_reads/repo.{type Repo}
import scoped_reads/visibility

pub fn get(repo: Repo, scope: Scope, id: MessageId) -> Option(Message) {
  case repo.message_by_id(repo, id) {
    None -> None
    Some(message) -> {
      let permissions =
        repo.member_channel_permissions(repo, auth.user_id(scope))
      case visibility.may_view(message.channel, permissions) {
        True -> Some(message)
        False -> None
      }
    }
  }
}
