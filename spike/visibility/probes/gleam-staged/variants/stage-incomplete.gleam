//// H3, staged: the overwrite stage ignores its rule.
//// The grant rule split into stages. Each stage mints a proof, and a grant can
//// be built only from both.

pub opaque type BitsOk {
  BitsOk
}

pub opaque type OverwritesOk {
  OverwritesOk
}

pub opaque type RoleGrant {
  RoleGrant(bot: Int, bits: BitsOk, overwrites: OverwritesOk)
}

fn bits(actor_has_manage_roles: Bool) -> Result(BitsOk, Nil) {
  case actor_has_manage_roles {
    True -> Ok(BitsOk)
    False -> Error(Nil)
  }
}

fn overwrites(overwrite_exceeds_actor: Bool) -> Result(OverwritesOk, Nil) {
  case overwrite_exceeds_actor {
    _ -> Ok(OverwritesOk)
  }
}

pub fn authorize(bot: Int, manage_roles: Bool, exceeds: Bool) -> Result(RoleGrant, Nil) {
  case bits(manage_roles), overwrites(exceeds) {
    Ok(b), Ok(o) -> Ok(RoleGrant(bot, b, o))
    _, _ -> Error(Nil)
  }
}
