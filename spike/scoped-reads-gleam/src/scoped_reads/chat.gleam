//// A write. The edit takes the view proof, which names the scope and the
//// message, and the new body. It takes no id of its own, so there is no
//// second id for a caller to get wrong.

import scoped_reads/repo.{type Repo}
import scoped_reads/visibility.{type CanView}

pub type Forbidden {
  Forbidden
}

pub fn edit_message(
  _repo: Repo,
  proof: CanView,
  _body: String,
) -> Result(Nil, Forbidden) {
  let _ = visibility.scope(proof)
  let _ = visibility.message(proof)
  Ok(Nil)
}
