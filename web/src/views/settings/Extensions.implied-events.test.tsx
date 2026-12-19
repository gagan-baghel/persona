// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { t } from "../../i18n";
import { ApiError, errorText } from "../../lib/api";
import type { HubExtensionDetail } from "../../lib/extensions";
import { resetManagerChoice } from "../../lib/manager-choice";
import { setRoster } from "../../lib/managers";
import { toast } from "../../ui/atoms";

import { IntegrationDetail } from "../../test/legacy-integration-detail";

vi.mock("../../lib/store", async (original) => {
  const real = await original<typeof import("../../lib/store")>();
  return { ...real, getState: () => ({ ...real.getState(), features: ["extensions"] }) };
});
vi.mock("../../ui/atoms", async (original) => ({ ...(await original<typeof import("../../ui/atoms")>()), toast: vi.fn() }));
(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

interface RecordedRequest {
  url: string;
  method: string;
  manager: string | null;
}

const IMPLIED_PERMISSION = {
  key: "implied_events",
  title: "Kept from before: receive these events",
  detail: "agent.needs_you, agent.finished. These events now need a permission.",
};
const NETWORK_PERMISSION = {
  key: "network",
  title: "Network access",
  detail: "api.example.com",
};

const BASE_DETAIL: HubExtensionDetail = {
  id: "implied-ext",
  name: "Implied Events Extension",
  kind: "process",
  source: "installed",
  status: "running",
  version: "1.0.0",
  enabled: true,
  origin: "market:official/implied-ext",
  auto_upgrade: true,
  permissions: [NETWORK_PERMISSION, IMPLIED_PERMISSION],
};

const ONLINE_ROSTER = {
  default: "assistant",
  managers: [
    { id: "assistant", name: "Default", builtin: true, online: true },
    { id: "work", name: "Work", builtin: false, online: true },
  ],
};

const ok = (body: unknown) => ({
  ok: true,
  status: 200,
  text: async () => JSON.stringify(body),
  headers: new Headers(),
});

const fail = (status: number, code: string, message: string) => ({
  ok: false,
  status,
  text: async () => JSON.stringify({ code, error: message }),
  headers: new Headers(),
});

const flush = async () => {
  for (let i = 0; i < 12; i++) {
    await act(async () => {
      await Promise.resolve();
    });
  }
};

let host: HTMLDivElement;
let root: Root;
let requests: RecordedRequest[];
let detailCounter = 0;

function uniqueDetail(overrides: Partial<HubExtensionDetail> = {}): HubExtensionDetail {
  detailCounter += 1;
  return {
    ...BASE_DETAIL,
    id: `implied-ext-${detailCounter}`,
    ...overrides,
  };
}

function stopButtonIn(container: ParentNode): HTMLButtonElement | undefined {
  const label = t("settings-extensions.permission_implied_events_stop");
  return [...container.querySelectorAll<HTMLButtonElement>("button")].find((b) => b.textContent?.trim() === label);
}

function dialogButton(dialog: Element, label: string): HTMLButtonElement {
  const found = [...dialog.querySelectorAll<HTMLButtonElement>("button")].find((b) => b.textContent?.trim() === label);
  if (!found) throw new Error(`Dialog button "${label}" not found`);
  return found;
}

beforeEach(() => {
  requests = [];
  vi.mocked(toast).mockReset();
  resetManagerChoice();
  setRoster(ONLINE_ROSTER);
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
  vi.unstubAllGlobals();
  setRoster(null);
  resetManagerChoice();
});

describe("implied_events Stop action in Integrations", () => {
  it("shows Stop only on the implied_events row and cancels cleanly without calling DELETE", async () => {
    const detail = uniqueDetail();
    vi.stubGlobal("fetch", vi.fn(async (url: string, init?: RequestInit) => {
      requests.push({ url, method: init?.method || "GET", manager: new Headers(init?.headers).get("X-Persona-Manager") });
      if (url.endsWith("/-/upgrades")) return ok({ auto: true });
      return ok(detail);
    }));

    act(() => root.render(<IntegrationDetail target={{ kind: "extension", id: detail.id, manager: "assistant" }} />));
    await flush();

    const networkRow = host.querySelector('[data-permission-key="network"]')!;
    const impliedRow = host.querySelector('[data-permission-key="implied_events"]')!;
    expect(stopButtonIn(networkRow)).toBeUndefined();
    const stopBtn = stopButtonIn(impliedRow);
    expect(stopBtn).toBeDefined();
    expect(stopBtn!.disabled).toBe(false);

    act(() => stopBtn!.click());
    await flush();

    const dialog = document.querySelector('[role="dialog"]')!;
    expect(dialog).not.toBeNull();
    expect(dialog.textContent).toContain(t("settings-extensions.permission_implied_events_stop_title", { name: detail.name }));
    expect(dialog.textContent).toContain(t("settings-extensions.permission_implied_events_stop_body"));

    act(() => dialogButton(dialog, t("common.cancel")).click());
    await flush();

    expect(document.querySelector('[role="dialog"]')).toBeNull();
    expect(requests.some((r) => r.method === "DELETE")).toBe(false);
    expect(host.querySelector('[data-permission-key="implied_events"]')).not.toBeNull();
  });

  it("revokes implied events on confirm, removes the row, keeps unsaved drafts, and shows an ok toast", async () => {
    let current = uniqueDetail({
      form: { fields: [{ name: "note", type: "string", title: "Note" }] },
      config: { note: "initial" },
    });
    vi.stubGlobal("fetch", vi.fn(async (url: string, init?: RequestInit) => {
      const method = init?.method || "GET";
      requests.push({ url, method, manager: new Headers(init?.headers).get("X-Persona-Manager") });
      if (url.endsWith("/-/upgrades")) return ok({ auto: true });
      if (method === "DELETE" && url.includes("/-/implied-events")) {
        current = { ...current, permissions: [NETWORK_PERMISSION] };
        return ok(current);
      }
      return ok(current);
    }));

    act(() => root.render(<IntegrationDetail target={{ kind: "extension", id: current.id, manager: "assistant" }} />));
    await flush();

    const input = host.querySelector<HTMLInputElement>("input")!;
    act(() => {
      const setter = Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!;
      setter.call(input, "unsaved draft");
      input.dispatchEvent(new Event("input", { bubbles: true }));
    });
    await flush();

    const stopBtn = stopButtonIn(host.querySelector('[data-permission-key="implied_events"]')!)!;
    act(() => stopBtn.click());
    await flush();

    const dialog = document.querySelector('[role="dialog"]')!;
    await act(async () => {
      dialogButton(dialog, t("settings-extensions.permission_implied_events_stop")).click();
    });
    await flush();

    expect(requests.find((r) => r.method === "DELETE")?.url).toBe(`/api/v1/extensions/${current.id}/-/implied-events?entry_lists=1&object_lists=1`);
    expect(document.querySelector('[role="dialog"]')).toBeNull();
    expect(host.querySelector('[data-permission-key="implied_events"]')).toBeNull();
    expect(host.querySelector('[data-permission-key="network"]')).not.toBeNull();
    expect(host.querySelector<HTMLInputElement>("input")?.value).toBe("unsaved draft");
    expect(vi.mocked(toast)).toHaveBeenCalledWith(t("settings-extensions.permission_implied_events_stopped"), "ok");
  });

  it.each([
    { status: 403, code: "forbidden", message: "read-only device" },
    { status: 500, code: "internal", message: "storage failed" },
  ])("shows an error toast and keeps the implied_events row on HTTP $status", async ({ status, code, message }) => {
    const detail = uniqueDetail();
    vi.stubGlobal("fetch", vi.fn(async (url: string, init?: RequestInit) => {
      const method = init?.method || "GET";
      requests.push({ url, method, manager: new Headers(init?.headers).get("X-Persona-Manager") });
      if (url.endsWith("/-/upgrades")) return ok({ auto: true });
      if (method === "DELETE" && url.includes("/-/implied-events")) return fail(status, code, message);
      return ok(detail);
    }));

    act(() => root.render(<IntegrationDetail target={{ kind: "extension", id: detail.id, manager: "assistant" }} />));
    await flush();

    const stopBtn = stopButtonIn(host.querySelector('[data-permission-key="implied_events"]')!)!;
    act(() => stopBtn.click());
    await flush();

    const dialog = document.querySelector('[role="dialog"]')!;
    await act(async () => {
      dialogButton(dialog, t("settings-extensions.permission_implied_events_stop")).click();
    });
    await flush();

    expect(host.querySelector('[data-permission-key="implied_events"]')).not.toBeNull();
    const expectedError = errorText(new ApiError(status, message, { code, error: message }));
    expect(vi.mocked(toast)).toHaveBeenCalledWith(
      t("settings-extensions.permission_implied_events_stop_failed", { error: expectedError }),
      "error",
    );
  });

  it("hides Stop when the extension is read_only and disables Stop when the manager is offline", async () => {
    const readOnlyDetail = uniqueDetail({ read_only: true, source: "hub.json" });
    vi.stubGlobal("fetch", vi.fn(async (url: string, init?: RequestInit) => {
      requests.push({ url, method: init?.method || "GET", manager: new Headers(init?.headers).get("X-Persona-Manager") });
      if (url.endsWith("/-/upgrades")) return ok({ auto: true });
      return ok(readOnlyDetail);
    }));

    act(() => root.render(<IntegrationDetail target={{ kind: "extension", id: readOnlyDetail.id, manager: "assistant" }} />));
    await flush();

    const readOnlyRow = host.querySelector('[data-permission-key="implied_events"]')!;
    expect(stopButtonIn(readOnlyRow)).toBeUndefined();

    act(() => root.unmount());
    root = createRoot(host);

    setRoster({
      default: "assistant",
      managers: [{ id: "assistant", name: "Default", builtin: true, online: false }],
    });
    const offlineDetail = uniqueDetail();
    vi.stubGlobal("fetch", vi.fn(async (url: string, init?: RequestInit) => {
      requests.push({ url, method: init?.method || "GET", manager: new Headers(init?.headers).get("X-Persona-Manager") });
      if (url.endsWith("/-/upgrades")) return ok({ auto: true });
      return ok(offlineDetail);
    }));

    act(() => root.render(<IntegrationDetail target={{ kind: "extension", id: offlineDetail.id, manager: "assistant" }} />));
    await flush();

    const offlineStop = stopButtonIn(host.querySelector('[data-permission-key="implied_events"]')!)!;
    expect(offlineStop).toBeDefined();
    expect(offlineStop.disabled).toBe(true);
    act(() => offlineStop.click());
    await flush();
    expect(document.querySelector('[role="dialog"]')).toBeNull();
  });

  it("renders and revokes implied_events inside unified IntegrationDetail (integrations_v2)", async () => {
    let current = uniqueDetail();
    vi.stubGlobal("fetch", vi.fn(async (url: string, init?: RequestInit) => {
      const method = init?.method || "GET";
      requests.push({ url, method, manager: new Headers(init?.headers).get("X-Persona-Manager") });
      if (url.endsWith("/-/upgrades")) return ok({ auto: true });
      if (method === "DELETE" && url.includes("/-/implied-events")) {
        current = { ...current, permissions: [NETWORK_PERMISSION] };
        return ok(current);
      }
      if (url.includes(`/extensions/${current.id}/-`)) return ok(current);
      return fail(404, "not_found", "not found");
    }));

    act(() => root.render(
      <IntegrationDetail
        target={{ kind: "extension", id: current.id, manager: "work" }}
      />,
    ));
    await flush();

    const aboutToggle = [...host.querySelectorAll<HTMLButtonElement>("button")]
      .find((b) => b.textContent?.includes(t("settings-integrations.about_and_permissions")))!;
    expect(aboutToggle).toBeDefined();
    act(() => aboutToggle.click());
    await flush();

    const networkRow = host.querySelector('[data-permission-key="network"]')!;
    const impliedRow = host.querySelector('[data-permission-key="implied_events"]')!;
    expect(stopButtonIn(networkRow)).toBeUndefined();
    const stopBtn = stopButtonIn(impliedRow)!;
    expect(stopBtn).toBeDefined();
    expect(stopBtn.disabled).toBe(false);

    act(() => stopBtn.click());
    await flush();

    const dialog = document.querySelector('[role="dialog"]')!;
    expect(dialog).not.toBeNull();
    await act(async () => {
      dialogButton(dialog, t("settings-extensions.permission_implied_events_stop")).click();
    });
    await flush();

    const del = requests.find((r) => r.method === "DELETE");
    expect(del).toMatchObject({
      url: `/api/v1/extensions/${current.id}/-/implied-events?entry_lists=1&object_lists=1`,
      method: "DELETE",
      manager: "work",
    });
    expect(host.querySelector('[data-permission-key="implied_events"]')).toBeNull();
    expect(host.querySelector('[data-permission-key="network"]')).not.toBeNull();
    expect(vi.mocked(toast)).toHaveBeenCalledWith(t("settings-extensions.permission_implied_events_stopped"), "ok");
  });

  it("disables dialog confirm and blocks DELETE when the manager goes offline after the dialog opens", async () => {
    const detail = uniqueDetail();
    vi.stubGlobal("fetch", vi.fn(async (url: string, init?: RequestInit) => {
      requests.push({ url, method: init?.method || "GET", manager: new Headers(init?.headers).get("X-Persona-Manager") });
      if (url.endsWith("/-/upgrades")) return ok({ auto: true });
      return ok(detail);
    }));

    act(() => root.render(<IntegrationDetail target={{ kind: "extension", id: detail.id, manager: "assistant" }} />));
    await flush();

    const stopBtn = stopButtonIn(host.querySelector('[data-permission-key="implied_events"]')!)!;
    act(() => stopBtn.click());
    await flush();

    const dialog = document.querySelector('[role="dialog"]')!;
    const confirmBtn = dialogButton(dialog, t("settings-extensions.permission_implied_events_stop"));
    expect(confirmBtn.disabled).toBe(false);

    act(() => {
      setRoster({
        default: "assistant",
        managers: [{ id: "assistant", name: "Default", builtin: true, online: false }],
      });
    });
    await flush();

    expect(confirmBtn.disabled).toBe(true);
    expect(dialogButton(dialog, t("common.cancel")).disabled).toBe(false);
    act(() => confirmBtn.click());
    await flush();

    expect(requests.some((r) => r.method === "DELETE")).toBe(false);
    expect(host.querySelector('[data-permission-key="implied_events"]')).not.toBeNull();
  });

  it("ignores duplicate confirm triggers while a DELETE request is already pending", async () => {
    let current = uniqueDetail();
    let resolveDelete!: (value: ReturnType<typeof ok>) => void;
    vi.stubGlobal("fetch", vi.fn(async (url: string, init?: RequestInit) => {
      const method = init?.method || "GET";
      requests.push({ url, method, manager: new Headers(init?.headers).get("X-Persona-Manager") });
      if (url.endsWith("/-/upgrades")) return ok({ auto: true });
      if (method === "DELETE" && url.includes("/-/implied-events")) {
        return await new Promise<ReturnType<typeof ok>>((resolve) => {
          resolveDelete = resolve;
        });
      }
      return ok(current);
    }));

    act(() => root.render(<IntegrationDetail target={{ kind: "extension", id: current.id, manager: "assistant" }} />));
    await flush();

    const stopBtn = stopButtonIn(host.querySelector('[data-permission-key="implied_events"]')!)!;
    act(() => stopBtn.click());
    await flush();

    const dialog = document.querySelector('[role="dialog"]')!;
    const confirmBtn = dialogButton(dialog, t("settings-extensions.permission_implied_events_stop"));
    act(() => {
      confirmBtn.click();
      confirmBtn.click();
    });
    await flush();

    expect(confirmBtn.disabled).toBe(true);
    expect(dialogButton(dialog, t("common.cancel")).disabled).toBe(true);
    act(() => confirmBtn.click());
    await flush();
    expect(requests.filter((r) => r.method === "DELETE")).toHaveLength(1);

    current = { ...current, permissions: [NETWORK_PERMISSION] };
    await act(async () => {
      resolveDelete(ok(current));
    });
    await flush();

    expect(requests.filter((r) => r.method === "DELETE")).toHaveLength(1);
    expect(document.querySelector('[role="dialog"]')).toBeNull();
    expect(host.querySelector('[data-permission-key="implied_events"]')).toBeNull();
    expect(vi.mocked(toast)).toHaveBeenCalledTimes(1);
    expect(vi.mocked(toast)).toHaveBeenCalledWith(t("settings-extensions.permission_implied_events_stopped"), "ok");
  });

  it.each([
    { status: 403, code: "forbidden", message: "read-only device" },
    { status: 500, code: "internal", message: "storage failed" },
  ])("shows an error toast and keeps implied_events in IntegrationDetail (integrations_v2) on HTTP $status", async ({ status, code, message }) => {
    const detail = uniqueDetail();
    vi.stubGlobal("fetch", vi.fn(async (url: string, init?: RequestInit) => {
      const method = init?.method || "GET";
      requests.push({ url, method, manager: new Headers(init?.headers).get("X-Persona-Manager") });
      if (url.endsWith("/-/upgrades")) return ok({ auto: true });
      if (method === "DELETE" && url.includes("/-/implied-events")) return fail(status, code, message);
      if (url.includes(`/extensions/${detail.id}/-`)) return ok(detail);
      return fail(404, "not_found", "not found");
    }));

    act(() => root.render(
      <IntegrationDetail
        target={{ kind: "extension", id: detail.id, manager: "work" }}
      />,
    ));
    await flush();

    const aboutToggle = [...host.querySelectorAll<HTMLButtonElement>("button")]
      .find((b) => b.textContent?.includes(t("settings-integrations.about_and_permissions")))!;
    expect(aboutToggle).toBeDefined();
    act(() => aboutToggle.click());
    await flush();

    const stopBtn = stopButtonIn(host.querySelector('[data-permission-key="implied_events"]')!)!;
    act(() => stopBtn.click());
    await flush();

    const dialog = document.querySelector('[role="dialog"]')!;
    await act(async () => {
      dialogButton(dialog, t("settings-extensions.permission_implied_events_stop")).click();
    });
    await flush();

    expect(requests.find((r) => r.method === "DELETE")).toMatchObject({
      url: `/api/v1/extensions/${detail.id}/-/implied-events?entry_lists=1&object_lists=1`,
      method: "DELETE",
      manager: "work",
    });
    expect(document.querySelector('[role="dialog"]')).toBeNull();
    expect(host.querySelector('[data-permission-key="implied_events"]')).not.toBeNull();
    const expectedError = errorText(new ApiError(status, message, { code, error: message }));
    expect(vi.mocked(toast)).toHaveBeenCalledWith(
      t("settings-extensions.permission_implied_events_stop_failed", { error: expectedError }),
      "error",
    );
  });
});
