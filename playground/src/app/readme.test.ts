import { describe, expect, it } from "vitest";
import { renderReadme } from "./readme";

describe("renderReadme", () => {
  it("escapes raw HTML instead of producing elements", () => {
    const html = renderReadme('# Title\n\n<script>alert("x")</script>\n');
    expect(html).toContain("<h1>Title</h1>");
    expect(html).not.toContain("<script");
    expect(html).toContain("&lt;script&gt;");
  });

  it("opens absolute links in a new tab", () => {
    const html = renderReadme("[docs](https://example.com/guide)\n");
    expect(html).toContain(
      '<a href="https://example.com/guide" target="_blank" rel="noopener noreferrer">docs</a>',
    );
  });

  it("leaves relative links as plain text", () => {
    const html = renderReadme("[guide](./guide.md)\n");
    expect(html).not.toContain("<a");
    expect(html).toContain("guide");
  });

  it("applies the link policy to a titled link and to an uppercase scheme", () => {
    const titled = renderReadme('[web](https://example.com "tip")\n');
    expect(titled).toContain('target="_blank" rel="noopener noreferrer"');
    expect(renderReadme('[guide](./guide.md "tip")\n')).not.toContain("<a");
    expect(renderReadme("[web](HTTPS://example.com)\n")).toContain('rel="noopener noreferrer"');
  });
});
