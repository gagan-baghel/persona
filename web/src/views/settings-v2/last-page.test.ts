// @vitest-environment jsdom
import { afterEach, describe, expect, it, vi } from "vitest";
import { SETTINGS_CATEGORY_GROUPS } from "../../lib/settings/compat-routes";
import { clearLastSettingsPage, restoredSettingsPage, writeLastSettingsPage } from "./last-page";

const key = "persona.settings.lastPage";

function visit(href: string, picked: string | null = null) {
  const { pathname, search, hash } = new URL(href, location.origin);
  writeLastSettingsPage({ path: pathname, search, hash }, picked);
}

function reopen(picked: string | null = null, href = "/settings") {
  const page = restoredSettingsPage(new URL(href, location.origin), picked);
  return page && page.pathname + page.search + page.hash;
}

afterEach(() => {
  vi.restoreAllMocks();
  localStorage.removeItem(key);
});

describe("remembered Settings pages", () => {
  it("round-trips every named v2 category, including General", () => {
    for (const category of Object.values(SETTINGS_CATEGORY_GROUPS).flat()) {
      const href = `/settings?tab=${category}`;
      visit(href);
      expect(reopen()).toBe(href);
    }
  });

  it.each([
    ["?tab=models&view=connections&add=1", "?tab=models&view=connections"],
    ["?tab=models#settings-runtimes", "?tab=models&view=computers"],
    ["?tab=models&purpose=translate#settings-model-config", "?tab=models&view=uses"],
    ["?tab=models&view=unknown", "?tab=models"],
    ["?tab=hub&sub=recovery", "?tab=hub&sub=recovery"],
    ["?tab=automation#admission", "?tab=automation&sub=admission"],
    ["?tab=appearance&sub=admission&safe_ui=1#theme", "?tab=appearance"],
    ["?tab=integrations&integration=-sources&filter=data&flow=rules", "?tab=integrations&integration=-sources&filter=data&flow=rules"],
    ["?tab=integrations&filter=tools&code=auth&state=nonce", "?tab=integrations&filter=tools"],
    ["?tab=integrations&integration=ext:demo&set=prefill&error=denied#auth", "?tab=integrations&integration=ext%3Ademo"],
    ["?tab=integrations&integration=-sources%2Fnonce&code=auth", "?tab=integrations&integration=-sources"],
    ["?tab=integrations&filter=unknown&flow=rules", "?tab=integrations"],
    ["/shortcuts#shortcuts-terminal", "?tab=shortcuts"],
  ])("keeps only the durable destination from %s", (address, expected) => {
    visit(`/settings${address}`);
    expect(JSON.parse(localStorage.getItem(key)!)).toMatchObject({ href: `/settings${expected}` });
    expect(reopen()).toBe(`/settings${expected}`);
  });

  it("follows the opening assistant for details, but not for shared filters", () => {
    visit("/settings?tab=integrations&integration=builtin:mail@work&filter=data", "work");
    expect(reopen("work")).toBe("/settings?tab=integrations&integration=builtin%3Amail&filter=data");
    expect(reopen(null, "/settings?safe_ui=1")).toBe("/settings?tab=integrations&safe_ui=1");
    visit("/settings?tab=integrations&filter=data");
    expect(reopen("work")).toBe("/settings?tab=integrations&filter=data");
  });

  it("never rebinds a link explicitly owned by a different assistant", () => {
    visit("/settings?tab=integrations&integration=ext:demo@other", "work");
    expect(reopen("work")).toBe("/settings?tab=integrations");
  });

  it("does not save an unavailable or non-Settings address over a valid page", () => {
    visit("/settings?tab=memory");
    visit("/settings?tab=integrations&integration=ext:demo@other&manager=work");
    visit("/settings?tab=unknown");
    visit("/persona?tab=general");
    expect(reopen()).toBe("/settings?tab=memory");
  });

  it("rechecks old records using the same route mapping and allowlist", () => {
    localStorage.setItem(key, JSON.stringify({ v: 1, href: "/settings?tab=persona&code=auth#avatar" }));
    expect(reopen()).toBe("/settings?tab=assistant");
    clearLastSettingsPage();
    expect(reopen()).toBeNull();
  });

  it("isolates hubs served under different base paths", async () => {
    const base = document.createElement("base");
    base.href = "/team/";
    document.head.append(base);
    vi.resetModules();
    try {
      const prefixed = await import("./last-page");
      prefixed.writeLastSettingsPage({ path: "/settings", search: "?tab=skills", hash: "" }, null);
      expect(reopen()).toBeNull();
      const entry = new URL("/team/settings?safe_ui=1", location.origin);
      expect(prefixed.restoredSettingsPage(entry, null)?.href).toBe(`${location.origin}/team/settings?tab=skills&safe_ui=1`);
      prefixed.clearLastSettingsPage();
    } finally {
      base.remove();
    }
  });

  it.each([
    "{", "null", '{"v":1,"href":42}', '{"v":1,"href":"/settings?tab=unknown"}',
    '{"v":1,"href":"/settings?tab=hub","manager":42}',
    '{"v":1,"href":"/other/../settings?tab=hub"}', '{"v":1,"href":"//example.com/settings?tab=hub"}',
    '{"v":1,"href":"/settings?tab=integrations&integration=ext:demo"}',
  ])("ignores invalid storage: %s", (raw) => {
    localStorage.setItem(key, raw);
    expect(reopen()).toBeNull();
  });

  it("keeps navigation usable when storage is denied", () => {
    for (const method of ["getItem", "setItem", "removeItem"] as const) {
      vi.spyOn(Storage.prototype, method).mockImplementation(() => { throw new DOMException("Denied", "SecurityError"); });
    }
    visit("/settings?tab=hub");
    expect(reopen()).toBeNull();
    clearLastSettingsPage();
  });
});
