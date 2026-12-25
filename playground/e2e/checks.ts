// One module for proving an example: opening its session, running it, and
// asserting every check kind for either runner. The examples suite runs it
// over examples/*/example.ts; the fixture suites call it with their fixture
// definition. A new example needs no spec edit: its checks already speak this
// language, including probes of a drawing example's frame.
import { expect, test, type Page } from "@playwright/test";
import { Effect } from "effect";
import { PNG } from "pngjs";
import { encodeSession, type Session } from "../src/app/session";
import type { ExampleCheck, ExampleDefinition } from "../src/examples/define";
import { checkProbes } from "../src/examples/probes";

/**
 * Skips the calling test when this browser cannot give the WebGL program the
 * context it asks for: webgl2 with the attributes in examples/webgl/main.quill
 * and at least 8 stencil bits. A headless or GPU-less browser returns no
 * context at all, and the program then correctly reports NoContext and ends,
 * so there is no animation left to assert on. The probe is the browser's own
 * answer, not its name: where WebGL exists the test runs and asserts as
 * before.
 */
export const skipWithoutWebgl = async (page: Page): Promise<void> => {
  const unavailable = await page.evaluate((): string | null => {
    const gl = document.createElement("canvas").getContext("webgl2", {
      alpha: false,
      depth: true,
      stencil: true,
      antialias: true,
      powerPreference: "high-performance",
      preserveDrawingBuffer: false,
    });
    if (gl === null) return "no webgl2 context in this browser (headless or GPU-less)";
    const stencilBits = Number(gl.getParameter(gl.STENCIL_BITS));
    gl.getExtension("WEBGL_lose_context")?.loseContext();
    return stencilBits >= 8
      ? null
      : `webgl2 context has ${stencilBits} stencil bits, the program needs at least 8`;
  });
  test.skip(unavailable !== null, unavailable ?? undefined);
};

/** Opens a session hash built from fixture files, the route fixtures take. */
export const openFixture = async (page: Page, session: Session): Promise<void> => {
  const hash = await Effect.runPromise(encodeSession(session));
  await page.goto(`/#${hash}`);
};

export const checkExample = async (
  page: Page,
  definition: ExampleDefinition,
  open: () => Promise<void>,
): Promise<void> => {
  const consoleErrors: Array<string> = [];
  page.on("console", (message) => {
    if (message.type() === "error") consoleErrors.push(message.text());
  });
  page.on("pageerror", (error) => consoleErrors.push(error.message));

  await open();
  const run = () => runExample(page);

  const rejection = definition.checks.find(
    (check): check is Extract<ExampleCheck, { readonly kind: "rejected" }> =>
      check.kind === "rejected",
  );
  if (rejection !== undefined) {
    await expect(
      page
        .getByRole("list", { name: "Compile diagnostics" })
        .getByText(new RegExp(`^${rejection.code}`)),
    ).toBeVisible();
    await expect(page.getByRole("button", { name: "Run" })).toBeDisabled();
  } else {
    await run();
    if (definition.draws === true) await page.waitForTimeout(100);
    await assertChecks(page, definition.checks);
    if (
      definition.draws === true &&
      (await page.getByRole("button", { name: "Stop" }).count()) > 0
    ) {
      await page.getByRole("button", { name: "Stop" }).click();
      await expect(page.getByRole("heading", { name: /was interrupted/ })).toBeVisible();
    }
  }

  if (definition.test !== undefined) await definition.test({ page, run });
  expect(consoleErrors).toEqual([]);
};

const terminalStatus =
  /succeeded|failed with a typed error|died with a defect|was interrupted|timed out|Worker crashed/;

// A drawing program can run on past this check (a WebGL animation does), and a short one can
// finish before the check looks, so the check accepts either state: the run's report, or the
// Running label while it is still going. Only the report is final; checkExample asserts it.
const runExample = async (page: Page): Promise<void> => {
  await expect(page.getByRole("button", { name: "Run" })).toBeEnabled();
  await page.getByRole("button", { name: "Run" }).click();
  if ((await page.locator('iframe[title="Program canvas"]').count()) > 0) {
    await expect(
      page.getByRole("heading", { name: terminalStatus }).or(page.getByText("Running…")),
    ).toBeVisible();
    return;
  }
  await expect(page.getByRole("heading", { name: terminalStatus })).toBeVisible();
};

const assertChecks = async (page: Page, checks: ReadonlyArray<ExampleCheck>): Promise<void> => {
  const output = page.getByRole("region", { name: "Run output" });
  for (const check of checks) {
    if (check.kind === "outcome") {
      const headline = {
        success: "succeeded",
        fail: "failed with a typed error",
        die: "died with a defect",
        interrupt: "was interrupted",
      }[check.exit];
      await expect(output.getByRole("heading", { name: new RegExp(headline) })).toBeVisible();
      if (check.printed !== undefined) {
        await expect(page.getByRole("region", { name: "Printed output" })).toHaveText(
          check.printed.join("\n"),
        );
      }
    } else if (check.kind === "trace") {
      const timeline = await output.innerText();
      let previous = -1;
      for (const call of check.calls) {
        const position = timeline.indexOf(`${call.label}.${call.fn}(`, previous + 1);
        expect(position).toBeGreaterThan(previous);
        previous = position;
      }
    } else if (check.kind === "probe") {
      let results = [] as ReturnType<typeof checkProbes>;
      await expect
        .poll(async () => {
          const shot = await page.locator('iframe[title="Program canvas"]').screenshot();
          const png = PNG.sync.read(shot);
          results = checkProbes(
            { width: png.width, height: png.height, data: [...png.data] },
            check.probes,
          );
          return results.every((result) => result.ok);
        })
        .toBe(true);
      expect(results.filter((result) => !result.ok)).toEqual([]);
      expect(results.map((result) => result.name)).toEqual(check.probes.map((probe) => probe.name));
    }
  }
};
