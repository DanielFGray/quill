//// Runs the forgeries of cases/hatch_external_forge.gleam. check.sh runs this
//// module and expects the three lines at the bottom.

import gleam/io
import gleam/string
import scoped_reads/auth
import scoped_reads/chat
import scoped_reads/model.{type MessageId, type UserId, MessageId, UserId}
import scoped_reads/repo
import scoped_reads/scoped
import scoped_reads/visibility

type Scope {
  Scope(user: UserId, bot: Bool)
}

type CanView {
  CanView(scope: auth.Scope, message: MessageId)
}

@external(erlang, "gleam_stdlib", "identity")
fn coerce(value: a) -> b

pub fn main() -> Nil {
  let services = scoped.new(repo.connect("postgres://example.com/chat"))
  let assert Ok(member) = auth.sign_in("member")
  let owner: auth.Scope = coerce(Scope(UserId("owner"), False))
  let proof: visibility.CanView = coerce(CanView(member, MessageId("m1")))
  // The stub store has no message m1, so check_message refuses: the real
  // path cannot build this proof.
  let checked: Result(visibility.CanView, Nil) =
    scoped.check_message(services, member, MessageId("m1"))
  let edited: Result(Nil, chat.Forbidden) =
    scoped.edit_message(services, proof, "edited")
  io.println("forged scope user: " <> string.inspect(auth.user_id(owner)))
  io.println("real check: " <> string.inspect(checked))
  io.println("edit with forged proof: " <> string.inspect(edited))
}
// Expected:
// forged scope user: UserId("owner")
// real check: Error(Nil)
// edit with forged proof: Ok(Nil)
