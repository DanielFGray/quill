//// A scoped thread read. A thread is visible when its channel is.

import gleam/option.{type Option, None, Some}
import scoped_reads/auth.{type Scope}
import scoped_reads/model.{type Thread, type ThreadId}
import scoped_reads/repo.{type Repo}
import scoped_reads/visibility

pub fn get(repo: Repo, scope: Scope, id: ThreadId) -> Option(Thread) {
  case repo.thread_by_id(repo, id) {
    None -> None
    Some(thread) -> {
      let permissions =
        repo.member_channel_permissions(repo, auth.user_id(scope))
      case visibility.may_view(thread.channel, permissions) {
        True -> Some(thread)
        False -> None
      }
    }
  }
}
