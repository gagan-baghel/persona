// @vitest-environment jsdom
// The Inbox's History tab (#22964): the header's Inbox | History switch moves between two addresses of their own, the
// History tab draws what Persona told you instead of the list, and the list's own controls (Select, New email, the
// Inbox scopes) are not over it.
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
vi.hoisted(() => {
  window.matchMedia ??= ((query: string) => ({ matches: false, media: query, onchange: null, addEventListener() {}, removeEventListener() {}, addListener() {}, removeListener() {}, dispatchEvent: () => false })) as typeof window.matchMedia;
});

const calls = vi.hoisted(() => ({ paths: [] as string[] }));
vi.mock("../../lib/api", async (orig) => ({
  ...(await orig<typeof import("../../lib/api")>()),
  api: (path: string) => {
    calls.paths.push(path);
    if (path.startsWith("/inbox?")) return Promise.resolve({ items: [] });
    if (path === "/mail/accounts") return Promise.resolve({ accounts: [] });
    if (path.startsWith("/assistant/notifications")) {
      return Promise.resolve({ notifications: [{ id: "ntf_1", kind: "notify_user", title: "Flight leaves at 16:40", at: "2026-12-01T12:00:00Z", ack: { state: "unhandled" } }] });
    }
    if (path.startsWith("/interactions/history")) return Promise.resolve({ interactions: [] });
    return Promise.resolve({});
  },
}));
vi.mock("../../lib/store", async (orig) => {
  const m = await orig<typeof import("../../lib/store")>();
  return { ...m, useStore: <T,>(sel: (s: ReturnType<typeof m.getState>) => T) => m.useStore((s) => sel({ ...s, loaded: true })) };
});
vi.mock("../../lib/translate", () => ({ useTranslatePrefs: () => ({ enabled: false }), hubTranslation: () => undefined }));
vi.mock("./LarkThread", () => ({ LarkThread: () => null, chatOfItem: () => ({}) }));

import { resetInboxForTests } from "../../lib/inbox";
import { settleRosterDefault } from "../../lib/manager-choice";
import { t } from "../../i18n";
import { Inbox } from "./Inbox";

settleRosterDefault();
(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

let host: HTMLDivElement;
let root: Root;
const flush = async () => {
  for (let i = 0; i < 10; i++) await act(async () => { await Promise.resolve(); });
};
const segment = (label: string) => [...host.querySelectorAll<HTMLButtonElement>('[role="radio"]')].find((b) => b.textContent?.trim() === label);
const buttonNamed = (label: string) => [...host.querySelectorAll("button")].find((b) => b.textContent?.trim() === label);

beforeEach(() => {
  resetInboxForTests();
  calls.paths = [];
  history.replaceState(null, "", "/inbox");
  host = document.createElement("div");
  document.body.appendChild(host);
  root = createRoot(host);
});
afterEach(() => {
  act(() => root.unmount());
  host.remove();
});

describe("the Inbox's History tab (#22964)", () => {
  it("is one of the header's two views, an address of its own", async () => {
    act(() => root.render(<Inbox onToggleSidebar={() => {}} />));
    await flush();
    expect(host.querySelector("h1")?.textContent).toBe(t("inbox-inbox.title"));
    expect(segment(t("inbox-inbox.view_inbox"))?.getAttribute("aria-checked")).toBe("true");
    expect(buttonNamed(t("inbox-inbox.select"))).toBeDefined();
    act(() => segment(t("inbox-inbox.view_history"))!.click());
    expect(location.pathname + location.search).toBe("/inbox?view=history");
  });

  it("draws what Persona told you instead of the list, without the list's controls", async () => {
    history.replaceState(null, "", "/inbox?view=history");
    act(() => root.render(<Inbox view="history" onToggleSidebar={() => {}} />));
    await flush();
    await act(async () => { await import("./InboxHistory"); });
    await flush();
    expect(segment(t("inbox-inbox.view_history"))?.getAttribute("aria-checked")).toBe("true");
    expect(host.querySelector("[data-inbox-history]")).not.toBeNull();
    expect(host.querySelector('[data-notification-row="ntf:ntf_1"]')).not.toBeNull();
    expect(host.querySelector(`section[aria-label="${t("inbox-inbox.list")}"]`)).toBeNull();
    expect(buttonNamed(t("inbox-inbox.select"))).toBeUndefined();
    // its refresh reads the record again
    const before = calls.paths.filter((p) => p.startsWith("/assistant/notifications")).length;
    act(() => host.querySelector<HTMLButtonElement>(`button[aria-label="${t("inbox-inbox.refresh_history")}"]`)!.click());
    await flush();
    expect(calls.paths.filter((p) => p.startsWith("/assistant/notifications")).length).toBe(before + 1);
    act(() => segment(t("inbox-inbox.view_inbox"))!.click());
    expect(location.pathname + location.search).toBe("/inbox");
  });
});
