// The user-visible number: N browser-shaped clients typing in one room.
//
// Each VU follows the browser path once, holds its LiveView socket, and
// submits its own message every EVERY ms through the real form event. It
// measures:
//   - own_echo: submit → the row appears on the sender's own page
//   - fanout:   a message posted by anyone → it appears on this VU's page,
//               measured from a timestamp embedded in the message body
//
// k6 reports what a user feels; it is not a delivery oracle. At high VU
// counts k6 can fall behind and report loss the server did not cause —
// delivered/expected counts come from oracle.ts, not from here.
//
// Usage:
//   k6 run -e BASE_URL=http://127.0.0.1:4001 -e CHANNEL=bench typing.js
//
// env: BASE_URL, CHANNEL, VUS (100), EVERY_MS (3000), DURATION (30s)

import http from "k6/http";
import ws from "k6/ws";
import { check, sleep } from "k6";
import { Trend, Counter } from "k6/metrics";

const BASE_URL = __ENV.BASE_URL || "http://127.0.0.1:4001";
const CHANNEL = __ENV.CHANNEL || "bench";
const VUS = Number(__ENV.VUS || 100);
const EVERY_MS = Number(__ENV.EVERY_MS || 3000);
const DURATION_MS = Number(__ENV.DURATION || 30_000);

const ownEcho = new Trend("own_echo_ms", true);
const fanout = new Trend("fanout_ms", true);
const diffsSeen = new Counter("diffs_seen");
const joinsOk = new Counter("joins_ok");

export const options = {
  scenarios: {
    typing: {
      // one browser session per VU: it joins once and holds the socket for
      // DURATION_MS, so no rejoin storms pollute the typing latency
      executor: "per-vu-iterations",
      vus: VUS,
      iterations: 1,
      maxDuration: `${Math.ceil((DURATION_MS / 1000) * 2 + 30)}s`,
      gracefulStop: "5s",
    },
  },
};

function extractRoot(html) {
  return {
    rootId: html.match(/<div id="([^"]+)" data-phx-main/)?.[1],
    session: html.match(/data-phx-session="([^"]+)"/)?.[1],
    staticToken: html.match(/data-phx-static="([^"]+)"/)?.[1],
    csrfToken: html.match(/name="csrf-token" content="([^"]+)"/)?.[1],
  };
}

function buildFormValue(body) {
  // The same metadata the composer sends (tavern's k6/09 script).
  const metadata = {
    composer: "tiptap",
    entities: [],
    document: { type: "doc", content: [{ type: "paragraph" }] },
  };
  return `message%5Bbody%5D=${encodeURIComponent(body)}&message%5Bmetadata%5D=${encodeURIComponent(
    JSON.stringify(metadata),
  )}`;
}

export default function () {
  const vu = __VU;
  const email = `test_bench_${vu}@example.com`;
  const jar = new http.CookieJar();

  // The room is created on demand (the harness may follow a database reset).
  if (vu === 1) {
    const ensure = http.get(
      `${BASE_URL}/api/testing/command?command=ensure_channel&payload=${encodeURIComponent(
        JSON.stringify({ slug: CHANNEL }),
      )}`,
    );
    check(ensure, { "channel ensured": (r) => r.status === 200 });
  }
  // login (test-support; it bypasses the login rate limiter) and render the page
  const login = http.get(
    `${BASE_URL}/api/testing/command?command=login&payload=${encodeURIComponent(
      JSON.stringify({ email, username: `test_bench_${vu}`, next: `/?channel=${CHANNEL}` }),
    )}`,
    { jar, redirects: 0 },
  );
  check(login, { "login ok": (r) => r.status === 302 });
  if (login.status !== 302) return;

  const page = http.get(`${BASE_URL}/?channel=${CHANNEL}`, { jar });
  check(page, { "page ok": (r) => r.status === 200 });
  const root = extractRoot(page.body);
  if (!(root.rootId && root.session && root.staticToken && root.csrfToken)) {
    console.error(`VU ${vu}: no LiveView root`);
    return;
  }

  const topic = `lv:${root.rootId}`;
  const host = BASE_URL.replace(/^https?:\/\//, "");
  const proto = BASE_URL.startsWith("https") ? "wss" : "ws";
  const cookies = jar.cookiesForURL(BASE_URL);
  const cookieHeader = Object.entries(cookies)
    .map(([name, values]) => `${name}=${values[0]}`)
    .join("; ");

  ws.connect(
    `${proto}://${host}/live/websocket?_csrf_token=${encodeURIComponent(
      root.csrfToken,
    )}&_mounts=0&vsn=2.0.0`,
    { headers: { Cookie: cookieHeader } },
    (socket) => {
      let joined = false;
      const pendingOwn = []; // [{token, sentAt}]
      const seenTs = new Set();

      const submit = () => {
        const ts = Date.now();
        const token = `k6${vu}-${ts}`;
        pendingOwn.push({ token, sentAt: ts });
        socket.send(
          JSON.stringify([
            "4",
            String(20 + ts % 1000),
            topic,
            "event",
            {
              type: "form",
              event: "send_message",
              value: buildFormValue(`vu${vu} ts=${ts} ${token}`),
              meta: {},
            },
          ]),
        );
      };

      socket.on("open", () => {
        socket.send(
          JSON.stringify([
            "4",
            "4",
            topic,
            "phx_join",
            {
              url: `${BASE_URL}/?channel=${CHANNEL}`,
              params: {
                _csrf_token: root.csrfToken,
                _track_static: [`${BASE_URL}/assets/css/app.css`, `${BASE_URL}/assets/js/app.js`],
                _mounts: 0,
                _mount_attempts: 0,
              },
              session: root.session,
              static: root.staticToken,
              sticky: false,
            },
          ]),
        );
      });

      socket.on("message", (raw) => {
        let msg;
        try {
          msg = JSON.parse(raw);
        } catch {
          return;
        }
        const event = msg[3];
        if (msg[2] === topic && event === "phx_reply") {
          if (msg[4] && msg[4].status === "ok" && !joined) {
            joined = true;
            joinsOk.add(1);
            const pace = () => {
              if (!joined) return;
              submit();
              socket.setTimeout(pace, EVERY_MS);
            };
            socket.setTimeout(pace, EVERY_MS);
            const hb = () => {
              if (!joined) return;
              socket.send(JSON.stringify([null, "10", "phoenix", "heartbeat", {}]));
              socket.setTimeout(hb, 25_000);
            };
            socket.setTimeout(hb, 25_000);
          }
          // event acks fall through to the echo scan: the sender's own row
          // arrives inside the reply payload
        }
        if (joined && (event === "diff" || event === "phx_reply")) {
          if (event === "diff") diffsSeen.add(1);
          // own echo: our row also arrives inside the event's own phx_reply
          // payload, not only in a broadcast diff
          const ownFrame = pendingOwn.some((p) => raw.includes(p.token));
          if (ownFrame) {
            // our row is in this frame: own echo only, so our own message is
            // never double-counted as fan-out
            for (let i = pendingOwn.length - 1; i >= 0; i--) {
              if (raw.includes(pendingOwn[i].token)) {
                ownEcho.add(Date.now() - pendingOwn[i].sentAt);
                pendingOwn.splice(i, 1);
              }
            }
          } else if (event === "diff") {
            // other clients' messages: first time this VU sees a body timestamp
            const re = /ts=(\d{13})/g;
            let match;
            const now = Date.now();
            while ((match = re.exec(raw)) !== null) {
              const ts = Number(match[1]);
              if (!seenTs.has(ts) && now - ts < 60_000) {
                seenTs.add(ts);
                fanout.add(now - ts);
              }
            }
          }
        }
      });

      socket.setTimeout(() => socket.close(), DURATION_MS);
    },
  );

  sleep(1);
}
