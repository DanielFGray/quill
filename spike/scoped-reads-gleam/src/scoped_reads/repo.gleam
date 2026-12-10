//// The raw store, the shape of tavern's Repo. Every function takes a bare id
//// or statement and answers any row: a caller here has lost the Scope.
////
//// Repo is a value, not a global: a function reads raw rows only if it is
//// given a Repo. Several domain modules share it, so these reads are public.
//// `connect` is public too, because the application's main must open the
//// store, and Gleam has no visibility narrower than "public" between modules
//// of one package. That is the first escape hatch (cases/hatch_connect.gleam).

import gleam/option.{type Option, None}
import scoped_reads/model.{
  type Channel, type ChannelId, type ChannelPermissions, type Member,
  type Message, type MessageId, type Overwrite, type Role, type RoleId,
  type Thread, type ThreadId, type UserId,
}

pub opaque type Repo {
  Repo(url: String)
}

pub fn connect(url: String) -> Repo {
  Repo(url)
}

// The bodies are stubs: the cases measure what the compiler accepts, and no
// case runs a query.

pub fn message_by_id(_repo: Repo, _id: MessageId) -> Option(Message) {
  None
}

pub fn channel_by_id(_repo: Repo, _id: ChannelId) -> Option(Channel) {
  None
}

pub fn thread_by_id(_repo: Repo, _id: ThreadId) -> Option(Thread) {
  None
}

pub fn member_by_id(_repo: Repo, _id: UserId) -> Option(Member) {
  None
}

pub fn get(_repo: Repo, _table: String, _id: String) -> Option(String) {
  None
}

pub fn one(_repo: Repo, _statement: String) -> Option(String) {
  None
}

pub fn query(_repo: Repo, _statement: String) -> List(String) {
  []
}

pub fn role_by_id(_repo: Repo, _id: RoleId) -> Option(Role) {
  None
}

pub fn role_overwrites(_repo: Repo, _role: RoleId) -> List(Overwrite) {
  []
}

pub fn member_permissions(_repo: Repo, _user: UserId) -> List(String) {
  []
}

pub fn member_channel_permissions(
  _repo: Repo,
  _user: UserId,
) -> List(ChannelPermissions) {
  []
}
