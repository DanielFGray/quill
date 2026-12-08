//// Runs each web handler against one server, so the correct program is checked
//// for behaviour as well as types. Alice is a member; #staff denies her `view`.

import gleam/io
import vis/model.{
  BotToken, Channel, ChannelId, Member, Message, MessageId, Overwrite, Role,
  RoleId, UserId,
}
import vis/visibility
import vis/web

pub fn main() -> Nil {
  let everyone = RoleId(1)
  let mods = RoleId(2)
  let staff_bot_role = RoleId(3)
  let db =
    visibility.provision(
      channels: [
        Channel(ChannelId(10), Error(Nil), "general"),
        Channel(ChannelId(11), Error(Nil), "staff"),
      ],
      messages: [
        Message(MessageId(100), ChannelId(10), UserId(1), "hello"),
        Message(MessageId(101), ChannelId(11), UserId(2), "staff only"),
      ],
      roles: [
        Role(everyone, 0, model.view + model.send),
        Role(
          mods,
          5,
          model.view + model.send + model.manage_roles + model.manage_bots,
        ),
        Role(staff_bot_role, 1, 0),
      ],
      members: [
        Member(UserId(1), [everyone, mods], False, False),
        Member(UserId(2), [everyone], False, True),
        Member(UserId(3), [], False, False),
      ],
      overwrites: [
        Overwrite(ChannelId(11), everyone, 0, model.view),
        Overwrite(ChannelId(11), mods, 0, model.view),
        Overwrite(ChannelId(11), staff_bot_role, model.view, 0),
      ],
      tokens: [BotToken(7, UserId(3), "deploy bot")],
      sessions: [#("alice", UserId(1)), #("owner", UserId(2))],
    )
  let assert Ok(alice) = visibility.authenticate(db, "alice")
  let checks = [
    #("visible message", web.message_event(db, alice, 100) == "hello"),
    #(
      "hidden message answers as missing",
      web.message_event(db, alice, 101) == web.message_event(db, alice, 999),
    ),
    #(
      "hidden channel answers as missing",
      web.settings_edit_channel(db, alice, 11) == "",
    ),
    #(
      "token readable with manage_bots",
      web.settings_bot_token(db, alice, 7) == "deploy bot",
    ),
    #("edit own visible message", is_ok(web.save_edit(db, alice, 100, "hi"))),
    #(
      "edit of another's hidden message refused",
      !is_ok(web.save_edit(db, alice, 101, "x")),
    ),
    #(
      "grant of a role whose overwrite exceeds the actor refused",
      !is_ok(web.bot_roles(db, alice, 3, [3])),
    ),
    #(
      "grant of a role below the actor allowed",
      is_ok(web.bot_roles(db, alice, 3, [1])),
    ),
  ]
  report(checks)
}

fn is_ok(r: Result(a, b)) -> Bool {
  case r {
    Ok(_) -> True
    Error(_) -> False
  }
}

fn report(checks: List(#(String, Bool))) -> Nil {
  case checks {
    [] -> Nil
    [#(name, True), ..rest] -> {
      io.println("pass " <> name)
      report(rest)
    }
    [#(name, False), ..rest] -> {
      io.println("FAIL " <> name)
      report(rest)
    }
  }
}
