// The Changed files card's switch is the hub's (#23287): off until the hub says otherwise, off on a hub without it,
// never shown as saved when the hub did not keep it, and this browser's choice from before is carried over once.
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { ApiError } from "./api";
import { resetManagerChoice } from "./manager-choice";
import { getTurnChangesSetting, refreshTurnChangesSetting, resetTurnChangesSettingForTest, retryTurnChangesSetting, setTurnChangesShown, turnChangesShown } from "./turn-changes-shown";

const pushes = vi.hoisted(() => new Map<string, (msg: Record<string, unknown>) => void>());
vi.mock("./store", async (orig) => ({
  ...(await orig<typeof import("./store")>()),
  onHubEvent: (type: string, l: (msg: Record<string, unknown>) => void) => {
    pushes.set(type, l);
    return () => {};
  },
}));

const LEGACY = "persona.turnChanges";
let stored: Map<string, string>;
let sent: { method: string; body: unknown }[];

/** A hub that answers /agents/turn-changes/settings with answer(method, body) (status 200 unless it says). */
function hub(answer: (method: string, body: unknown) => { status?: number; body: unknown }) {
  vi.stubGlobal("fetch", vi.fn().mockImplementation((url: string, init?: RequestInit) => {
    if (!url.includes("/agents/turn-changes/settings")) return Promise.resolve(new Response("{}", { status: 200 }));
    const method = init?.method ?? "GET";
    const body = init?.body ? JSON.parse(String(init.body)) : undefined;
    sent.push({ method, body });
    const a = answer(method, body);
    return Promise.resolve(new Response(JSON.stringify(a.body), { status: a.status ?? 200 }));
  }));
}

beforeEach(() => {
  resetTurnChangesSettingForTest();
  stored = new Map();
  sent = [];
  vi.stubGlobal("localStorage", {
    getItem: (k: string) => (k === LEGACY ? stored.get(k) ?? null : "mock-token"),
    setItem: (k: string, v: string) => void stored.set(k, v),
    removeItem: (k: string) => void stored.delete(k),
  });
});

afterEach(() => {
  vi.unstubAllGlobals();
  resetTurnChangesSettingForTest();
  resetManagerChoice();
});

describe("the Changed files switch", () => {
  it("is off until the hub answers, then what the hub says", async () => {
    expect(turnChangesShown()).toBe(false);
    hub(() => ({ body: { shown: true, configured: true, can_write: true } }));
    await refreshTurnChangesSetting();
    expect(turnChangesShown()).toBe(true);
    expect(getTurnChangesSetting()).toMatchObject({ shown: true, canWrite: true, unsupported: false });
  });

  it("is off on a hub without it, and turning it on there does not pretend it was saved", async () => {
    hub(() => ({ status: 404, body: { error: "not found" } }));
    await refreshTurnChangesSetting();
    expect(getTurnChangesSetting()).toMatchObject({ shown: false, canWrite: false, unsupported: true });
    await setTurnChangesShown(true);
    expect(turnChangesShown()).toBe(false);
    expect(getTurnChangesSetting()).toMatchObject({ shown: false, unsupported: true, saving: false });
  });

  it("puts a save the hub refused back, says why, and Retry sends it again", async () => {
    let fail = true;
    hub((method, body) => method === "PUT" && fail
      ? { status: 503, body: { error: "busy" } }
      : { body: { shown: (body as { shown?: boolean } | undefined)?.shown ?? false, configured: method === "PUT", can_write: true } });
    await refreshTurnChangesSetting();
    await setTurnChangesShown(true);
    expect(turnChangesShown()).toBe(false);
    expect((getTurnChangesSetting().error as ApiError).status).toBe(503);
    fail = false;
    await retryTurnChangesSetting();
    expect(sent.at(-1)).toEqual({ method: "PUT", body: { shown: true } });
    expect(turnChangesShown()).toBe(true);
    expect(getTurnChangesSetting().error).toBeUndefined();
  });

  it("asks the hub nothing on a hello while nothing shows it", async () => {
    hub(() => ({ body: { shown: true, configured: true, can_write: true } }));
    pushes.get("hello")!({ type: "hello" });
    await Promise.resolve();
    expect(sent).toEqual([]);
    expect(turnChangesShown()).toBe(false);
  });
});

describe("this browser's choice from before", () => {
  it("is carried over once, only if nobody chose on the hub, then forgotten", async () => {
    stored.set(LEGACY, "1");
    hub((method, body) => method === "GET"
      ? { body: { shown: false, configured: false, can_write: true } }
      : { body: { shown: (body as { shown: boolean }).shown, configured: true, can_write: true } });
    await refreshTurnChangesSetting();
    expect(sent).toEqual([{ method: "GET", body: undefined }, { method: "PUT", body: { shown: true, only_if_unset: true } }]);
    expect(turnChangesShown()).toBe(true);
    expect(stored.has(LEGACY)).toBe(false);
    await refreshTurnChangesSetting();
    expect(sent.filter((s) => s.method === "PUT")).toHaveLength(1);
  });

  it("gives way to a choice already made on the hub", async () => {
    stored.set(LEGACY, "1");
    hub(() => ({ body: { shown: false, configured: true, can_write: true } }));
    await refreshTurnChangesSetting();
    expect(sent.map((s) => s.method)).toEqual(["GET"]);
    expect(turnChangesShown()).toBe(false);
    expect(stored.has(LEGACY)).toBe(false);
  });

  it("waits for a hub that can keep it", async () => {
    stored.set(LEGACY, "1");
    hub(() => ({ status: 404, body: { error: "not found" } }));
    await refreshTurnChangesSetting();
    expect(turnChangesShown()).toBe(false);
    expect(stored.get(LEGACY)).toBe("1");
  });

  it("is not carried over from a device that may only read", async () => {
    stored.set(LEGACY, "1");
    hub(() => ({ body: { shown: false, configured: false, can_write: false } }));
    await refreshTurnChangesSetting();
    expect(sent.map((s) => s.method)).toEqual(["GET"]);
    expect(turnChangesShown()).toBe(false);
  });
});
