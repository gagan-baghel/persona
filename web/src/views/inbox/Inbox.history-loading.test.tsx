// @vitest-environment jsdom
// While the Inbox's History tab's code loads, its pane shows the shared page loading (PageLoading, #23823): in the
// middle of the pane, and only after 250 ms, so a quick load does not flash it.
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
// the tab's code still on its way: it suspends for good
vi.mock("./InboxHistory", () => ({ default: () => { throw new Promise(() => {}); } }));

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

describe("the History tab while its code loads (#23823)", () => {
  it("fills its pane with the page loading, which shows only after 250 ms", async () => {
    history.replaceState(null, "", "/inbox?view=history");
    act(() => root.render(<Inbox view="history" onToggleSidebar={() => {}} />));
    await flush();
    const loading = host.querySelector<HTMLElement>('[style*="fade-in"]');
    expect(loading).not.toBeNull();
    expect(loading!.style.animation).toBe("fade-in 150ms ease-out 250ms both");
    expect(loading!.className).toContain("items-center");
    expect(loading!.className).toContain("flex-1");
    expect(loading!.textContent).toBe(t("common.loading"));
  });
});
