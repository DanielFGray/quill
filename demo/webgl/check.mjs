import { createServer } from "node:http";
import { spawn } from "node:child_process";
import { readFile, rm } from "node:fs/promises";
import { fileURLToPath } from "node:url";
import { dirname, extname, resolve, sep } from "node:path";

const demoDir = dirname(fileURLToPath(import.meta.url));
const repoRoot = resolve(demoDir, "../..");
const chromium = process.env.CHROMIUM ?? "/usr/bin/chromium";
const profile = `/tmp/quill-webgl-chromium-${process.pid}`;
const types = {
  ".html": "text/html; charset=utf-8",
  ".js": "text/javascript; charset=utf-8",
  ".map": "application/json; charset=utf-8",
};
const server = createServer(async (request, response) => {
  const path = decodeURIComponent(new URL(request.url, "http://localhost").pathname);
  const file = resolve(repoRoot, `.${path}`);
  if (file !== repoRoot && !file.startsWith(`${repoRoot}${sep}`)) {
    response.writeHead(403).end("forbidden");
    return;
  }
  try {
    const contents = await readFile(file);
    response.writeHead(200, { "content-type": types[extname(file)] ?? "application/octet-stream" });
    response.end(contents);
  } catch {
    response.writeHead(404).end("not found");
  }
});

function capture(command, args, options = {}) {
  return new Promise((resolveCapture, reject) => {
    const { timeout = 30000, ...spawnOptions } = options;
    const child = spawn(command, args, { ...spawnOptions, stdio: ["ignore", "pipe", "pipe"] });
    let stdout = "";
    let stderr = "";
    const timer = setTimeout(() => child.kill("SIGKILL"), timeout);
    child.stdout.setEncoding("utf8").on("data", (part) => { stdout += part; });
    child.stderr.setEncoding("utf8").on("data", (part) => { stderr += part; });
    child.on("error", reject);
    child.on("exit", (code) => {
      clearTimeout(timer);
      if (code !== 0) reject(new Error(`${command} exited ${code}\n${stderr}`));
      else resolveCapture({ stdout, stderr });
    });
  });
}

try {
  await new Promise((resolveListen, rejectListen) => {
    server.once("error", rejectListen);
    server.listen(0, "127.0.0.1", resolveListen);
  });
  const address = server.address();
  const url = `http://127.0.0.1:${address.port}/demo/webgl/index.html`;
  const { stdout } = await capture(chromium, [
    "--headless=new",
    "--no-sandbox",
    "--disable-dev-shm-usage",
    "--enable-unsafe-swiftshader",
    "--use-gl=angle",
    "--use-angle=swiftshader",
    `--user-data-dir=${profile}`,
    "--virtual-time-budget=10000",
    "--dump-dom",
    url,
  ], { cwd: repoRoot, timeout: 30000 });

  const match = stdout.match(/data-check="([^"]+)" data-result="([^"]*)"/);
  if (!match) throw new Error("browser did not publish its check result\n" + stdout.slice(-1500));
  const result = JSON.parse(decodeURIComponent(match[2]));
  if (match[1] !== "pass"
      || result.frameRequests !== 4
      || result.frameCallbacks !== 4
      || result.drawsAtSettlement !== 3
      || result.drawCalls !== 3
      || result.lateCallbacks !== 1
      || result.lateDrawCalls !== 0
      || result.drawPixel?.[1] <= 150
      || result.runState !== "settled"
      || result.consoleErrors.length !== 0) {
    throw new Error(`browser check failed: ${JSON.stringify(result)}`);
  }
  process.stdout.write(`${JSON.stringify(result)}\n`);
} finally {
  if (server.listening) server.close();
  await rm(profile, { recursive: true, force: true });
}
