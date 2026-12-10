//// The role grant authority, and the only module that builds a MayGrant proof.

import gleam/list
import gleam/option.{None, Some}
import scoped_reads/auth.{type Scope}
import scoped_reads/model.{type ChannelPermissions, type Overwrite, type RoleId}
import scoped_reads/repo.{type Repo}

/// Leave to grant one role, decided for one scope. It carries its subject, so
/// the grant takes the proof instead of a scope and a role id.
pub opaque type MayGrant {
  MayGrant(scope: Scope, role: RoleId)
}

/// The real rule: the role's server-wide permissions are all the actor's, and
/// every overwrite the role names allows only permissions the actor has in
/// that channel.
pub fn grantable(
  repo: Repo,
  scope: Scope,
  role: RoleId,
) -> Result(MayGrant, Nil) {
  let actor = repo.member_permissions(repo, auth.user_id(scope))
  let per_channel = repo.member_channel_permissions(repo, auth.user_id(scope))
  let overwrites = repo.role_overwrites(repo, role)
  case repo.role_by_id(repo, role) {
    None -> Error(Nil)
    Some(r) ->
      case
        within(actor, r.permissions)
        && list.all(overwrites, within_channel(per_channel, _))
      {
        True -> Ok(MayGrant(scope, role))
        False -> Error(Nil)
      }
  }
}

/// The bug the security review found: it compares only the role's server-wide
/// permissions and ignores the overwrites. It builds the same proof, and no
/// type can see the difference: MayGrant says the authority decided, not that
/// the decision is right.
pub fn grantable_ignoring_overwrites(
  repo: Repo,
  scope: Scope,
  role: RoleId,
) -> Result(MayGrant, Nil) {
  let actor = repo.member_permissions(repo, auth.user_id(scope))
  case repo.role_by_id(repo, role) {
    None -> Error(Nil)
    Some(r) ->
      case within(actor, r.permissions) {
        True -> Ok(MayGrant(scope, role))
        False -> Error(Nil)
      }
  }
}

pub fn scope(proof: MayGrant) -> Scope {
  proof.scope
}

pub fn role(proof: MayGrant) -> RoleId {
  proof.role
}

fn within(have: List(String), wanted: List(String)) -> Bool {
  list.all(wanted, list.contains(have, _))
}

/// A member with no entry for the overwrite's channel has no permissions in
/// it.
fn within_channel(
  bits: List(ChannelPermissions),
  overwrite: Overwrite,
) -> Bool {
  overwrite.allow == []
  || list.any(bits, fn(b) {
    b.channel == overwrite.channel && within(b.permissions, overwrite.allow)
  })
}
