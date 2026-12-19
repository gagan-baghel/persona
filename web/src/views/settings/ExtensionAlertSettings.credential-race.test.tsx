// @vitest-environment jsdom
// Round-4 GPT verifier blocking finding (#23142): a stale Extension alerts row could issue its contribution PUT with
// the REPLACEMENT login's token when another tab wrote the new token to localStorage but this tab had not yet
// delivered the `storage` event. The component now captures the token + owner generation with the loaded rows,
// re-verifies both synchronously before the optimistic mutation/dispatch, and pins them onto the PUT via an explicit
// auth context. This regression drives the REAL component, the REAL lib/extension-alerts -> lib/extensions -> lib/api
// chain and a stubbed global fetch (a mocked `setAlertCategory` could not reveal the borrowed Authorization header).
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import fixture from "../../../../spec/fixtures/extension-notifications/categories.json";
import { setToken } from "../../lib/api";
import { toast } from "../../ui/atoms";
import type { ExtensionAlertCategory } from "../../lib/extension-notifications-wire";

const hub = vi.hoisted(() => ({
  features: ["extensions", "extension_notify_categories"] as string[],
  readOnlySession: false,
}));

// Drive the component's store selectors from the hoisted fixture hub, but keep every real store export (notably
// `onHubEvent`, which the extension slot graph registers at module scope) via importOriginal.
vi.mock("../../lib/store", async (importOriginal) => {
  const actual = await importOriginal<typeof import("../../lib/store")>();
  return {
    ...actual,
    getState: () => hub,
    hubHas: (features: string[], feature: string) => features.includes(feature),
    useStore: <T,>(select: (s: typeof hub) => T): T => select(hub),
  };
});
vi.mock("../../ui/atoms", async (original) => ({
  ...(await original<typeof import("../../ui/atoms")>()),
  toast: vi.fn(),
}));

import { ExtensionAlertSettings } from "./ExtensionAlertSettings";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const categories = fixture.cases[0].expected.categories.categories as unknown as ExtensionAlertCategory[];
const hydration = categories[1]; // health-reminders / hydration: enabled and disableable (the finding's stale row)

type Call = { method: string; url: string; authorization: string | null; body: unknown };
const calls: Call[] = [];
let fetchMock: ReturnType<typeof vi.fn>;

let host: HTMLDivElement;
let root: Root;
const flush = async (ticks = 10) => {
  for (let i = 0; i < ticks; i++) await act(async () => { await Promise.resolve(); });
};
const render = () => act(async () => root.render(<ExtensionAlertSettings />));
const switchNamed = (label: string) =>
  host.querySelector<HTMLButtonElement>(`[role="switch"][aria-label="${label}"]`);

beforeEach(() => {
  localStorage.clear();
  calls.length = 0;
  hub.features = ["extensions", "extension_notify_categories"];
  hub.readOnlySession = false;
  fetchMock = vi.fn(async (input: unknown, init?: RequestInit) => {
    const url = String(typeof input === "string" ? input : (input as Request)?.url ?? "");
    const method = init?.method ?? "GET";
    calls.push({
      method,
      url,
      authorization: new Headers(init?.headers).get("Authorization"),
      body: init?.body ? JSON.parse(String(init.body)) : undefined,
    });
    if (url.includes("/notification-categories")) {
      return new Response(JSON.stringify(fixture.cases[0].expected.categories), {
        status: 200,
        headers: { "Content-Type": "application/json" },
      });
    }
    // The contribution PUT answers a minimal detail; the component ignores it and keeps the optimistic row.
    return new Response(JSON.stringify({ id: hydration.extension }), {
      status: 200,
      headers: { "Content-Type": "application/json" },
    });
  });
  vi.stubGlobal("fetch", fetchMock);
  setToken("test-token-a");
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(async () => {
  act(() => root.unmount());
  host.remove();
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
  act(() => setToken(""));
  localStorage.clear();
  await flush(4);
});

describe("Extension alerts credential race (cross-tab token replacement before the storage event)", () => {
  it("does not dispatch the stale A-owned row's PUT after localStorage is replaced by token B", async () => {
    await render();
    await vi.waitFor(() => expect(switchNamed("Water reminders")).toBeTruthy());
    await flush();

    // The initial list read belongs to login A and carries A's token.
    const initialReads = calls.filter((c) => c.method === "GET" && c.url.includes("/notification-categories"));
    expect(initialReads).toHaveLength(1);
    expect(initialReads[0].authorization).toBe("Bearer test-token-a");
    expect(switchNamed("Water reminders")?.getAttribute("aria-checked")).toBe("true");

    // Model a completed cross-tab token A -> B replacement that this tab has NOT yet observed: write the new token
    // straight to localStorage (a same-document write fires no `storage` event) and do not call setToken or dispatch
    // the event. The render-time credential snapshot and credentialRef are still generation A.
    localStorage.setItem("persona.token", "test-token-b");

    // Click the stale A-owned health-reminders/hydration switch. Pre-fix this synchronously built the PUT with the
    // ambient token-b because toggle only compared the stale generation string after the await.
    const staleSwitch = switchNamed("Water reminders")!;
    await act(async () => { staleSwitch.click(); });
    await flush();

    // The blocking invariant: no contribution write left this tab at all, so the stale row cannot mutate login B.
    const puts = calls.filter((c) => c.method === "PUT");
    expect(puts).toHaveLength(0);
    expect(calls.some((c) => c.url.includes("/contributions/"))).toBe(false);
    expect(calls.some((c) => c.authorization === "Bearer test-token-b" && c.method === "PUT")).toBe(false);

    // The synchronous verification observed the direct storage replacement, retired the stale rows and started the
    // replacement generation's list read under token B (a GET, never a PUT).
    const rereads = calls.filter((c) => c.method === "GET" && c.url.includes("/notification-categories"));
    expect(rereads.length).toBeGreaterThanOrEqual(2);
    expect(rereads[rereads.length - 1].authorization).toBe("Bearer test-token-b");
  });

  it("pins the loaded token onto the contribution PUT while the credential is still current", async () => {
    await render();
    await vi.waitFor(() => expect(switchNamed("Water reminders")).toBeTruthy());
    await flush();

    const sw = switchNamed("Water reminders")!;
    await act(async () => { sw.click(); });

    // The PUT is dispatched synchronously by the click chain and carries the token captured with the rows (A),
    // pinned through the explicit auth context rather than re-read ambiguously.
    const puts = calls.filter((c) => c.method === "PUT");
    expect(puts).toHaveLength(1);
    expect(puts[0].url).toContain(
      "/api/v1/extensions/health-reminders/-/contributions/notification_categories/hydration",
    );
    expect(puts[0].authorization).toBe("Bearer test-token-a");
    expect(puts[0].body).toEqual({ enabled: false });

    await flush();
    // The optimistic flip settles to the persisted value and no failure toast path is taken.
    expect(switchNamed("Water reminders")?.getAttribute("aria-checked")).toBe("false");
  });

  it("drops a late HTTP 500 from the A login after a direct localStorage token swap, with no revert or toast", async () => {
    // Round-2 GPT verifier blocking finding (#23142): the pre-dispatch fence above closes the window where the
    // click itself happens after the swap, but the PUT can already be in flight under token A. The verifier's real
    // component + real api chain reproduced it: start the A PUT, write token B straight to localStorage before this
    // tab's `storage` event / any re-render, then answer HTTP 500. The old catch/finally fenced only against the
    // render-stale `credentialRef`, which still named generation A, so the retired failure reverted the row and
    // emitted one old-login failure toast into the replacement login. The catch/finally must re-run the LIVE
    // credential predicate (owner generation AND exact token) before any UI effect and drop the result entirely.
    await render();
    await vi.waitFor(() => expect(switchNamed("Water reminders")).toBeTruthy());
    await flush();
    const sw = switchNamed("Water reminders")!;
    expect(sw.getAttribute("aria-checked")).toBe("true"); // fixture hydration starts enabled

    vi.mocked(toast).mockClear();

    // Hold the contribution PUT open so the credential swap happens while it is in flight.
    let resolvePut: (response: Response) => void = () => {};
    const putResponse = new Promise<Response>((resolve) => {
      resolvePut = resolve;
    });
    fetchMock.mockImplementation(async (input: unknown, init?: RequestInit) => {
      const url = String(typeof input === "string" ? input : (input as Request)?.url ?? "");
      const method = init?.method ?? "GET";
      calls.push({
        method,
        url,
        authorization: new Headers(init?.headers).get("Authorization"),
        body: init?.body ? JSON.parse(String(init.body)) : undefined,
      });
      if (url.includes("/notification-categories")) {
        return new Response(JSON.stringify(fixture.cases[0].expected.categories), {
          status: 200,
          headers: { "Content-Type": "application/json" },
        });
      }
      if (method === "PUT" && url.includes("/contributions/")) {
        return putResponse;
      }
      return new Response(JSON.stringify({}), { status: 200, headers: { "Content-Type": "application/json" } });
    });

    // Click the A-owned row: optimistic flip to off and the pinned A PUT is dispatched.
    await act(async () => {
      sw.click();
    });
    const puts = calls.filter((c) => c.method === "PUT");
    expect(puts).toHaveLength(1);
    expect(puts[0].authorization).toBe("Bearer test-token-a");
    expect(sw.getAttribute("aria-checked")).toBe("false"); // optimistic before the answer

    // Model the cross-tab replacement this tab has not observed: a same-document localStorage write fires no
    // `storage` event, and we do not call setToken or dispatch the event, so the render snapshot / credentialRef
    // still name generation A at the moment the failure lands.
    localStorage.setItem("persona.token", "test-token-b");

    // The retired A login's PUT refuses with HTTP 500 (an ordinary failure, not 401/redirect, so api's own
    // isAuthContextCurrent fence is not consulted inside the client).
    await act(async () => {
      resolvePut(
        new Response(JSON.stringify({ error: "old-login failure" }), {
          status: 500,
          headers: { "Content-Type": "application/json" },
        }),
      );
      await Promise.resolve();
    });
    await flush(12);

    // The blocking invariant: the retired failure must produce NO failure toast in the replacement login.
    expect(toast).not.toHaveBeenCalled();

    // The live predicate observed the direct storage replacement, published generation B and drove the section to
    // reload under token B; the replacement list renders the server's own row state (hydration enabled), not the
    // old request's optimistic/reverted value, and the row is editable (the retired finally did not touch pending).
    await vi.waitFor(() => expect(switchNamed("Water reminders")).toBeTruthy());
    const replacementSwitch = switchNamed("Water reminders")!;
    expect(replacementSwitch.getAttribute("aria-checked")).toBe("true");
    expect(replacementSwitch.disabled).toBe(false);

    const rereads = calls.filter((c) => c.method === "GET" && c.url.includes("/notification-categories"));
    expect(rereads.length).toBeGreaterThanOrEqual(2);
    expect(rereads[rereads.length - 1].authorization).toBe("Bearer test-token-b");
  });
});
