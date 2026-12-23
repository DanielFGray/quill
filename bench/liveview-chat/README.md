# LiveView chat room under load

A load harness for a chat room on the BEAM, and its first numbers for tavern's
Phoenix chat room (results.md). The same harness later drives the Quill chat
room: both clients speak to the server by URL and read nothing but the wire.

## The two clients, and why there are two

- `oracle.ts` (Bun) — the delivery oracle. N browser-shaped clients join one
  room the way a browser does (render the page, take its CSRF token and
  session cookie, join the LiveView channel over the WebSocket), M tagged
  messages are posted, and every client counts the rows it receives. It says
  whether the server *sent* the fan-out, not only whether it accepted the
  sends, and measures per-message fan-out latency.
- `typing.js` (k6) — browser-shaped clients that type. Each VU holds one
  LiveView socket and submits its own message every `EVERY_MS` through the
  real form event. k6 reports the latency a user feels (own echo, and how
  fast other people's messages land).

Two clients because one is not enough: at high VU counts k6 falls behind and
reports loss the server did not cause (stompbox `docs/liveview/load.md`
"Method" and "End-to-end capacity"), so delivered/expected counts must come
from a faster client, while the number a user feels must come from a client
that is slow the way a browser is slow. `mem.sh` reads the BEAM's memory
while the clients are connected.

Both clients join a room called `bench` (created on demand) on a
Phoenix LiveView server:

- the page `GET /?channel=<slug>` yields the LiveView root id, session and
  static tokens and the CSRF token; the session cookie is rewritten on every
  render, so each client keeps a cookie jar across its requests;
- the WebSocket `GET /live/websocket` carries the refreshed session cookie
  and the CSRF token as a query param (Phoenix validates the token against
  the one inside the cookie session at connect);
- a received message is detected by a unique token in the message body
  reaching the client's socket, whatever frame shape carries it — the
  sender's own row arrives inside the `phx_reply` payload, other members'
  rows in `diff` frames.

Messages are posted through tavern's bot API (`POST /api/v1/channels/:id/messages`,
bearer token): it is the product's direct programmatic write path, it goes
through the same `Chat.create_message` the composer uses, and the fan-out the
clients see is the one a browser send triggers. Bots are members, so the
per-member send limit (10 per 10 s, 120 per 5 min) applies; the oracle
rotates across `BOTS` bots so no bot sends more than 8 messages per run.
Priming goes through the test-support member write (`create_message`),
rotated across the bench users for the same reason.

The k6 typing VUs post through the LiveView form event (`send_message`)
instead, because the number a user feels should come from the route a user
uses.

## What the harness needs from the server

The server is tavern, started separately (README of the tavern checkout,
"Local bootstrap" and "Playwright E2E"). The harness drives it by URL
(`BASE_URL`, default `http://127.0.0.1:4001`) and — because tavern's
test-support login exists only in `MIX_ENV=test` — expects the server
playwright boots: test env, local test database, port 4001, test-support
commands enabled. It never changes tavern's code; it uses the test-support
HTTP commands (login, `ensure_channel`, `create_message`, `create_bot_with_token`).

In the tavern checkout, with `.env` present:

```sh
set -a; source .env; set +a
export MIX_ENV=test PORT=4001 MIX_TEST_PARTITION=e2e MIX_BUILD_PATH=_build/e2e
export ENABLE_TEST_SUPPORT_COMMANDS=1
mix ecto.migrate && mix run priv/repo/e2e_reset.exs   # local test database only
elixir --name tavern_bench@127.0.0.1 --cookie bench_cookie -S mix phx.server
```

`--name/--cookie` turn on Erlang distribution so `mem.sh` can read the node
(TEA memory numbers only; the server is never changed). Note the e2e reset
empties the database: run it between measurement invocations for exact
"messages already in the room" counts (see results.md for the sequence used).
While measuring, keep the node's log level at `:warning` (the e2e config
default): debug logging writes every SQL query to the console and shows up in
the timings. Check/set it live with:

```sh
elixir --name bench_probe@127.0.0.1 --cookie bench_cookie -e \
  'true = Node.connect(:"tavern_bench@127.0.0.1"); \
   :rpc.block_call(:"tavern_bench@127.0.0.1", Logger, :configure, [:level, :warning])'
```

## Commands

All from this directory, with the server running on `BASE_URL`:

```sh
# delivery oracle: 100 clients, 50 messages per run, 5 runs per level
CLIENTS=100 MESSAGES=50 RUNS=5 LEVELS=200 bun oracle.ts

# one level at a time, after `mix run priv/repo/e2e_reset.exs` (exact counts)
CLIENTS=100 MESSAGES=50 RUNS=5 LEVELS=0    bun oracle.ts
CLIENTS=100 MESSAGES=50 RUNS=5 LEVELS=200  bun oracle.ts
CLIENTS=100 MESSAGES=50 RUNS=5 LEVELS=500  bun oracle.ts
CLIENTS=100 MESSAGES=50 RUNS=5 LEVELS=1000 bun oracle.ts

# user-feel latency: 100 VUs, one message every 3 s, 30 s of load
k6 run -e CHANNEL=bench -e DURATION=30000 -e EVERY_MS=3000 typing.js

# memory per session: connect 100 clients and hold, probe from another shell
CLIENTS=100 HOLD_MS=90000 bun oracle.ts hold &
sleep 25
TAVERN_NODE=tavern_bench@127.0.0.1 TAVERN_COOKIE=bench_cookie ./mem.sh
# and, with no clients connected, the same probe is the empty-room baseline
```

`typing.js` note: a fresh database makes all 100 VUs register at once (100
bcrypt hashes on the server), which starves the page renders and leaves most
VUs without a join. Pre-create the users first, e.g. a one-second
`CLIENTS=100 HOLD_MS=800 bun oracle.ts hold`, then run k6.

## Files

- `oracle.ts` — the delivery oracle (connect, post, count, report).
- `typing.js` — the k6 typing client.
- `mem.sh` — BEAM + OS memory probe against the running node.
- `results.md` — the first numbers: tavern's Phoenix chat room, 100 clients.
