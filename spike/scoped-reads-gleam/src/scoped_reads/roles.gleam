//// Role writes. A grant takes the authority's proof, which names the scope
//// and the role, and the bot to give it to.

import scoped_reads/authority.{type MayGrant}
import scoped_reads/model.{type UserId}
import scoped_reads/repo.{type Repo}

pub type Forbidden {
  Forbidden
}

pub fn grant(
  _repo: Repo,
  proof: MayGrant,
  _bot: UserId,
) -> Result(Nil, Forbidden) {
  let _ = authority.scope(proof)
  let _ = authority.role(proof)
  Ok(Nil)
}
