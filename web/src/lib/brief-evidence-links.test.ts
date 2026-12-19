// @vitest-environment jsdom
import { describe, expect, it } from "vitest";
import { askRow, briefRow, briefBody } from "./brief-rows";

describe("brief evidence links (#22595)", () => {
  it("preserves each labelled ask link in a locally projected verification row", () => {
    const links = [{ label: "Preview", url: "https://example.com/preview" }, { label: "Report", url: "https://example.com/report" }];
    const row = askRow({ id: "demo", title: "Review the plan" }, { verdict: "Ready", asked_at: "2026-11-28T08:00:00Z", link: "https://example.com/legacy", links });
    expect(row.links).toEqual(links);
    expect(row.evidence_link).toBe("https://example.com/legacy");
    expect(briefRow(row)?.links).toEqual(links);
  });
  it("drops malformed structured evidence entries while preserving valid siblings", () => {
    const valid = { label: "Preview", url: "https://example.com/preview" };
    expect(briefRow({ id: "demo", links: [null, "bad", { label: 12, url: "bad" }, valid] })?.links).toEqual([valid]);
  });
});

it("retains both canonical links from a serialized stored briefing", () => {
  const wire = JSON.parse('{"id":"feed-review","kind":"brief","at":"2026-12-04T08:00:00Z","body":{"accept":[{"id":"demo","title":"Review changes","waited_s":0,"links":[{"label":"Search change","url":"https://example.com/search"},{"label":"API change","url":"https://example.com/api"}]}]}}');
  const decoded = briefBody(wire);
  expect(decoded?.accept[0].links).toEqual(wire.body.accept[0].links);
  expect(decoded?.accept[0].links).toHaveLength(2);
});
it("preserves a stored old single evidence URL without inventing a list", () => {
  const decoded = briefRow({ id: "legacy", evidence_link: "https://example.com/legacy" });
  expect(decoded?.evidence_link).toBe("https://example.com/legacy");
  expect(decoded?.links).toBeUndefined();
});
