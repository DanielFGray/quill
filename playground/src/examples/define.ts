export type ExitKind = "success" | "fail" | "die" | "interrupt";

export type ExampleCheck =
  | { readonly kind: "outcome"; readonly exit: ExitKind; readonly printed?: ReadonlyArray<string> }
  | { readonly kind: "rejected"; readonly code: string }
  | {
      readonly kind: "trace";
      readonly calls: ReadonlyArray<{ readonly label: string; readonly fn: string }>;
    };

export interface ExampleLocator {
  click(): Promise<void>;
  fill(value: string): Promise<void>;
  press(value: string): Promise<void>;
  selectOption(value: string): Promise<void>;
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
