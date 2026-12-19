// @vitest-environment jsdom
// An extension the hub says something depends on (turn_off_warnings: the Lark bot gets its app's tokens from it) asks before it is
// turned off, with the hub's words, and changes nothing until confirmed; a pack's confirmation and the uninstall dialog say the same.
// One the hub says nothing about switches at once, as before.
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { HubExtensionDetail } from "../../lib/extensions";

const hub = vi.hoisted(() => ({ detail: null as unknown, enabled: vi.fn() }));
vi.mock("../../lib/extensions", async (original) => ({
  ...(await original<typeof import("../../lib/extensions")>()),
  extensionDetail: () => Promise.resolve(hub.detail),
  listExtensionsInfo: () => Promise.resolve({ extensions: [{ id: "base", name: "基础" }] }),
  setExtensionEnabled: (...args: unknown[]) => {
    hub.enabled(...args);
    return Promise.resolve({ ...(hub.detail as HubExtensionDetail), enabled: false });
  },
}));
vi.mock("../../ui/atoms", async (original) => ({ ...(await original<typeof import("../../ui/atoms")>()), toast: vi.fn() }));
import { t } from "../../i18n";
import { IntegrationDetail } from "../../test/legacy-integration-detail";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const WARNING = "The Lark bot gets its app's tokens from Example Tokens in this extension.";
let host: HTMLDivElement;
let root: Root;
const flush = async () => {
  for (let i = 0; i < 6; i++) await act(async () => { await Promise.resolve(); });
};
const tokens = (over: Partial<HubExtensionDetail> = {}): HubExtensionDetail => ({
  id: "example-tokens", name: "Example Tokens", kind: "process", status: "running", source: "installed", enabled: true,
  turn_off_warnings: [WARNING], ...over,
});
const enabledSwitch = () => document.querySelector<HTMLButtonElement>(`[role=switch][aria-label="${t("settings-extensions.enable")}"]`)!;
const button = (text: string) => [...document.querySelectorAll<HTMLButtonElement>("button")].find((b) => b.textContent === text);
const render = async () => {
  act(() => root.render(<IntegrationDetail target={{ kind: "extension", id: (hub.detail as HubExtensionDetail).id, manager: "assistant" }} />));
  await flush();
};

beforeEach(() => {
  hub.enabled.mockClear();
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});
afterEach(() => {
  act(() => root.unmount());
  host.remove();
});

describe("Turning off an extension something depends on", () => {
  it("shows the hub's warning and switches nothing until confirmed", async () => {
    hub.detail = tokens();
    await render();
    act(() => enabledSwitch().click());
    const title = t("settings-extensions.disable_title", { name: "Example Tokens" });
    expect(document.body.textContent).toContain(title);
    expect(document.querySelector("[data-turn-off-warnings]")?.textContent).toBe(WARNING);
    expect(hub.enabled).not.toHaveBeenCalled();

    act(() => button(t("settings-extensions.disable"))!.click());
    await flush();
    expect(hub.enabled).toHaveBeenCalledWith("example-tokens", false, false, expect.objectContaining({ managerId: "assistant" }));
    expect(document.body.textContent).not.toContain(title);
  });

  it("cancelling leaves it on", async () => {
    hub.detail = tokens();
    await render();
    act(() => enabledSwitch().click());
    act(() => button(t("common.cancel"))!.click());
    expect(document.body.textContent).not.toContain(t("settings-extensions.disable_title", { name: "Example Tokens" }));
    expect(hub.enabled).not.toHaveBeenCalled();
  });

  it("switches at once when the hub says nothing depends on it (or is from before the field)", async () => {
    hub.detail = tokens({ turn_off_warnings: undefined });
    await render();
    act(() => enabledSwitch().click());
    expect(document.querySelector("[data-turn-off-warnings]")).toBeNull();
    await flush();
    expect(hub.enabled).toHaveBeenCalledWith("example-tokens", false, false, expect.objectContaining({ managerId: "assistant" }));
  });

  it("adds the warning to a pack's confirmation when a member it turns off supplies the tokens", async () => {
    hub.detail = tokens({
      id: "group", name: "示例合集", kind: "extension_pack", extension_pack: [{ id: "base" }], pack_members_follow: true,
      pack_on: [{ id: "base", name: "基础" }],
    });
    await render();
    act(() => enabledSwitch().click());
    expect(document.body.textContent).toContain(t("settings-extensions.disable_pack_title", { name: "示例合集" }));
    expect(document.querySelector("[data-turn-off-warnings]")?.textContent).toBe(WARNING);
    expect(hub.enabled).not.toHaveBeenCalled();
  });

  it("says it in the uninstall dialog too", async () => {
    hub.detail = tokens({ origin: "market:example/example-tokens" }); // uninstalled through its market
    await render();
    act(() => button(t("settings-extensions.uninstall"))!.click());
    await flush();
    const dialog = document.querySelector<HTMLElement>('[role="dialog"]')!;
    expect(dialog.textContent).toContain(t("settings-extensionmarket.uninstall_body"));
    expect(dialog.querySelector("[data-turn-off-warnings]")?.textContent).toBe(WARNING);
  });
});
