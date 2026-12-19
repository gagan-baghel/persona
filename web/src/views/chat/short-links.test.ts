// @vitest-environment jsdom
import { describe, expect, it } from "vitest";
import { bareLinkParts, shortenBareLinks, shortLinkLabel } from "./short-links";

describe("short links", () => {
  it("labels a long address by its host and last path segment", () => {
    expect(shortLinkLabel("https://www.example.com/a/b/report?x=1")).toBe("example.com/…/report");
    expect(shortLinkLabel("https://example.com/report")).toBe("example.com/report");
    expect(shortLinkLabel("https://example.com/")).toBe("example.com");
    expect(shortLinkLabel("https://example.com/runs/agy-11111111-2222-3333-4444-555555555555")).toBe("example.com/…/agy-11111111-2222-3333-…");
    // another port is another site on that host; the scheme's own port is left out
    expect(shortLinkLabel("http://example.test:18181/a/b/report")).toBe("example.test:18181/…/report");
    expect(shortLinkLabel("https://example.com:443/report")).toBe("example.com/report");
  });

  it("splits a plain text into its words and its bare addresses, with the chat's boundary", () => {
    expect(bareLinkParts("Open it: http://example.test:18181/ ). Or https://example.com/a.")).toEqual([
      { text: "Open it: " }, { text: "http://example.test:18181/", url: "http://example.test:18181/" },
      { text: " ). Or " }, { text: "https://example.com/a", url: "https://example.com/a" }, { text: "." }]);
    // full-width brackets and colon, as a sentence in Chinese has them around an address: any non-ASCII character ends it
    expect(bareLinkParts("（see：https://example.com/x）")).toEqual([
      { text: "（see：" }, { text: "https://example.com/x", url: "https://example.com/x" }, { text: "）" }]);
    expect(bareLinkParts("no address, javascript:alert(1)")).toEqual([{ text: "no address, javascript:alert(1)" }]);
  });

  it("links bare web addresses outside code and leaves Persona pages, links and code alone", () => {
    const own = `${location.origin}/todos?id=todo_example`;
    const md = "See https://example.com/a/b/run-42. And [named](https://example.com/x) `https://example.com/code` " + own;
    expect(shortenBareLinks(md)).toBe(
      "See [example.com/…/run-42](<https://example.com/a/b/run-42>). And [named](https://example.com/x) `https://example.com/code` " + own);
  });
});
