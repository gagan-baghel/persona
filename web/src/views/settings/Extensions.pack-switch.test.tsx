// @vitest-environment jsdom
// A pack's Enabled switch (#1830): on a hub where it takes the members along, switching it off names them first and
// changes nothing until confirmed; on an older hub it switches the pack alone and says so.
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { HubExtensionDetail } from "../../lib/extensions";

const hub = vi.hoisted(() => ({ detail: null as unknown, enabled: vi.fn() }));
vi.mock("../../lib/extensions", async (original) => ({
  ...(await original<typeof import("../../lib/extensions")>()),
  extensionDetail: () => Promise.resolve(hub.detail),
  // Installed: two of the pack's three members (#4122: named; the third keeps its id).
  listExtensionsInfo: (_current?: () => boolean, client?: { managerId: string }) => Promise.resolve({ extensions: [
    { id: "base", name: client?.managerId === "work" ? "工作助手的基础扩展" : "基础" }, { id: "addon", name: "附加" },
  ] }),
  setExtensionEnabled: (...args: unknown[]) => {
    hub.enabled(...args);
    return Promise.resolve({ ...(hub.detail as HubExtensionDetail), enabled: false, pack_off: ["base", "addon"] });
  },
}));
vi.mock("../../ui/atoms", async (original) => ({ ...(await original<typeof import("../../ui/atoms")>()), toast: vi.fn() }));
import { IntegrationDetail } from "../../test/legacy-integration-detail";
import { enableFooter } from "./ExtensionSettingsPage";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

let host: HTMLDivElement;
let root: Root;
const flush = async () => {
  for (let i = 0; i < 6; i++) await act(async () => { await Promise.resolve(); });
};
const pack = (over: Partial<HubExtensionDetail> = {}): HubExtensionDetail => ({
  id: "group", name: "示例合集", kind: "extension_pack", status: "running", source: "installed", enabled: true,
  extension_pack: [{ id: "base" }, { id: "addon" }, { id: "gone" }], pack_members_follow: true,
  pack_on: [{ id: "base", name: "基础" }, { id: "addon", name: "附加" }], ...over,
});
const enabledSwitch = () => document.querySelector<HTMLButtonElement>('[role=switch][aria-label="启用"]')!;
const button = (text: string) => [...document.querySelectorAll<HTMLButtonElement>("button")].find((b) => b.textContent === text);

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

describe("The pack Enabled switch", () => {
  it("names the members and switches nothing until confirmed", async () => {
    hub.detail = pack();
    act(() => root.render(<IntegrationDetail target={{ kind: "extension", id: "group", manager: "assistant" }} />));
    await flush();
    expect(enabledSwitch().getAttribute("title")).toContain("停用合集时会一并停用其成员");
    act(() => enabledSwitch().click());
    expect(document.body.textContent).toContain("停用「示例合集」及其成员？");
    expect(document.body.textContent).toContain("其成员也会一并停用：基础、附加。");
    expect(hub.enabled).not.toHaveBeenCalled();
    act(() => button("一起停用")!.click());
    await flush();
    expect(hub.enabled).toHaveBeenCalledWith("group", false, false, expect.objectContaining({ managerId: "assistant" }));
    expect(document.body.textContent).not.toContain("停用「示例合集」及其成员？");
    expect(host.textContent).toContain("重新启用合集时会一并重新启用 基础、附加");
  });

  it("names the pack's members, with the id beside, and keeps the id of one not installed (#4122)", async () => {
    hub.detail = pack({ extension_pack: [{ id: "base", market: "m1", version: "1.0.0" }, { id: "addon" }, { id: "gone" }] });
    act(() => root.render(<IntegrationDetail target={{ kind: "extension", id: "group", manager: "assistant" }} />));
    await flush();
    const text = host.textContent ?? "";
    expect(text).toContain("基础base · m11.0.0");
    expect(text).toContain("附加addon");
    expect(text).toContain("gone");
    expect(text).not.toContain("gonegone");

    await act(async () => root.render(<IntegrationDetail target={{ kind: "extension", id: "group", manager: "work" }} />));
    await flush();
    expect(host.querySelector("[data-pack-members]")?.textContent).toContain("工作助手的基础扩展base · m1");

  });

  it("cancelling leaves everything as it was", async () => {
    hub.detail = pack();
    act(() => root.render(<IntegrationDetail target={{ kind: "extension", id: "group", manager: "assistant" }} />));
    await flush();
    act(() => enabledSwitch().click());
    act(() => button("取消")!.click());
    expect(document.body.textContent).not.toContain("停用「示例合集」及其成员？");
    expect(hub.enabled).not.toHaveBeenCalled();
  });

  it("switches at once on a hub that switches the pack alone, and says the members are switched on their own", async () => {
    hub.detail = pack({ pack_members_follow: undefined });
    act(() => root.render(<IntegrationDetail target={{ kind: "extension", id: "group", manager: "assistant" }} />));
    await flush();
    expect(enabledSwitch().getAttribute("title")).toContain("停用合集仅会停用合集本身");
    act(() => enabledSwitch().click());
    await flush();
    expect(hub.enabled).toHaveBeenCalledWith("group", false, false, expect.objectContaining({ managerId: "assistant" }));
  });

  it("switches at once when no installed member is on, with nothing to name", async () => {
    hub.detail = pack({ pack_on: undefined });
    act(() => root.render(<IntegrationDetail target={{ kind: "extension", id: "group", manager: "assistant" }} />));
    await flush();
    act(() => enabledSwitch().click());
    expect(document.body.textContent).not.toContain("停用「示例合集」及其成员？");
    await flush();
    expect(hub.enabled).toHaveBeenCalledWith("group", false, false, expect.objectContaining({ managerId: "assistant" }));
  });

  it("keeps the ordinary footnote for an extension that is not a pack", () => {
    expect(enableFooter({ id: "x", name: "X", kind: "process", status: "running", enabled: true })).toContain("原有配置与密钥会予以保留");
  });
});
