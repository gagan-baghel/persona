// @vitest-environment jsdom
// The update pipeline's "waiting for tasks" rows must open the blocking conversation, while a machine-only
// redeploy item (no session) stays plain text.
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it, vi } from "vitest";

vi.hoisted(() => {
  window.matchMedia ??= ((query: string) => ({ matches: false, media: query, onchange: null, addEventListener() {}, removeEventListener() {}, addListener() {}, removeListener() {}, dispatchEvent: () => false })) as typeof window.matchMedia;
});

import { initI18n, t } from "../../i18n";
import type { HubUpdateStatus } from "../../lib/hub-update";
import { HubUpdatePipeline } from "./HubUpdatePipeline";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const status = {
  state: "waiting_idle",
  busy: [
    { machine_id: "m1", machine: "n37-023-050", session_id: "sess-1", title: "/agent · 梅潇逸 · 产出飞书文档", code: "conversation_turn" },
    { machine_id: "m1", machine: "n37-023-050", title: "正在重新部署", code: "machine_redeploying" },
  ],
} as unknown as HubUpdateStatus;

let host: HTMLDivElement;
let root: Root;

beforeEach(async () => {
  await initI18n("zh-Hans");
  window.history.pushState({}, "", "/settings");
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
});

it("links each conversation busy item to its chat and keeps machine-only rows plain", () => {
  act(() => root.render(<HubUpdatePipeline s={status} run={{ restoringBackup: false }} onNow={() => {}} onCancel={async () => {}} />));

  const link = host.querySelector<HTMLAnchorElement>("a[data-busy-session='sess-1']");
  expect(link).not.toBeNull();
  expect(link?.getAttribute("href")).toContain("/s/m1/sess-1");
  expect(link?.getAttribute("aria-label")).toBe(t("settings-hubsettings.busy_open", { title: "/agent · 梅潇逸 · 产出飞书文档" }));

  // The redeploy row has no session and therefore no anchor.
  expect(host.querySelector("[data-busy-session]")?.tagName).toBe("A");
  const redeploy = [...host.querySelectorAll("li")].find((li) => li.textContent?.includes("正在重新部署"));
  expect(redeploy?.querySelector("a")).toBeNull();
});

it("navigates to the session when the row is clicked", () => {
  act(() => root.render(<HubUpdatePipeline s={status} run={{ restoringBackup: false }} onNow={() => {}} onCancel={async () => {}} />));
  const link = host.querySelector<HTMLAnchorElement>("a[data-busy-session='sess-1']")!;
  act(() => link.click());
  expect(window.location.pathname).toBe("/s/m1/sess-1");
});
