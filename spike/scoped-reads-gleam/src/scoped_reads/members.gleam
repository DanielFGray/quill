//// A scoped member read. Every active member sees every member; a deleted or
//// banned scope sees none, so the read still takes a Scope.

import gleam/option.{type Option, None, Some}
import scoped_reads/auth.{type Scope}
import scoped_reads/model.{type Member, type UserId}
import scoped_reads/repo.{type Repo}

pub fn get(repo: Repo, scope: Scope, id: UserId) -> Option(Member) {
  case repo.member_by_id(repo, auth.user_id(scope)) {
    None -> None
    Some(_) -> repo.member_by_id(repo, id)
  }
}
