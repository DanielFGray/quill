import { micromark } from "micromark";

// Renders an example's README Markdown to HTML. micromark escapes raw HTML by
// default, so prose such as `<script>` becomes text and never an element.
export const renderReadme = (markdown: string): string => rewriteLinks(micromark(markdown));

// Absolute links open in a new tab; anything else (relative paths, `mailto:`,
// `javascript:`) stays plain content with the anchor dropped, so no link can
// reach a page-relative or script URL. Reinserting `href` is exact: micromark
// percent-encodes `"` inside the attribute, so the match cannot break out of it.
const rewriteLinks = (html: string): string =>
  html.replace(
    /<a href="([^"]*)"((?: title="[^"]*")?)>([\s\S]*?)<\/a>/g,
    (_match: string, href: string, title: string, text: string) =>
      /^https?:\/\//i.test(href)
        ? `<a href="${href}"${title} target="_blank" rel="noopener noreferrer">${text}</a>`
        : text,
  );
