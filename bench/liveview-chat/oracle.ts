// Delivery oracle for a LiveView chat room.
//
// N browser-shaped clients join one room the way a browser does (render the
// page, take its CSRF token and session, join the LiveView channel over the
// socket). M tagged messages are posted through the bot API. Every client
// counts the message rows it receives, so the report says whether the server
// *sent* the fan-out, not only whether it accepted the sends.
//
// The harness speaks to the server only by URL and detects a received message
// by a unique token in the message body reaching the client's socket, whatever
// frame shape carries it, so the same oracle can later drive the Quill room.
//
// Two clients exist on purpose (see README.md): k6 alone under-reports at
// high VU counts (it falls behind and reports loss the server did not cause),
// so delivery is counted by this fast Bun client and the latency a user feels
// is measured by the k6 client in typing.js.
//
// Usage:
//   bun oracle.ts        measure: prime each level, run RUNS runs, print a report
//   bun oracle.ts hold   connect CLIENTS clients and hold for HOLD_MS (for the memory probe)
//
// env: BASE_URL, CHANNEL, CLIENTS, MESSAGES, RUNS, LEVELS, BOTS, HOLD_MS

type Client = {
  index: number;
  email: string;
  username: string;
  cookies: Map<string, string>;
  ws?: WebSocket;
  joined: boolean;
  sawFirstDiff: boolean;
  frames: number; // frames received since connect
  seen: Set<string>; // tokens this client received
};

const BASE = process.env.BASE_URL || "http://127.0.0.1:4001";
const CHANNEL = process.env.CHANNEL || "bench";
const CLIENTS = Number(process.env.CLIENTS || 100);
const MESSAGES = Number(process.env.MESSAGES || 50);
const RUNS = Number(process.env.RUNS || 5);
const LEVELS = (process.env.LEVELS || "0,200,500,1000").split(",").map(Number);
const BOTS = Number(process.env.BOTS || Math.ceil(MESSAGES / 8));
const HOLD_MS = Number(process.env.HOLD_MS || 15_000);
const PER_MESSAGE_TIMEOUT_MS = 15_000;

const MODE = process.argv[2] || "run";

// A cookie jar. Tavern's session cookie is rewritten on every render (the
// CSRF token lives inside it), so the jar must take Set-Cookie from every
// response and send the latest value on every request.
type Jar = Map<string, string>;
function jarCookie(jar: Jar) {
  return [...jar.values()].join("; ");
}
function takeCookies(jar: Jar, res: Response) {
  for (const c of res.headers.getSetCookie()) {
    const pair = c.split(";")[0];
    const name = pair.slice(0, pair.indexOf("="));
    jar.set(name, pair);
  }
}

let seq = 0;
const nextToken = () => `qm${Date.now()}-${++seq}`;

async function testCommand(command: string, payload: unknown, jar?: Jar): Promise<unknown> {
  const url = `${BASE}/api/testing/command?command=${command}&payload=${encodeURIComponent(
    JSON.stringify(payload),
  )}`;
  const res = await fetch(url, { headers: jar ? { Cookie: jarCookie(jar) } : {} });
  if (jar) takeCookies(jar, res);
  const body = await res.json();
  if (!res.ok || (body as { error?: unknown }).error) {
    throw new Error(`testCommand ${command} -> ${res.status} ${JSON.stringify(body).slice(0, 300)}`);
  }
  return (body as { data?: unknown }).data ?? body;
}

const sleep = (ms: number) => new Promise((r) => setTimeout(r, ms));

function median(xs: number[]) {
  if (xs.length === 0) return NaN;
  const s = [...xs].sort((a, b) => a - b);
  const mid = Math.floor(s.length / 2);
  return s.length % 2 ? s[mid] : (s[mid - 1] + s[mid]) / 2;
}

const quantiles = (xs: number[], qs: number[]) => {
  const s = [...xs].sort((a, b) => a - b);
  return qs.map((q) => s[Math.min(s.length - 1, Math.floor(q * s.length))]);
};

// ---------------------------------------------------------------------------
// Setup: channel, users, bots, priming
// ---------------------------------------------------------------------------

async function ensureChannel(): Promise<string> {
  const data = (await testCommand("ensure_channel", { slug: CHANNEL })) as {
    channel: { id: string };
  };
  return data.channel.id;
}

async function ensureUser(index: number): Promise<Client> {
  const email = `test_bench_${index}@example.com`;
  const username = `test_bench_${index}`;
  const jar: Jar = new Map();
  const login = await fetch(
    `${BASE}/api/testing/command?command=login&payload=${encodeURIComponent(
      JSON.stringify({ email, username, next: `/?channel=${CHANNEL}` }),
    )}`,
    { redirect: "manual" },
  );
  takeCookies(jar, login);
  if (login.status !== 302) throw new Error(`login failed for ${email}: ${login.status}`);
  // index is 0-based and aligns with the arrivals array; usernames stay 1-based
  return { index: index - 1, email, username, cookies: jar, joined: false, sawFirstDiff: false, frames: 0, seen: new Set() };
}

async function ensureBots(count: number): Promise<Array<{ token: string }>> {
  const bots: Array<{ token: string }> = [];
  const tag = `${Date.now() % 1_000_000}`;
  for (let i = 1; i <= count; i++) {
    const data = (await testCommand("create_bot_with_token", {
      username: `test_bench_bot_${tag}_${i}`,
    })) as { token: string };
    bots.push({ token: data.token });
  }
  return bots;
}

// Priming posts through the test-support member write, rotated across the
// bench users: one author would hit the per-member send limit (10 per 10 s,
// 120 per 5 min) at message 11.
async function prime(users: Client[], count: number, posted: { n: number }) {
  const target = posted.n + count;
  while (posted.n < target) {
    const user = users[posted.n % users.length];
    await testCommand("create_message", {
      channel_slug: CHANNEL,
      username: user.username,
      body: `prime ${posted.n + 1}`,
    });
    posted.n++;
    if (posted.n % 100 === 0) {
      process.stdout.write(`  primed ${posted.n}\r`);
      await sleep(200); // keep every member inside its 10-per-10s window
    }
  }
  process.stdout.write("\n");
}

// ---------------------------------------------------------------------------
// Client connection
// ---------------------------------------------------------------------------

function extractRoot(html: string) {
  return {
    rootId: html.match(/<div id="([^"]+)" data-phx-main/)?.[1],
    session: html.match(/data-phx-session="([^"]+)"/)?.[1],
    staticToken: html.match(/data-phx-static="([^"]+)"/)?.[1],
    csrfToken: html.match(/name="csrf-token" content="([^"]+)"/)?.[1],
  };
}

const wsBase = BASE.replace(/^http/, "ws");

function connect(client: Client): Promise<void> {
  return new Promise<void>((resolve, reject) => {
    const jar = client.cookies;
    void (async () => {
      // The page GET refreshes the session cookie (the CSRF token lives in
      // it), so the WS handshake must send the refreshed jar.
      const page = await fetch(`${BASE}/?channel=${CHANNEL}`, {
        headers: { Cookie: jarCookie(jar) },
      });
      takeCookies(jar, page);
      if (page.status !== 200) throw new Error(`page GET ${page.status} for ${client.email}`);
      const root = extractRoot(await page.text());
      if (!root.rootId || !root.session || !root.staticToken || !root.csrfToken)
        throw new Error(`page missing LiveView root for ${client.email}`);

      const topic = `lv:${root.rootId}`;
      const ws = new WebSocket(
        `${wsBase}/live/websocket?_csrf_token=${encodeURIComponent(root.csrfToken)}&_mounts=0&vsn=2.0.0`,
        { headers: { Cookie: jarCookie(jar) } },
      );
      client.ws = ws;
      let joinedThis = false;

      ws.onmessage = (ev: MessageEvent) => {
        client.frames++;
        const raw = String(ev.data);
        let frame: unknown[];
        try {
          frame = JSON.parse(raw);
        } catch {
          return;
        }
        const event = frame[3] as string;
        if (frame[2] === topic) {
          if (event === "phx_reply") {
            const status = (frame[4] as { status?: string })?.status;
            if (status === "ok" && !joinedThis) {
              joinedThis = true;
              client.joined = true;
              resolve();
            } else if (status === "error" && !joinedThis) {
              reject(new Error(`join rejected for ${client.email}: ${raw.slice(0, 200)}`));
            }
            return;
          }
          if (event === "diff" && joinedThis) client.sawFirstDiff = true;
        }
        // Delivery detection: the unique token of a posted message reaching
        // this client's socket, whatever frame shape carries it.
        for (const token of pendingTokens) {
          if (client.seen.has(token)) continue;
          if (raw.includes(token)) {
            client.seen.add(token);
            const p = pending.get(token);
            if (p) {
              p.arrivals[client.index] = performance.now();
              p.count++;
            }
          }
        }
      };

      ws.onerror = () => {
        if (!joinedThis) reject(new Error(`ws error for ${client.email}`));
      };

      ws.onopen = () => {
        ws.send(
          JSON.stringify([
            "4",
            "4",
            topic,
            "phx_join",
            {
              url: `${BASE}/?channel=${CHANNEL}`,
              params: { _csrf_token: root.csrfToken, _track_static: [], _mounts: 0 },
              session: root.session,
              static: root.staticToken,
              sticky: false,
            },
          ]),
        );
      };

      // Heartbeat keeps the socket through long runs.
      const hb = setInterval(() => {
        if (ws.readyState === ws.OPEN)
          ws.send(JSON.stringify([null, "10", "phoenix", "heartbeat", {}]));
      }, 25_000);
      ws.addEventListener("close", () => clearInterval(hb));
    })().catch(reject);
  });
}

// ---------------------------------------------------------------------------
// Posting and measurement
// ---------------------------------------------------------------------------

const pending = new Map<
  string,
  { postedAt: number; arrivals: Array<number | undefined>; count: number }
>();
let pendingTokens: string[] = [];

// Posts one message through the bot API and waits until every client has
// received it (one message at a time, as a run of isolated measurements).
// The token is registered before the post, so a diff that outruns the POST
// response is still counted.
async function postOne(bot: { token: string }, token: string): Promise<number> {
  const t0 = performance.now();
  pending.set(token, { postedAt: t0, arrivals: new Array(CLIENTS), count: 0 });
  pendingTokens.push(token);
  const res = await fetch(`${BASE}/api/v1/channels/${CHANNEL_ID}/messages`, {
    method: "POST",
    headers: { Authorization: `Bearer ${bot.token}`, "Content-Type": "application/json" },
    body: JSON.stringify({ message: { body: token } }),
  });
  if (res.status !== 201) {
    pendingTokens = pendingTokens.filter((t) => t !== token);
    pending.delete(token);
    throw new Error(`bot post ${res.status}: ${(await res.text()).slice(0, 200)}`);
  }
  const deadline = performance.now() + PER_MESSAGE_TIMEOUT_MS;
  while (performance.now() < deadline) {
    if (pending.get(token)!.count >= CLIENTS) break;
    await sleep(5);
  }
  return t0;
}

type RunStats = {
  run: number;
  deliveredTotal: number;
  fullyDelivered: number;
  perClientMin: number;
  perClientMedian: number;
  perClientMax: number;
  fanoutMedianOfMax: number; // time until the last client has each message, per message, median
  fanoutMedianOfTypical: number; // time until the median client has each message, per message, median
  maxSpread: [number, number]; // min and max of per-message last-client latency
  wallMs: number;
};

async function runOnce(runIdx: number, bots: Array<{ token: string }>, users: Client[]): Promise<RunStats> {
  const tokens: string[] = [];
  const t0 = performance.now();
  for (let m = 0; m < MESSAGES; m++) {
    const token = nextToken();
    tokens.push(token);
    await postOne(bots[m % bots.length], token);
  }
  const wallMs = performance.now() - t0;

  const perMessageMax: number[] = [];
  const perMessageTypical: number[] = [];
  let fullyDelivered = 0;
  for (const token of tokens) {
    const p = pending.get(token)!;
    const arrivals = p.arrivals
      .filter((t): t is number => t !== undefined)
      .map((t) => t - p.postedAt);
    if (arrivals.length === CLIENTS) fullyDelivered++;
    if (arrivals.length > 0) {
      perMessageMax.push(Math.max(...arrivals));
      perMessageTypical.push(median(arrivals));
    }
  }
  const perClient = Array.from({ length: CLIENTS }, (_, i) =>
    tokens.filter((t) => pending.get(t)!.arrivals[i] !== undefined).length,
  );
  pendingTokens = pendingTokens.filter((t) => !tokens.includes(t));

  if (fullyDelivered < MESSAGES) {
    const detail = tokens
      .filter((t) => pending.get(t)!.count < CLIENTS)
      .map((t) => `${t}: got ${pending.get(t)!.count}/${CLIENTS}`);
    const quiet = users.filter((u) => u.frames === 0).map((u) => u.index);
    console.error(
      `    miss detail: ${detail.join("; ")}${quiet.length ? `; no frames: ${quiet.join(",")}` : ""}`,
    );
  }

  return {
    run: runIdx,
    deliveredTotal: perClient.reduce((a, b) => a + b, 0),
    fullyDelivered,
    perClientMin: Math.min(...perClient),
    perClientMedian: median(perClient),
    perClientMax: Math.max(...perClient),
    fanoutMedianOfMax: median(perMessageMax),
    fanoutMedianOfTypical: median(perMessageTypical),
    maxSpread: [Math.min(...perMessageMax), Math.max(...perMessageMax)],
    wallMs,
  };
}

// ---------------------------------------------------------------------------
// Modes
// ---------------------------------------------------------------------------

function closeAll(users: Client[]) {
  for (const u of users) {
    try {
      u.ws?.close();
    } catch {}
  }
}

async function holdMode(users: Client[]) {
  const t0 = Date.now();
  const results = await Promise.allSettled(users.map((u) => connect(u)));
  const ok = results.filter((r) => r.status === "fulfilled").length;
  const failed = results.filter((r) => r.status === "rejected");
  console.log(`joined ${ok}/${users.length} in ${Date.now() - t0} ms`);
  for (const f of failed.slice(0, 3))
    console.error("join failure:", String((f as PromiseRejectedResult).reason));
  await sleep(1500); // let the hydration burst settle
  console.log(`HOLD: ${ok} clients connected; probe memory now (mem.sh). Holding ${HOLD_MS} ms ...`);
  await sleep(HOLD_MS);
  closeAll(users);
}

type LevelStats = {
  target: number;
  actual: number;
  joinMs: number;
  runs: RunStats[];
};

let CHANNEL_ID = "";

async function measure(users: Client[]) {
  const bots = await ensureBots(BOTS);
  const posted = { n: 0 };
  const levels: LevelStats[] = [];

  for (const target of LEVELS) {
    if (posted.n < target) {
      console.log(`priming ${target - posted.n} messages (to ${target}) ...`);
      await prime(users, target - posted.n, posted);
    }
    const actual = posted.n;

    const t0 = Date.now();
    const results = await Promise.allSettled(users.map((u) => connect(u)));
    const joined = results.filter((r) => r.status === "fulfilled").length;
    const joinMs = Date.now() - t0;
    const failed = results.filter((r) => r.status === "rejected");
    for (const f of failed.slice(0, 3))
      console.error("join failure:", String((f as PromiseRejectedResult).reason));
    if (joined < users.length) {
      console.error(`FATAL: only ${joined}/${users.length} clients joined; stopping.`);
      closeAll(users);
      process.exit(1);
    }
    for (const u of users) {
      u.seen.clear();
      u.frames = 0;
    }
    await sleep(1500); // let the join burst's renders settle
    console.log(`level ${target} (${actual} in room): ${joined} clients joined in ${joinMs} ms`);

    const runs: RunStats[] = [];
    for (let r = 1; r <= RUNS; r++) {
      const stats = await runOnce(r, bots, users);
      runs.push(stats);
      console.log(
        `  run ${r}: delivered ${stats.perClientMedian.toFixed(0)}/${MESSAGES} per client ` +
          `(min ${stats.perClientMin}, max ${stats.perClientMax}), fully delivered ${stats.fullyDelivered}/${MESSAGES}, ` +
          `fan-out last-client median ${stats.fanoutMedianOfMax.toFixed(1)} ms ` +
          `(typical ${stats.fanoutMedianOfTypical.toFixed(1)} ms), wall ${stats.wallMs.toFixed(0)} ms`,
      );
      await sleep(500);
    }
    closeAll(users);
    levels.push({ target, actual, joinMs, runs });
  }

  // Final report
  console.log("\n=== report ===");
  console.log(`clients: ${CLIENTS}, messages per run: ${MESSAGES}, runs per level: ${RUNS}`);
  for (const lv of levels) {
    const lastClient = lv.runs.map((r) => r.fanoutMedianOfMax);
    const typical = lv.runs.map((r) => r.fanoutMedianOfTypical);
    const delivered = lv.runs.map((r) => r.perClientMedian);
    console.log(
      `level ${lv.target} (actual ${lv.actual}): ` +
        `fan-out last-client median ${median(lastClient).toFixed(1)} ms ` +
        `[spread ${Math.min(...lastClient).toFixed(1)}–${Math.max(...lastClient).toFixed(1)}], ` +
        `typical ${median(typical).toFixed(1)} ms, ` +
        `delivered/client median ${median(delivered).toFixed(0)}/${MESSAGES} ` +
        `(min across runs ${Math.min(...lv.runs.map((r) => r.perClientMin))}), ` +
        `join ${lv.joinMs} ms`,
    );
  }
}

async function main() {
  console.log(
    `oracle BASE=${BASE} CHANNEL=${CHANNEL} MODE=${MODE} CLIENTS=${CLIENTS} MESSAGES=${MESSAGES} RUNS=${RUNS} LEVELS=${LEVELS}`,
  );
  CHANNEL_ID = await ensureChannel();
  const users: Client[] = [];
  for (let i = 1; i <= CLIENTS; i++) users.push(await ensureUser(i));
  console.log(`set up ${users.length} users, channel ${CHANNEL_ID}`);

  if (MODE === "hold") {
    await holdMode(users);
  } else {
    await measure(users);
    closeAll(users);
  }
}

main().catch((err) => {
  console.error(err);
  process.exit(1);
});
