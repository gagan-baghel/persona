// @vitest-environment jsdom
// @vitest-environment jsdom
// Regression guard for the merged #23784 fix (#23729): the CSS-only sibling rule
// `:is([data-usage-plan], [data-usage-card-age]) ~ .usage-acct-actions[data-has-pinned="false"]`
// keeps the hover-only pencil/pin group in flow when the same row end already carries a plan chip or the merged
// single-account header carries the reading age, so the icons no longer cover that content. The merged PR shipped
// manual before/after screenshots but no automated assertion; this pins both the stylesheet rule and the DOM
// sibling relationship the selector depends on (a source-only CSS check would not catch a markup restructure).
import { readFileSync } from "node:fs";
import { join } from "node:path";
import { describe, expect, it } from "vitest";
import { renderToStaticMarkup } from "react-dom/server";
import type { UsageAccount } from "../lib/usage-windows";
import { UsagePopover } from "./UsagePopover";

const NOW = new Date(2026, 10, 5, 10, 0, 0).getTime();
const H = 3600_000;
const iso = (ms: number) => new Date(NOW + ms).toISOString();

const codexAccount = (over: Partial<UsageAccount> = {}): UsageAccount => ({
  id: "a1",
  provider: "codex",
  name: "Team Seat",
  sampled_at: iso(-12_000),
  windows: [{ label: "5h", window_minutes: 300, used_percent: 10, resets_at: iso(H) }],
  ...over,
});

const parse = (html: string) => {
  const host = document.createElement("div");
  host.innerHTML = html;
  return host;
};

describe("#23729 guard: plan/age sibling flow rule", () => {
  const css = readFileSync(join(__dirname, "usage-popover.css"), "utf8");

  it("ships the sibling rule that makes the actions static beside a plan chip or card age", () => {
    expect(css).toMatch(
      /:is\(\[data-usage-plan\],\s*\[data-usage-card-age\]\)\s*~\s*\.usage-acct-actions\[data-has-pinned="false"\][\s\S]*?position:\s*static/,
    );
    // The rule must reset the overlay offsets/gradient so the group keeps its in-flow room.
    const rule = css.match(/:is\(\[data-usage-plan\],\s*\[data-usage-card-age\]\)\s*~\s*\.usage-acct-actions\[data-has-pinned="false"\]\s*\{([^}]*)\}/)?.[1] ?? "";
    expect(rule).toContain("transform: none");
    expect(rule).toContain("padding-left: 0");
    expect(rule).toContain("background: none");
  });

  it("matches the per-account name row where the plan chip is a direct sibling of the actions", () => {
    // Two accounts in one codex provider group: each AccountSection name line renders plan + actions as siblings.
    const html = renderToStaticMarkup(
      <UsagePopover accounts={[codexAccount({ id: "a1", plan: "Plus" }), codexAccount({ id: "a2", name: "Team Seat 2", plan: "Pro" })]} now={NOW} />,
    );
    const host = parse(html);
    const matched = host.querySelector(
      "[data-usage-plan] ~ .usage-acct-actions[data-has-pinned=\"false\"], [data-usage-card-age] ~ .usage-acct-actions[data-has-pinned=\"false\"]",
    );
    expect(matched).not.toBeNull();
    expect(host.querySelectorAll("[data-usage-plan]")).toHaveLength(2);
  });

  it("matches the merged single-account header via the card-age sibling", () => {
    // Name equals the codex provider title so the header merges; the fresh sample renders data-usage-card-age.
    const html = renderToStaticMarkup(<UsagePopover accounts={[codexAccount({ id: "solo", name: "Codex" })]} now={NOW} />);
    const host = parse(html);
    expect(host.querySelector("[data-usage-card-age]")).not.toBeNull();
    const matched = host.querySelector(
      "[data-usage-plan] ~ .usage-acct-actions[data-has-pinned=\"false\"], [data-usage-card-age] ~ .usage-acct-actions[data-has-pinned=\"false\"]",
    );
    expect(matched).not.toBeNull();
  });

  it("does not mark the table view structure: plan/age live on the meta line below the name row", () => {
    const html = renderToStaticMarkup(
      <UsagePopover accounts={[codexAccount({ id: "t1", plan: "Plus" })]} now={NOW} defaultViewMode="table" />,
    );
    const host = parse(html);
    // In the table the plan chip is inside the meta line, not a sibling of the sticky name-cell actions group.
    const tableActions = host.querySelector("[data-usage-table-row] .usage-acct-actions");
    expect(tableActions).not.toBeNull();
    expect(tableActions?.previousElementSibling?.hasAttribute("data-usage-plan")).toBe(false);
  });
});
