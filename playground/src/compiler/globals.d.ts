// Go's wasm_exec.js defines `Go`, and cmd/quill-wasm registers `quillCompile`.
declare class Go {
  readonly importObject: WebAssembly.Imports;
  run(instance: WebAssembly.Instance): Promise<void>;
}

declare var quillCompile: ((inputJSON: string) => string) | undefined;

declare module "virtual:quill-wasm" {
  /** The URL of quill.wasm. Importing the module also defines `Go`. */
  const url: string;
  export default url;
}
