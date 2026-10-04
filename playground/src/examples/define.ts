export type ExitKind = "success" | "fail" | "die" | "interrupt";

export interface Probe {
  readonly name: string;
  readonly x: number;
  readonly y: number;
  readonly rgba: readonly [number, number, number, number];
  /** The largest accepted per-channel difference. */
  readonly tolerance: number;
}

export type ExampleCheck =
  | { readonly kind: "outcome"; readonly exit: ExitKind; readonly printed?: ReadonlyArray<string> }
  | { readonly kind: "rejected"; readonly code: string }
  | {
      readonly kind: "trace";
      readonly calls: ReadonlyArray<{ readonly label: string; readonly fn: string }>;
    }
  | { readonly kind: "probe"; readonly probes: ReadonlyArray<Probe> };

export interface ExampleLocator {
  click(): Promise<void>;
  fill(value: string): Promise<void>;
  press(value: string): Promise<void>;
  /** The harness promises nothing about the selection result. */
  selectOption(value: string): Promise<unknown>;
  innerText(): Promise<string>;
}

export interface ExamplePage {
  getByRole(role: string, options?: { readonly name?: string }): ExampleLocator;
  getByText(text: string, options?: { readonly exact?: boolean }): ExampleLocator;
}

export interface ExampleDefinition {
  readonly title: string;
  readonly summary: string;
  readonly order: number;
  readonly draws?: boolean;
  readonly checks: ReadonlyArray<ExampleCheck>;
  readonly test?: (ctx: {
    readonly page: ExamplePage;
    readonly run: () => Promise<void>;
  }) => Promise<void>;
}

export const defineExample = <const T extends ExampleDefinition>(example: T): T => example;

export const outcome = (check: {
  readonly exit: ExitKind;
  readonly printed?: ReadonlyArray<string>;
}): ExampleCheck => ({ kind: "outcome", ...check });

export const rejected = (check: { readonly code: string }): ExampleCheck => ({
  kind: "rejected",
  ...check,
});

export const trace = (
  calls: ReadonlyArray<{ readonly label: string; readonly fn: string }>,
): ExampleCheck => ({ kind: "trace", calls });

export const probes = (checks: ReadonlyArray<Probe>): ExampleCheck => ({
  kind: "probe",
  probes: checks,
});
