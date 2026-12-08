//// H3, staged: the grant skips the overwrite stage.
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
    True -> Error(Nil)
    False -> Ok(OverwritesOk)
  }
}

pub fn authorize(bot: Int, manage_roles: Bool, exceeds: Bool) -> Result(RoleGrant, Nil) {
  case bits(manage_roles) {
    Ok(b) -> Ok(RoleGrant(bot, b))
    _ -> Error(Nil)
  }
}
