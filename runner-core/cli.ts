import { execFileSync } from "node:child_process";
import { mkdtempSync, readFileSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import { basename, join, resolve } from "node:path";
import { fileURLToPath, pathToFileURL } from "node:url";
import { execute } from "./execute";
import type { TimelineEvent } from "./protocol";
import { exitText, timelineText } from "./timeline-text";

const root = fileURLToPath(new URL("../", import.meta.url));
const input = process.argv[2];

if (input === undefined) {
  console.error("usage: bun runner-core/cli.ts <entry.quill>");
  process.exitCode = 2;
} else {
  const output = mkdtempSync(join(tmpdir(), "quill-runner-"));
  try {
    const source = resolve(input);
    const runtimePath = join(root, "runtime/js/index.js");
    execFileSync(
      "go",
      [
        "run",
        "./cmd/quill",
        "build",
        "-runtime",
        pathToFileURL(runtimePath).href,
        "-o",
        output,
        source,
      ],
      {
        cwd: root,
        env: { ...process.env, GOCACHE: join(tmpdir(), "quill-go-cache") },
        stdio: "inherit",
      },
    );

    const modulePath = join(output, basename(source).replace(/\.quill$/, ".js"));
    const hostSource = readFileSync(join(root, "examples/services/host.js"), "utf8");
    const events: Array<TimelineEvent> = [];
    const result = await execute(
      {
        entryUrl: pathToFileURL(modulePath).href,
        runtimeUrl: pathToFileURL(runtimePath).href,
        hostSource,
        binding: "main",
      },
      (event) => events.push(event),
    );
    if (result.kind === "loadFailed") {
      const at =
        result.site === undefined
          ? ""
          : ` (at ${result.site.module}:${result.site.line + 1}:${result.site.column + 1})`;
      console.error(`${result.what}: ${result.message}${at}`);
      process.exitCode = 1;
    } else {
      console.log(timelineText(events));
      console.log(exitText(result.exit));
      if (result.exit.kind === "failure") process.exitCode = 1;
    }
  } finally {
    rmSync(output, { recursive: true, force: true });
  }
}
