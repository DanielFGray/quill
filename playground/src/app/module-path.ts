/** The source name without the Quill extension used in emitted module paths. */
export const moduleStem = (file: string): string => file.replace(/\.quill(?:\.md)?$/, "");
