// scoped-reads: rejects Expected 3 arguments, got 4
// scoped-reads-errors: 1
// A bot role grant with no authority check. The grant takes a MayGrant proof
// and the bot, and only the authority module builds the proof.

import scoped_reads/scoped

pub fn grant(services, scope, bot, role) {
  scoped.grant(services, scope, bot, role)
}
