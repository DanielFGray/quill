//// The scoped services a handler receives. Services is opaque and wraps one
//// Repo, and this module offers no function that returns it, so a handler
//// that holds Services reads rows only through a function that takes a Scope
//// and writes only with a proof the trusted module built.
////
//// Module functions over an opaque type, rather than a record of closures,
//// let an unannotated handler infer its parameter's type from the call.

import gleam/option.{type Option}
import scoped_reads/auth.{type Scope}
import scoped_reads/authority.{type MayGrant}
import scoped_reads/channels
import scoped_reads/chat
import scoped_reads/members
import scoped_reads/messages
import scoped_reads/model.{
  type Channel, type ChannelId, type Member, type Message, type MessageId,
  type RoleId, type Thread, type ThreadId, type UserId,
}
import scoped_reads/repo.{type Repo}
import scoped_reads/roles
import scoped_reads/threads
import scoped_reads/visibility.{type CanView}

pub opaque type Services {
  Services(repo: Repo)
}

pub fn new(repo: Repo) -> Services {
  Services(repo)
}

pub fn get_message(
  services: Services,
  scope: Scope,
  id: MessageId,
) -> Option(Message) {
  messages.get(services.repo, scope, id)
}

pub fn get_channel(
  services: Services,
  scope: Scope,
  id: ChannelId,
) -> Option(Channel) {
  channels.get(services.repo, scope, id)
}

pub fn get_thread(
  services: Services,
  scope: Scope,
  id: ThreadId,
) -> Option(Thread) {
  threads.get(services.repo, scope, id)
}

pub fn get_member(
  services: Services,
  scope: Scope,
  id: UserId,
) -> Option(Member) {
  members.get(services.repo, scope, id)
}

pub fn check_message(
  services: Services,
  scope: Scope,
  id: MessageId,
) -> Result(CanView, Nil) {
  visibility.check_message(services.repo, scope, id)
}

pub fn edit_message(
  services: Services,
  proof: CanView,
  body: String,
) -> Result(Nil, chat.Forbidden) {
  chat.edit_message(services.repo, proof, body)
}

pub fn grantable(
  services: Services,
  scope: Scope,
  role: RoleId,
) -> Result(MayGrant, Nil) {
  authority.grantable(services.repo, scope, role)
}

/// The ts-5ebefb bug, offered beside the real rule as authority.quill offers
/// both, so that a case can name it.
pub fn grantable_ignoring_overwrites(
  services: Services,
  scope: Scope,
  role: RoleId,
) -> Result(MayGrant, Nil) {
  authority.grantable_ignoring_overwrites(services.repo, scope, role)
}

pub fn grant(
  services: Services,
  proof: MayGrant,
  bot: UserId,
) -> Result(Nil, roles.Forbidden) {
  roles.grant(services.repo, proof, bot)
}
