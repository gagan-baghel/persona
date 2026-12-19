// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { ScopedAssistantClient } from "../../lib/scoped-assistant-api";
import type { HubConnector } from "../../lib/connectors";
import type { MicrosoftConfig } from "./account-form";

const { toastMock, useScopedAssistantMock, listConnectorsMock, setConnectorMock } = vi.hoisted(() => ({
  toastMock: vi.fn(),
  useScopedAssistantMock: vi.fn(),
  listConnectorsMock: vi.fn(),
  setConnectorMock: vi.fn(),
}));

vi.mock("../../ui/atoms", async (original) => ({
  ...(await original<typeof import("../../ui/atoms")>()),
  toast: toastMock,
}));

vi.mock("../../lib/useScopedAssistant", async (original) => ({
  ...(await original<typeof import("../../lib/useScopedAssistant")>()),
  useScopedAssistant: useScopedAssistantMock,
}));

vi.mock("../../lib/connectors", async (original) => ({
  ...(await original<typeof import("../../lib/connectors")>()),
  listConnectors: listConnectorsMock,
  setConnector: setConnectorMock,
}));

vi.mock("../../features/external-sources/ExternalSourceSettingsEntry", () => ({
  ExternalSourceSettingsEntry: () => null,
}));

import { Mail, MailInboxSwitch, OutlookClient } from "./MailSettings";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

interface Deferred<T> {
  promise: Promise<T>;
  resolve: (value: T) => void;
  reject: (reason?: unknown) => void;
}

function deferred<T>(): Deferred<T> {
  let resolve!: (value: T) => void;
  let reject!: (reason?: unknown) => void;
  const promise = new Promise<T>((res, rej) => {
    resolve = res;
    reject = rej;
  });
  return { promise, resolve, reject };
}

function makeClient(managerId: string, requestImpl: ReturnType<typeof vi.fn>): ScopedAssistantClient {
  return {
    managerId,
    key: `owner:${managerId}`,
    adminUrl: (p) => p,
    settingsUrl: () => "/",
    read: vi.fn(),
    request: requestImpl as ScopedAssistantClient["request"],
    subscribe: () => () => {},
  };
}

const flush = async () => {
  for (let i = 0; i < 6; i++) {
    await act(async () => {
      await Promise.resolve();
    });
  }
};

const ID_A = "11111111-1111-1111-1111-111111111111";
const ID_B = "22222222-2222-2222-2222-222222222222";

let host: HTMLDivElement;
let root: Root;

beforeEach(() => {
  toastMock.mockReset();
  useScopedAssistantMock.mockReset();
  listConnectorsMock.mockReset();
  setConnectorMock.mockReset();
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
});

describe("MailSettings async fencing", () => {
  it("OutlookClient resets state on client switch, ignores stale read/save responses, and prevents duplicate PUTs", async () => {
    const reqA = vi.fn();
    const reqB = vi.fn();
    const clientA = makeClient("mgr-a", reqA);
    const clientB = makeClient("mgr-b", reqB);

    // 1. Out-of-order GET on client switch: mgr-a settles (rejects) after mgr-b loads.
    const getA = deferred<MicrosoftConfig>();
    const getB = deferred<MicrosoftConfig>();
    reqA.mockReturnValueOnce(getA.promise);
    reqB.mockReturnValueOnce(getB.promise);

    act(() => root.render(<OutlookClient client={clientA} />));
    await flush();

    act(() => root.render(<OutlookClient client={clientB} />));
    await flush();

    getB.resolve({ configured: true, client_id: ID_B, source: "app", redirect_uri: "https://b.test/cb" });
    await flush();
    expect(host.textContent).toContain(ID_B);

    getA.reject(new Error("mgr-a failed"));
    await flush();
    // mgr-a's late failure must NOT clobber mgr-b's loaded config.
    expect(host.textContent).toContain(ID_B);
    expect(host.textContent).not.toContain("mgr-a failed");

    // 2. Duplicate PUT guard + stale PUT after switching back to clientA.
    const getA2 = deferred<{ configured: boolean; redirect_uri: string }>();
    reqA.mockReturnValueOnce(getA2.promise);
    act(() => root.render(<OutlookClient client={clientA} />));
    await flush();
    // Switching client must immediately clear clientB's config before clientA resolves.
    expect(host.textContent).not.toContain(ID_B);

    getA2.resolve({ configured: false, redirect_uri: "https://a.test/cb" });
    await flush();

    const input = host.querySelector<HTMLInputElement>("input")!;
    act(() => {
      Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!.call(input, ID_A);
      input.dispatchEvent(new Event("input", { bubbles: true }));
    });

    const putA = deferred<{ configured: boolean; client_id: string; source: string; redirect_uri: string }>();
    reqA.mockReturnValueOnce(putA.promise);

    const form = host.querySelector("form")!;
    act(() => {
      form.requestSubmit();
      form.requestSubmit();
    });
    await flush();
    const putCalls = reqA.mock.calls.filter(([, init]) => init?.method === "PUT");
    expect(putCalls).toHaveLength(1);

    // Switch back to clientB while clientA's PUT is still in flight.
    const getB2 = deferred<{ configured: boolean; redirect_uri: string }>();
    reqB.mockReturnValueOnce(getB2.promise);
    act(() => root.render(<OutlookClient client={clientB} />));
    await flush();
    getB2.resolve({ configured: false, redirect_uri: "https://b.test/cb" });
    await flush();

    // Form input on clientB must not be disabled by clientA's stale busy flag.
    expect(host.querySelector<HTMLInputElement>("input")!.disabled).toBe(false);

    // Late resolution of clientA's PUT must NOT overwrite clientB's form or fire a toast.
    putA.resolve({ configured: true, client_id: ID_A, source: "app", redirect_uri: "https://a.test/cb" });
    await flush();
    expect(host.textContent).not.toContain(ID_A);
    expect(host.querySelector("form")).not.toBeNull();
    expect(toastMock).not.toHaveBeenCalled();
  });

  it("MailInboxSwitch resets busy on manager switch and ignores stale toggle settlements", async () => {
    const clientA = makeClient("mgr-a", vi.fn());
    const clientB = makeClient("mgr-b", vi.fn());
    const byManager: Record<string, ScopedAssistantClient> = { "mgr-a": clientA, "mgr-b": clientB };
    useScopedAssistantMock.mockImplementation((scope: { kind: string; managerId?: string }) => ({
      client: byManager[scope.managerId ?? "mgr-a"],
    }));

    const connA: HubConnector = { id: "mail", name: "Mail", status: "ok", manager: "mgr-a", inbox: false };
    const connB: HubConnector = { id: "mail", name: "Mail", status: "ok", manager: "mgr-b", inbox: true };
    listConnectorsMock.mockImplementation(async (_force: boolean, c: ScopedAssistantClient) =>
      c.managerId === "mgr-a" ? [connA] : [connB],
    );

    const toggleA = deferred<HubConnector>();
    const toggleB = deferred<HubConnector>();
    setConnectorMock.mockImplementation((_name: string, _patch: unknown, _mgr: string, c: ScopedAssistantClient) =>
      c.managerId === "mgr-a" ? toggleA.promise : toggleB.promise,
    );

    act(() => root.render(<MailInboxSwitch manager="mgr-a" />));
    await flush();

    const switchA = host.querySelector<HTMLButtonElement>('[role="switch"]')!;
    expect(switchA.disabled).toBe(false);
    act(() => switchA.click());
    await flush();
    expect(switchA.disabled).toBe(true);

    // Switch to mgr-b while mgr-a's toggle is still in flight.
    act(() => root.render(<MailInboxSwitch manager="mgr-b" />));
    await flush();

    const switchB = host.querySelector<HTMLButtonElement>('[role="switch"]')!;
    expect(switchB.disabled).toBe(false);

    // Start a toggle on mgr-b, then reject mgr-a's stale toggle.
    act(() => switchB.click());
    await flush();
    expect(switchB.disabled).toBe(true);

    toggleA.reject(new Error("mgr-a toggle boom"));
    await flush();
    // Stale mgr-a failure must NOT toast on mgr-b or clear mgr-b's active busy state.
    expect(toastMock).not.toHaveBeenCalled();
    expect(host.querySelector<HTMLButtonElement>('[role="switch"]')!.disabled).toBe(true);

    toggleB.resolve({ ...connB, inbox: false });
    await flush();
    expect(host.querySelector<HTMLButtonElement>('[role="switch"]')!.disabled).toBe(false);
  });

  it("AddMail fences Google config reads, prevents duplicate POSTs, and ignores stale save completions after close/reopen", async () => {
    const req = vi.fn();
    const client = makeClient("mgr-a", req);
    useScopedAssistantMock.mockReturnValue({ client });

    const googleCfg1 = deferred<{ configured: boolean }>();
    const googleCfg2 = deferred<{ configured: boolean }>();
    let googleCfgCount = 0;
    const post1 = deferred<unknown>();

    req.mockImplementation((path: string, init?: { method?: string }) => {
      if (path === "/mail/accounts" && !init?.method) {
        return Promise.resolve({ accounts: [] });
      }
      if (path === "/mail/oauth/google/config") {
        googleCfgCount++;
        return googleCfgCount === 1 ? googleCfg1.promise : googleCfg2.promise;
      }
      if (path === "/mail/accounts" && init?.method === "POST") {
        return post1.promise;
      }
      return Promise.resolve({});
    });

    const onAddOpenChange = vi.fn();
    act(() => root.render(<Mail manager="mgr-a" hideInboxSwitch hideExternalSources addOpen={true} onAddOpenChange={onAddOpenChange} />));
    await flush();

    // Fill Lark account form (Dialog renders in a portal on document.body) and submit twice rapidly.
    const inputs = document.body.querySelectorAll<HTMLInputElement>("input");
    const emailInput = inputs[0];
    const passInput = inputs[1];
    act(() => {
      Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!.call(emailInput, "user@example.com");
      emailInput.dispatchEvent(new Event("input", { bubbles: true }));
      Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!.call(passInput, "secret-pass");
      passInput.dispatchEvent(new Event("input", { bubbles: true }));
    });
    const form = document.body.querySelector("form")!;
    act(() => {
      form.requestSubmit();
      form.requestSubmit();
    });
    await flush();
    const posts = req.mock.calls.filter(([p, init]) => p === "/mail/accounts" && init?.method === "POST");
    expect(posts).toHaveLength(1);

    // Close and reopen the dialog while both googleCfg1 and post1 are still pending.
    act(() => root.render(<Mail manager="mgr-a" hideInboxSwitch hideExternalSources addOpen={false} onAddOpenChange={onAddOpenChange} />));
    await flush();
    act(() => root.render(<Mail manager="mgr-a" hideInboxSwitch hideExternalSources addOpen={true} onAddOpenChange={onAddOpenChange} />));
    await flush();

    // Newly reopened dialog must NOT be stuck busy from the prior attempt.
    expect(document.body.querySelectorAll<HTMLInputElement>("input")[0].disabled).toBe(false);

    // Resolve googleCfg2 (false => app-password mode), then stale googleCfg1 (true => phone mode).
    googleCfg2.resolve({ configured: false });
    await flush();
    googleCfg1.resolve({ configured: true });
    await flush();
    const gmailRadio = [...document.body.querySelectorAll<HTMLButtonElement>('[role="radio"]')].find((b) =>
      b.textContent?.toLowerCase().includes("gmail"),
    )!;
    act(() => gmailRadio.click());
    await flush();
    // Stale googleCfg1 must NOT flip Gmail back to phone-only mode; app-password input must stay visible.
    expect(document.body.querySelector('input[type="password"]')).not.toBeNull();

    // Resolve stale post1: must NOT call onAddOpenChange(false) or fire a stale "mail_added" toast.
    onAddOpenChange.mockClear();
    post1.resolve({});
    await flush();
    expect(onAddOpenChange).not.toHaveBeenCalled();
    expect(toastMock).not.toHaveBeenCalled();
  });

  it("MailAccounts suppresses stale delete toast and orphaned reload after unmount on manager switch", async () => {
    const reqA = vi.fn();
    const reqB = vi.fn();
    const clientA = makeClient("mgr-a", reqA);
    const clientB = makeClient("mgr-b", reqB);
    const byManager: Record<string, ScopedAssistantClient> = { "mgr-a": clientA, "mgr-b": clientB };
    useScopedAssistantMock.mockImplementation((scope: { kind: string; managerId?: string }) => ({
      client: byManager[scope.managerId ?? "mgr-a"],
    }));

    const delA = deferred<unknown>();
    reqA.mockImplementation((path: string, init?: { method?: string }) => {
      if (path === "/mail/accounts" && !init?.method) {
        return Promise.resolve({
          accounts: [{ id: "acc-1", email: "alice@example.com", provider: "imap", status: "ok" }],
        });
      }
      if (path === "/mail/accounts/acc-1" && init?.method === "DELETE") {
        return delA.promise;
      }
      return Promise.resolve({});
    });
    reqB.mockResolvedValue({ accounts: [] });

    act(() => root.render(<Mail manager="mgr-a" hideInboxSwitch hideExternalSources />));
    await flush();
    expect(host.textContent).toContain("alice@example.com");

    // Click trash button, then confirm delete.
    const trashBtn = host.querySelector<HTMLButtonElement>('button[aria-label*="alice@example.com"]')!;
    act(() => trashBtn.click());
    await flush();
    const confirmBtn = [...host.querySelectorAll<HTMLButtonElement>("button")].find((b) => b.className.includes("red") || b.textContent?.includes("删除") || b.textContent?.includes("Delete"))!;
    act(() => confirmBtn.click());
    await flush();
    expect(reqA.mock.calls.filter(([, init]) => init?.method === "DELETE")).toHaveLength(1);
    const getCountBeforeSwitch = reqA.mock.calls.filter(([p, init]) => p === "/mail/accounts" && !init?.method).length;

    // Switch manager (unmounts MailAccounts for mgr-a).
    act(() => root.render(<Mail manager="mgr-b" hideInboxSwitch hideExternalSources />));
    await flush();

    delA.resolve({});
    await flush();

    // Unmounted mgr-a delete must NOT toast on mgr-b or fire an orphaned GET /mail/accounts on reqA.
    expect(toastMock).not.toHaveBeenCalled();
    expect(reqA.mock.calls.filter(([p, init]) => p === "/mail/accounts" && !init?.method)).toHaveLength(getCountBeforeSwitch);
  });
});
