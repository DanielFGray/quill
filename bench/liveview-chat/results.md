# Tavern's Phoenix chat room under load — the bar

Status: measured 2026-12-08 against tavern at `79c5961` (Phoenix 1.8.17,
phoenix_live_view 1.1.28, Bandit 1.15.0, Ecto/EctoSQL 3.13.x/3.13.5, OTP 29
erts-17.1, Elixir 1.20.4, PostgreSQL 18.6), with the harness in this directory
(bun 1.4.5, k6 2.0.0). Server run the way tavern's playwright config boots it:
`MIX_ENV=test MIX_TEST_PARTITION=e2e`, local test database, port 4001, one
node. That mode runs `enable_expensive_runtime_checks: true` (both dev and
test configs set it), so every number carries that overhead.

Machine: Intel Core i7-8665U (4 cores / 8 threads), 16 GB RAM, Arch Linux
kernel 7.0.9-arch1-1. Other agents were working on the box during the
measurements: 1-minute load average was 9–12 at level 0/500/1000 and the
memory probe, about 20 at level 200 and 11–20 at the typing runs. Within one
level's five runs the load was stable, so run-to-run spreads are honest;
absolute numbers across levels share that variance.

Room: the `bench` text channel, created fresh per measurement, on an otherwise
empty test database. The transcript pages 50 rows at a time, so a client that
joins renders the newest page, not the whole room.

## Delivery oracle: 100 clients, 50 messages per run, one at a time

Messages posted through the bot API, rotated across 7 bot posters; every one
of the 100 clients counts the rows it receives. Five runs per level, clients
reconnect per level (the join burst is part of each level's cost).

| messages already in the room | fan-out latency, last client (median of 5 runs) | spread of the 5 run medians | typical client (median) | join, 100 clients |
| --- | --- | --- | --- | --- |
| 0     | 231.7 ms | 191.5 – 279.3 ms | 146.0 ms | 415 ms |
| 200   | 216.8 ms | 208.0 – 232.3 ms | 131.4 ms | 438 ms |
| 500   | 181.6 ms | 170.3 – 193.5 ms | 109.9 ms | 388 ms |
| 1,000 | 193.3 ms | 184.9 – 200.4 ms | 120.0 ms | 294 ms |

- **Delivered 50/50 on every client in every run, at every level.** The
  min-across-clients count never dropped below 50; the server sent every
  fan-out it accepted. (The oracle itself had two bugs on the way here — an
  arrivals-array index off by one, and registering a posted token after the
  POST returned — both fixed before these numbers; the earlier small runs
  that showed missing rows were the bugs, not the server.)
- Room length costs almost nothing: 0 → 1,000 messages moves the last-client
  median from 232 to 193 ms (the 200 level's higher number coincided with a
  ~20 machine load; the spread within each level is 10–90 ms). The transcript
  pages 50 rows, so no re-render grows with history — unlike stompbox's spike
  app, whose unwindowed view made per-message cost climb from 17 ms to 377 ms
  across the same levels.
- The fixed cost is elsewhere: each message's wall time is one POST through
  the bot API (33–46 ms measured alone under the same load) plus a render
  burst per session (~1 ms × 100) plus the fan-out frames. Level 0's run
  medians drift down 279 → 192 over the five runs as BEAM caches warm.

## Memory per session (100 clients connected, ~1,250 messages in the room)

`mem.sh` against the running node; clients connected via `oracle.ts hold`:

| measure | value |
| --- | --- |
| LiveView session processes | 100 (one per client, `Phoenix.LiveView.Channel`) |
| per-session process memory | mean 320,783 B, median 320,784 B, min 320,776 B, max 320,784 B |
| their total | 32.08 MB |
| BEAM process memory, 100 clients | 60.4 MB |
| BEAM process memory, same room, no clients | 26.6 MB |
| delta per session (auxiliary processes included) | ~338 KB |
| beam RSS, 100 clients | 229–242 MB |
| beam RSS, no clients (fresh room) | 222 MB |

The per-session process is strikingly uniform (±8 bytes across 100 sessions):
one LiveView process per client, ~321 KB each, most of it the rendered page
state and stream of the last ~50 rows. Counting the auxiliary processes the
fan-out touches, ~338 KB per connected member. RSS moves little with 100
clients (222 → 242 MB) because the process heap is the cost, not the binary
cache.

## The user-feel number: 100 users typing every 3 s (k6)

`typing.js`, 100 VUs, each holds one LiveView socket and submits one message
per 3 s through the real `send_message` form event, 30 s of load:

| room at start | own echo: submit → row on own page (median) | other messages: post → row on this VU's page (median) |
| --- | --- | --- |
| ~0 (grew to ~1,000 during the run) | 8.2 s (p90 12.2 s) | 12.2 s (p90 20.5 s) |
| ~1,250 | 5.9 s (p90 9.4 s) | 16.9 s (p90 25.1 s) |

This is the same shape stompbox measured for its own unwindowed app (median
13.3 s, p95 16.3 s at 16 msgs/s offered): the offered rate (33 msgs/s, 100
users) is far above what the fan-out can drain, the backlog grows through the
run, and the per-session render is where the time goes. Each broadcast wakes
all 100 sessions and each session re-renders its transcript page; a session's
own submit waits behind the broadcasts it still has to process. The small
flat oracle numbers above hold only at the low offered rate the oracle uses
(one message at a time); sustained typing collapses into the queue.

A by-observation data point in the same shape: with only 21 sessions connected
(a k6 run where a fresh-database registration burst left 79 of 100 VUs
without a join — see README for the fix), own echo was median 197 ms. Render
cost scales with the session count; the queue is the finding, not a fixed
slow path.

## What the harness measures and what it does not

- The oracle posts one message at a time and waits for full delivery: the
  latency numbers are per-message fan-out under no offered backlog. They are
  the floor.
- The k6 typing run offers 33 msgs/s and shows the backlog regime. The gap
  between the two is tavern's real capacity curve at 100 sessions: somewhere
  between ~4/s (oracle's measured run rate, latency flat) and 33/s (queue
  grows without bound over 30 s).
- Not measured here: multiple channels, presence churn (joins in this harness
  are one burst per level, ~0.3–0.4 s for 100 clients), thread/DM traffic,
  attachments, CPU saturation of the host (the box was shared; see the load
  note).
