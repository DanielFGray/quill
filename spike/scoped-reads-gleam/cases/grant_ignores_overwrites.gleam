// scoped-reads: not-caught the wrong decision inside the authority
// The ts-5ebefb bug: the authority compares only server-wide permissions and
// ignores channel overwrites. It builds the same MayGrant proof, so this grant
// compiles and a role that opens a private channel can be granted. The proof
// says the authority decided; it cannot say the decision is right.

import scoped_reads/roles
import scoped_reads/scoped

pub fn grant(services, scope, bot, role) {
  case scoped.grantable_ignoring_overwrites(services, scope, role) {
    Ok(proof) -> scoped.grant(services, proof, bot)
    Error(Nil) -> Error(roles.Forbidden)
  }
}
