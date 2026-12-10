//// The one registration boundary of the web layer. Each register function
//// names the handler type the web layer allows: the scoped services, the
//// Scope and the client's id. A handler that asks for anything else, such as
//// the Repo, is refused here, even when it carries no annotation of its own.
//// Like web.quill, the functions only state the type; a real router would
//// keep the handler in the Route and call it with the services it holds.
////
//// The guarantee holds for the parameter list, not for what a handler closes
//// over: a closure that captured a Repo has the same type as one that did not
//// (cases/hatch_closure.gleam).

import gleam/option.{type Option}
import scoped_reads/auth.{type Scope}
import scoped_reads/model.{
  type Channel, type ChannelId, type Member, type Message, type MessageId,
  type Thread, type ThreadId, type UserId,
}
import scoped_reads/scoped.{type Services}

/// One registered handler. An application's routes are a list of these.
pub opaque type Route {
  Route
}

pub fn register_message_handler(
  handler: fn(Services, Scope, MessageId) -> Option(Message),
) -> Route {
  let _ = handler
  Route
}

pub fn register_channel_handler(
  handler: fn(Services, Scope, ChannelId) -> Option(Channel),
) -> Route {
  let _ = handler
  Route
}

pub fn register_thread_handler(
  handler: fn(Services, Scope, ThreadId) -> Option(Thread),
) -> Route {
  let _ = handler
  Route
}

pub fn register_member_handler(
  handler: fn(Services, Scope, UserId) -> Option(Member),
) -> Route {
  let _ = handler
  Route
}

pub fn register_query_handler(handler: fn(Services, Scope) -> a) -> Route {
  let _ = handler
  Route
}
