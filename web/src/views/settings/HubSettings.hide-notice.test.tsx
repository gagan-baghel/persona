// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { initI18n } from "../../i18n";
import type { HubUpdateStatus } from "../../lib/hub-update";

let current: HubUpdateStatus;

const updateApi = vi.fn(async (path: string, opts?: { json?: { hide_update_notice?: boolean } }) => {
  switch (path) {
    case "/hub/update": return current;
    case "/hub/update/backups": return { backups: [] };
    case "/hub/update/history": return { history: [] };
    case "/hub/update/settings":
      current = { ...current, hide_update_notice: opts?.json?.hide_update_notice ?? current.hide_update_notice };
      return current;
    default: return {};
  }
});

vi.mock("../../lib/api", async (original) => ({
  ...(await original<typeof import("../../lib/api")>()),
  api: (...args: Parameters<typeof updateApi>) => updateApi(...args),
}));

await initI18n("en");
const { HubSettings } = await import("./HubSettings");

let root: Root;
let host: HTMLDivElement;

const status = (o: Partial<HubUpdateStatus> = {}): HubUpdateStatus => ({
  version: "v1.0.0",
  build: 202612010000,
  channel: "release",
  source: "release",
  can_update: true,
  state: "idle",
  busy: [],
  auto: false,
  auto_notice: false,
  hide_update_notice: false,
  confirmed: true,
  ...o,
});

const mount = async (s: HubUpdateStatus) => {
  current = s;
  await act(async () => root.render(<HubSettings />));
};

beforeEach(async () => {
  await initI18n("en");
  updateApi.mockClear();
  (globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(async () => {
  await act(async () => root.unmount());
  host.remove();
});

describe("Settings › Hub hide update notices toggle", () => {
  it("renders the toggle, saves hide_update_notice on click, and hides the auto_notice callout once enabled", async () => {
    await mount(status({ auto_notice: true, hide_update_notice: false }));
    expect(host.textContent).toContain("The Persona server updates itself when idle.");
    const toggle = host.querySelector<HTMLButtonElement>('button[role="switch"][aria-label="Hide server update notices"]');
    expect(toggle).not.toBeNull();
    expect(toggle!.getAttribute("aria-checked")).toBe("false");

    await act(async () => toggle!.click());
    expect(updateApi).toHaveBeenCalledWith("/hub/update/settings", { method: "PUT", json: { hide_update_notice: true } });
    expect(toggle!.getAttribute("aria-checked")).toBe("true");
    expect(host.textContent).not.toContain("The Persona server updates itself when idle.");
  });

  it("shows the toggle for Docker hubs even when self-update is unavailable", async () => {
    await mount(status({ channel: "docker", can_update: false, hide_update_notice: false }));
    const toggle = host.querySelector<HTMLButtonElement>('button[role="switch"][aria-label="Hide server update notices"]');
    expect(toggle).not.toBeNull();
  });

  it("omits the toggle when connected to an older Hub that does not report hide_update_notice", async () => {
    await mount(status({ hide_update_notice: undefined }));
    const toggle = host.querySelector<HTMLButtonElement>('button[role="switch"][aria-label="Hide server update notices"]');
    expect(toggle).toBeNull();
  });
});
