//// Authentication is the only module that builds a Scope. Every other module
//// takes one, so holding a Scope means a session or a bot token was verified.

import scoped_reads/model.{type UserId, UserId}

pub type Unauthenticated {
  Unauthenticated
}

pub opaque type Scope {
  Scope(user: UserId, bot: Bool)
}

/// A session credential names the member who signed in.
pub fn sign_in(session: String) -> Result(Scope, Unauthenticated) {
  case session {
    "" -> Error(Unauthenticated)
    _ -> Ok(Scope(UserId(session), False))
  }
}

/// A bot token names the bot it belongs to. The real check also refuses a
/// revoked or expired token row on every call; the model keeps the shape.
pub fn sign_in_bot(token: String) -> Result(Scope, Unauthenticated) {
  case token {
    "" -> Error(Unauthenticated)
    _ -> Ok(Scope(UserId(token), True))
  }
}

/// The member a decision is made for.
pub fn user_id(scope: Scope) -> UserId {
  scope.user
}

pub fn is_bot(scope: Scope) -> Bool {
  scope.bot
}
