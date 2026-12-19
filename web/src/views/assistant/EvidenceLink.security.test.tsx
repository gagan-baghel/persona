// @vitest-environment jsdom
import { renderToStaticMarkup } from "react-dom/server";
import { afterEach, describe, expect, it, vi } from "vitest";

const hubHandlers = vi.hoisted(() => new Map<string, (msg: Record<string, unknown>) => void>());

vi.mock("../../lib/store", () => ({
  getSession: () => undefined,
  getState: () => ({ features: [] }),
  hubHas: () => false,
  larkOn: () => false,
  onHubEvent: (type: string, handler: (msg: Record<string, unknown>) => void) => {
    hubHandlers.set(type, handler);
    return () => {
      if (hubHandlers.get(type) === handler) hubHandlers.delete(type);
    };
  },
}));

import { EvidenceLink, EvidenceLinks } from "./EvidenceLink";

function emitHello(msg: Record<string, unknown>) {
  hubHandlers.get("hello")?.(msg);
}

afterEach(() => {
  emitHello({ public_url: "", endpoints: [], mesh: { hubs: [] } });
  vi.unstubAllGlobals();
});

describe("EvidenceLink URL validation", () => {
  it("renders valid PR/MR and external links", () => {
    const pr = renderToStaticMarkup(<EvidenceLink todoId="t1" link="https://github.com/org/repo/pull/12" />);
    expect(pr).toContain('href="https://github.com/org/repo/pull/12"');
    expect(pr).toContain("PR #12");
    expect(pr).toContain('rel="noopener noreferrer"');
  });

  it("rewrites same-port loopback hub links to relative in-app links when browsing via remote IP, leaving other ports external", () => {
    vi.stubGlobal("location", { origin: "http://192.0.2.50:18660", href: "http://192.0.2.50:18660/persona", pathname: "/persona", search: "" });
    const subagent = renderToStaticMarkup(<EvidenceLink todoId="t1" link="http://127.0.0.1:18660/s/m1/child-1" />);
    expect(subagent).toContain('data-decision-link="internal"');
    expect(subagent).toContain('href="/s/m1/child-1"');
    expect(subagent).not.toContain("127.0.0.1");

    const otherPort = renderToStaticMarkup(<EvidenceLink todoId="t1" link="http://127.0.0.1:5173/s/m1/child-1" />);
    expect(otherPort).toContain('data-decision-link="external"');
    expect(otherPort).toContain('href="http://127.0.0.1:5173/s/m1/child-1"');
  });

  it("drops links with credentials, backslash authority confusion, single-slash paths, or non-http schemes", () => {
    for (const bad of [
      "https://user:pass@example.com/org/repo/pull/12",
      "https://evil.example\\@example.com/org/repo/pull/12",
      "https:/org/repo/pull/12",
      "javascript:alert(1)",
      "https://example.com/\nfoo",
    ]) {
      expect(renderToStaticMarkup(<EvidenceLink todoId="t1" link={bad} />), bad).toBe("");
    }
  });
});


describe("structured decision evidence (#22595)", () => {
  it("renders each labelled URL and filters unsafe and self links independently", () => {
    const ask = { link: "https://example.com/legacy", links: [
      { label: "Preview", url: "https://example.com/preview" },
      { label: "Change", url: "https://github.com/org/repo/pull/12" },
      { label: "Unsafe", url: "javascript:alert(1)" },
      { label: "Credentials", url: "https://user:pass@example.com/" },
      { label: "Self", url: "https://example.com/todos/t1" },
    ] };
    const host = document.createElement("div");
    host.innerHTML = renderToStaticMarkup(<EvidenceLinks ask={ask} todoId="t1" />);
    expect([...host.querySelectorAll("a")].map(a => [a.textContent, a.getAttribute("href")])).toEqual([
      ["Preview", "https://example.com/preview"], ["Change", "https://github.com/org/repo/pull/12"],
    ]);
    for (const anchor of host.querySelectorAll("a")) {
      expect(anchor.target).toBe("_blank");
      expect(anchor.rel).toBe("noopener noreferrer");
      expect(anchor.getAttribute("aria-label")).toContain(anchor.textContent);
    }
  });
  it("preserves the legacy URL with absent or empty structured evidence", () => {
    for (const links of [undefined, []]) {
      const ask = { link: "https://github.com/org/repo/pull/12", links };
      expect(renderToStaticMarkup(<EvidenceLinks ask={ask} todoId="t1" />)).toContain("PR #12");
    }
  });

  it("replaces a server host-only fallback label with the PR/Issue reference (#33262)", () => {
    const issue = renderToStaticMarkup(
      <EvidenceLink todoId="t1" label="github.com" link="https://github.com/nwverse/persona/issues/33237" />,
    );
    expect(issue).toContain("Issue #33237");
    expect(issue).not.toContain(">github.com<");
    expect(issue).toContain('href="https://github.com/nwverse/persona/issues/33237"');

    const pr = renderToStaticMarkup(
      <EvidenceLink todoId="t1" label="GitHub.COM" link="https://github.com/org/repo/pull/33262" />,
    );
    expect(pr).toContain("PR #33262");
    expect(pr).not.toContain(">GitHub.COM<");

    const mr = renderToStaticMarkup(
      <EvidenceLink todoId="t1" label="gitlab.example.com" link="https://gitlab.example.com/org/repo/-/merge_requests/7" />,
    );
    expect(mr).toContain("MR !7");
  });

  it("keeps a genuine custom label and a host fallback on a non-reference URL", () => {
    const custom = renderToStaticMarkup(
      <EvidenceLink todoId="t1" label="Tracking issue" link="https://github.com/nwverse/persona/issues/33237" />,
    );
    expect(custom).toContain("Tracking issue");
    expect(custom).not.toContain("Issue #33237");

    const plain = renderToStaticMarkup(
      <EvidenceLink todoId="t1" label="example.com" link="https://example.com/preview" />,
    );
    expect(plain).toContain("example.com");
  });
});

describe("task report links (#32747, #33237)", () => {
  it("opens a minted /report link on an advertised hub address as an in-app route", () => {
    vi.stubGlobal("location", { origin: "http://192.0.2.50:18660", href: "http://192.0.2.50:18660/persona", pathname: "/persona", search: "" });
    emitHello({ public_url: "https://hub.example.com", endpoints: [], mesh: { hubs: [] } });
    const html = renderToStaticMarkup(
      <EvidenceLink todoId="t1" label="Full audit" link="https://hub.example.com/report/t1/rpt_abc123" />,
    );
    expect(html).toContain('data-decision-link="internal"');
    expect(html).toContain('href="/report/t1/rpt_abc123"');
    expect(html).not.toContain("hub.example.com");
    expect(html).toContain("Full audit");
  });

  it("rewrites a same-origin /report link without an explicit hello address", () => {
    vi.stubGlobal("location", { origin: "http://192.0.2.50:18660", href: "http://192.0.2.50:18660/persona", pathname: "/persona", search: "" });
    const html = renderToStaticMarkup(
      <EvidenceLink todoId="t1" link="http://192.0.2.50:18660/report/t1/rpt_abc123?manager=mgr-1" />,
    );
    expect(html).toContain('data-decision-link="internal"');
    expect(html).toContain('href="/report/t1/rpt_abc123?manager=mgr-1"');
  });

  it("keeps a /report-shaped URL on an external host as an external link", () => {
    vi.stubGlobal("location", { origin: "http://192.0.2.50:18660", href: "http://192.0.2.50:18660/persona", pathname: "/persona", search: "" });
    const html = renderToStaticMarkup(
      <EvidenceLink todoId="t1" link="https://example.com/report/t1/rpt_external" />,
    );
    expect(html).toContain('data-decision-link="external"');
    expect(html).toContain('href="https://example.com/report/t1/rpt_external"');
    expect(html).toContain('target="_blank"');
    expect(html).toContain('rel="noopener noreferrer"');
  });
});
