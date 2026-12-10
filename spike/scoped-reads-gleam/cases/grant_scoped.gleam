// scoped-reads: compiles
// The same grant through the authority's real rule: a role is grantable only
// when its overwrites allow nothing the actor lacks in that channel.

import scoped_reads/roles
import scoped_reads/scoped

pub fn grant(services, scope, bot, role) {
  case scoped.grantable(services, scope, role) {
    Ok(proof) -> scoped.grant(services, proof, bot)
    Error(Nil) -> Error(roles.Forbidden)
  }
}
