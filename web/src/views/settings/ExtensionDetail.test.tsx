// @vitest-environment jsdom
// An extension's unified detail shows isolation and its network egress counts.
import { act } from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { HubExtensionDetail } from "../../lib/extensions";

const detail = vi.hoisted(() => ({ value: null as unknown }));
vi.mock("../../lib/extensions", async (original) => ({
  ...(await original<typeof import("../../lib/extensions")>()),
  extensionDetail: () => Promise.resolve(detail.value),
}));
const adminHere = vi.hoisted(() => ({ value: true as boolean | undefined }));
vi.mock("../../lib/admin-reach", () => ({ useAdminReachable: () => adminHere.value }));
vi.mock("../../lib/store", async (original) => {
  const real = await original<typeof import("../../lib/store")>();
  return { ...real, useStore: <T,>(select: (s: ReturnType<typeof real.getState>) => T): T => select({ ...real.getState(), features: ["channels"] }) };
});
vi.mock("../../ui/atoms", async (original) => ({ ...(await original<typeof import("../../ui/atoms")>()), toast: vi.fn() }));
import { bindScopedAssistant, ownedAssistant } from "../../lib/scoped-assistant-api";
import { IntegrationDetail } from "../../test/legacy-integration-detail";
import { SandboxGroup } from "./integrations/ExtensionAccess";

const client = bindScopedAssistant(ownedAssistant("assistant"), { kind: "extension", id: "rsshub" });
const work = bindScopedAssistant(ownedAssistant("work"), { kind: "extension", id: "rsshub" });

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

let host: HTMLDivElement;
let root: Root;
const flush = async () => {
  for (let i = 0; i < 6; i++) await act(async () => { await Promise.resolve(); });
};

beforeEach(() => {
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});
afterEach(() => {
  act(() => root.unmount());
  host.remove();
});

describe("Extension isolation", () => {
  const blocked = { enabled: true, active: true, egress: { allowed: 3, denied: 1, last_denied: "rss.example.org:443", denied_at: new Date(Date.now() - 180_000).toISOString() } };
  it("says what was blocked in words, when, and links to the admin page's network block (#5696)", () => {
    const html = renderToStaticMarkup(<SandboxGroup s={blocked} id="rsshub" name="RSSHub" client={client} />);
    expect(html).toContain("沙箱已生效");
    expect(html).toContain("已放行 3");
    expect(html).toContain("已拦截 1");
    expect(html).toContain("RSSHub 尝试访问");
    expect(html).toContain("rss.example.org:443");
    expect(html).toContain("不在其申请的允许范围内");
    expect(html).toContain("前往管理界面放行");
    expect(html).not.toContain("最近拒绝");
  });
  it("opens the admin page in a new tab", () => {
    const open = vi.spyOn(window, "open").mockReturnValue(null);
    act(() => root.render(<SandboxGroup s={blocked} id="rss hub" name="RSSHub" client={client} />));
    act(() => host.querySelector<HTMLButtonElement>("[data-sandbox-blocked] button")!.click());
    expect(open).toHaveBeenCalledWith("/admin/extensions?extension=rss+hub&assistant=assistant#network", "_blank", "noopener");
    open.mockRestore();
  });
  it("carries the owning assistant into the Admin network link", () => {
    const open = vi.spyOn(window, "open").mockReturnValue(null);
    act(() => root.render(<SandboxGroup s={blocked} id="rsshub" name="RSSHub" client={work} />));
    act(() => host.querySelector<HTMLButtonElement>("[data-sandbox-blocked] button")!.click());
    expect(open).toHaveBeenCalledWith("/admin/extensions?extension=rsshub&assistant=work#network", "_blank", "noopener");
    open.mockRestore();
  });
  it("says where to open the admin page instead of linking to a page this browser cannot reach (#21792)", () => {
    adminHere.value = false;
    try {
      act(() => root.render(<SandboxGroup s={blocked} id="rsshub" name="RSSHub" client={client} />));
      expect(host.querySelector("[data-sandbox-blocked] button")).toBeNull();
      const elsewhere = host.querySelector("[data-sandbox-admin-elsewhere]");
      expect(elsewhere?.textContent).toContain("Persona 服务器的电脑");
      expect(elsewhere?.textContent).toContain("扩展 › RSSHub › 网络与隔离");
      expect(host.textContent).toContain("rss.example.org:443");
    } finally {
      adminHere.value = true;
    }
  });
  it("keeps the link while the hub has not answered yet", () => {
    adminHere.value = undefined;
    try {
      act(() => root.render(<SandboxGroup s={blocked} id="rsshub" name="RSSHub" client={client} />));
      expect(host.querySelector("[data-sandbox-blocked] button")?.textContent).toContain("前往管理界面放行");
      expect(host.querySelector("[data-sandbox-admin-elsewhere]")).toBeNull();
    } finally {
      adminHere.value = true;
    }
  });
  it("has no notice when nothing was blocked", () => {
    const html = renderToStaticMarkup(<SandboxGroup s={{ enabled: true, active: true, egress: { allowed: 12, denied: 0 } }} id="rsshub" name="RSSHub" client={client} />);
    expect(html).toContain("已拦截 0");
    expect(html).not.toContain("data-sandbox-blocked");
  });
  it("says why a sandbox asked for is not in effect", () => {
    const html = renderToStaticMarkup(<SandboxGroup s={{ enabled: true, active: false, why: "这台机器没有 bubblewrap" }} id="x" name="X" client={client} />);
    expect(html).toContain("已请求启用沙箱，但当前未生效");
    expect(html).toContain("这台机器没有 bubblewrap");
    expect(html).not.toContain("data-sandbox-egress");
  });
  it("says it is off", () => {
    expect(renderToStaticMarkup(<SandboxGroup s={{ enabled: false, active: false }} id="x" name="X" client={client} />)).toContain("未启用沙箱");
  });
});

it.each([true, false])("shows isolation only when the extension reports it (%s)", async (sandbox) => {
  detail.value = {
    id: "example-wechat", name: "Example", kind: "process", status: "running", source: "installed",
    sandbox: sandbox ? { enabled: true, active: false } : undefined,
  } satisfies HubExtensionDetail;
  act(() => root.render(<IntegrationDetail target={{ kind: "extension", id: "example-wechat", manager: "assistant" }} />));
  await flush();
  expect(host.textContent).toContain("Example");
  expect(Boolean(host.querySelector('[data-disclosure-row="sandbox"]'))).toBe(sandbox);
});
