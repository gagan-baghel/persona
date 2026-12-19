// @vitest-environment jsdom
import { afterEach, describe, expect, it, vi } from "vitest";
import {
  REWORK_ESCALATION_PATH,
  fetchReworkEscalation,
  saveReworkEscalation,
  type ReworkEscalationRequester,
} from "./rework-escalation-api";

const json = (body: unknown, status = 200) =>
  new Response(JSON.stringify(body), { status, headers: { "Content-Type": "application/json" } });

type FetchMock = ReturnType<typeof vi.fn<(input: RequestInfo | URL, init?: RequestInit) => Promise<Response>>>;

afterEach(() => {
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
});

describe("rework-escalation-api", () => {
  it("GETs the manager-scoped path and returns a non-empty document as-is", async () => {
    const doc = { enabled: true, ladders: { dev: ["retry", "next", "stay"] } };
    const fetchMock: FetchMock = vi.fn(async () => json(doc));
    vi.stubGlobal("fetch", fetchMock);

    await expect(fetchReworkEscalation()).resolves.toEqual(doc);
    const [url, init] = fetchMock.mock.calls[0];
    expect(String(url)).toContain(`/api/v1${REWORK_ESCALATION_PATH}`);
    expect(init?.method ?? "GET").toBe("GET");
  });

  it("maps an absent document (empty object or null) to null so parseConfig applies the off default", async () => {
    vi.stubGlobal("fetch", vi.fn(async () => json({})));
    await expect(fetchReworkEscalation()).resolves.toBeNull();

    vi.stubGlobal("fetch", vi.fn(async () => json(null)));
    await expect(fetchReworkEscalation()).resolves.toBeNull();
  });

  it("PUTs the wire JSON and returns the stored echo", async () => {
    const wire = { enabled: true, idle_failure: true, top_action: "retry_top", excluded_kinds: [], ladders: {} };
    const fetchMock: FetchMock = vi.fn(async () => json(wire));
    vi.stubGlobal("fetch", fetchMock);

    const saved = await saveReworkEscalation(wire);
    expect(saved).toEqual(wire);
    const [url, init] = fetchMock.mock.calls[0];
    expect(String(url)).toContain(`/api/v1${REWORK_ESCALATION_PATH}`);
    expect(init?.method).toBe("PUT");
    expect(init?.headers).toBeInstanceOf(Headers);
    expect(new Headers(init?.headers).get("Content-Type")).toContain("application/json");
    expect(JSON.parse(String(init?.body))).toEqual(wire);
  });

  it("uses an injected manager-scoped requester", async () => {
    const requester = vi.fn(async () => ({ enabled: false })) as unknown as ReworkEscalationRequester;
    await fetchReworkEscalation(undefined, requester);
    expect(requester).toHaveBeenCalledWith(REWORK_ESCALATION_PATH, { signal: undefined });

    const wire = { enabled: true };
    await saveReworkEscalation(wire, undefined, requester);
    expect(requester).toHaveBeenLastCalledWith(REWORK_ESCALATION_PATH, { method: "PUT", json: wire, signal: undefined });
  });
});
