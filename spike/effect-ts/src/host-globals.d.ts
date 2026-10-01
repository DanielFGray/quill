/**
 * Ambient declarations for the two Node globals this spike touches.
 *
 * The reference checkout of Effect has no `node_modules`, so `@types/node` is not
 * reachable and no manifest is being added to the repository to measure it. The
 * browser globals (`fetch`, `document`, `console`) come from `lib.dom`, which is
 * the real thing rather than a stand-in.
 */

declare const process: {
  readonly argv: ReadonlyArray<string>
  readonly stdout: { write(s: string): boolean }
  readonly stderr: { write(s: string): boolean }
  exitCode: number
}

declare module "node:fs/promises" {
  export function readFile(path: string, encoding: "utf8"): Promise<string>
}