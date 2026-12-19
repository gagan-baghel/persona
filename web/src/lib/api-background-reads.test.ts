// @vitest-environment jsdom
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { api, apiBlob, HubTimeoutError, setPairedToken, setToken } from "./api";
import { chooseManager, MANAGER_HEADER, pinManager, resetManagerChoice, setRosterDefault } from "./manager-choice";

const lane = "background" as const;
const prefix = "/api/v1";

function holdFetch() {
  let active = 0;
  let peak = 0;
  const calls: { path: string; init?: RequestInit; resolve: (response: Response) => void; reject: (error: unknown) => void }[] = [];
  const fetcher = vi.fn((url: string, init?: RequestInit) => {
    const path = url.slice(prefix.length);
    const counted = path.startsWith("/background/");
    if (counted) peak = Math.max(peak, ++active);
    return new Promise<Response>((resolve, reject) => {
      calls.push({ path, init, resolve, reject });
      init?.signal?.addEventListener("abort", () => reject(new DOMException("aborted", "AbortError")), { once: true });
    }).finally(() => {
      if (counted) active--;
    });
  });
  vi.stubGlobal("fetch", fetcher);
  return {
    calls,
    paths: () => calls.map(({ path }) => path),
    peak: () => peak,
    answer: (index: number) => calls[index]!.resolve(Response.json({ ok: true })),
  };
}

function fillSlots() {
  return [api("/background/first", { lane }), api("/background/second", { lane })] as const;
}

beforeEach(() => {
  localStorage.clear();
  resetManagerChoice();
  setToken("test-token");
});

afterEach(() => {
  vi.useRealTimers();
  vi.unstubAllEnvs();
  vi.unstubAllGlobals();
});

it("runs five background reads in FIFO order with two slots while interactive requests bypass the queue", async () => {
  const hub = holdFetch();
  const paths = [1, 2, 3, 4, 5].map((id) => `/background/${id}`);
  const reads = paths.map((path) => api(path, { lane }));
  expect(hub.paths()).toEqual(paths.slice(0, 2));

  const catchUp = api("/sessions/host/chat/items?after_seq=42");
  const send = api("/messages", { method: "POST", json: {}, lane });
  expect(hub.paths()).toEqual([...paths.slice(0, 2), "/sessions/host/chat/items?after_seq=42", "/messages"]);
  expect(hub.calls[3]!.init?.method).toBe("POST");
  expect(hub.calls[3]!.init).not.toHaveProperty("priority");
  hub.answer(2);
  hub.answer(3);
  await Promise.all([catchUp, send]);

  for (const [response, completed, started] of [[1, 1, 2], [0, 0, 3], [4, 2, 4]] as const) {
    hub.answer(response);
    await reads[completed];
    expect(hub.paths().at(-1)).toBe(paths[started]);
  }
  hub.answer(5);
  hub.answer(6);
  await Promise.all(reads);
  expect(hub.peak()).toBe(2);
});

it.each([true, false])("forwards native fetch priority for background and foreground reads (dedupe: %s)", async (dedupe) => {
  const fetcher = vi.fn(async (_url: string, _init?: RequestInit) => Response.json({ ok: true }));
  vi.stubGlobal("fetch", fetcher);
  const path = "/assistant/conversations/chat/topics";

  await Promise.all([
    api(path, { lane, dedupe }),
    api(path, { lane, dedupe, priority: "high" }),
    api(path, { dedupe }),
    api(path, { dedupe, priority: "high" }),
  ]);

  const fetchOptions = fetcher.mock.calls.map(([, init]) => init);
  expect(fetchOptions.map((init) => init?.priority)).toEqual(["low", "high", undefined, "high"]);
  expect(fetchOptions[2]).not.toHaveProperty("priority");
  for (const init of fetchOptions) expect(init).not.toHaveProperty("lane");
});

it("immediately removes an aborted queued read and starts the next read in order", async () => {
  const hub = holdFetch();
  const [first, second] = fillSlots();
  const controller = new AbortController();
  const cancelled = api("/background/cancelled", { lane, dedupe: false, signal: controller.signal }).catch((error: unknown) => error);
  const third = api("/background/third", { lane });
  const fourth = api("/background/fourth", { lane });

  controller.abort("view closed");
  expect(await cancelled).toBeInstanceOf(DOMException);
  expect(await cancelled).toHaveProperty("name", "AbortError");
  expect(hub.calls).toHaveLength(2);
  hub.answer(0);
  await first;
  expect(hub.paths().at(-1)).toBe("/background/third");
  hub.answer(2);
  await third;
  expect(hub.paths().at(-1)).toBe("/background/fourth");
  hub.answer(1);
  hub.answer(3);
  await Promise.all([second, fourth]);
  expect(hub.paths()).not.toContain("/background/cancelled");
});

it.each([true, false])("starts the full timeout at dequeue (dedupe: %s)", async (dedupe) => {
  vi.useFakeTimers();
  const hub = holdFetch();
  const [first, second] = fillSlots();
  const done = vi.fn();
  const delayed = api("/background/short", { lane, dedupe, timeout: 50 }).catch(done);

  await vi.advanceTimersByTimeAsync(500);
  expect(done).not.toHaveBeenCalled();
  expect(hub.calls).toHaveLength(2);
  hub.answer(0);
  await first;
  expect(hub.paths().at(-1)).toBe("/background/short");
  await vi.advanceTimersByTimeAsync(49);
  expect(done).not.toHaveBeenCalled();
  await vi.advanceTimersByTimeAsync(1);
  await delayed;
  expect(done).toHaveBeenCalledExactlyOnceWith(expect.any(HubTimeoutError));
  expect(hub.calls[2]!.init?.signal?.aborted).toBe(true);
  hub.answer(1);
  await second;
});

it("shares queued background reads while keeping a foreground read of the same URL independent", async () => {
  const hub = holdFetch();
  const [first, second] = fillSlots();
  const controller = new AbortController();
  const path = "/assistant/conversations/chat/topics";
  const cancelled = api(path, { lane, signal: controller.signal }).catch((error: unknown) => error);
  const remaining = api(path, { lane });
  const foreground = api(path);
  expect(hub.paths()).toEqual(["/background/first", "/background/second", path]);
  controller.abort();
  expect(await cancelled).toHaveProperty("name", "AbortError");
  hub.answer(2);
  await foreground;

  hub.answer(0);
  await first;
  expect(hub.paths()).toEqual(["/background/first", "/background/second", path, path]);
  hub.answer(3);
  await expect(remaining).resolves.toEqual({ ok: true });
  hub.answer(1);
  await second;
});

it("evicts a shared queued read when its last waiter aborts and honors dedupe: false", async () => {
  const hub = holdFetch();
  const [first, second] = fillSlots();
  const path = "/background/shared";
  const a = new AbortController();
  const b = new AbortController();
  const left = api(path, { lane, signal: a.signal }).catch((error: unknown) => error);
  const right = api(path, { lane, signal: b.signal }).catch((error: unknown) => error);
  a.abort();
  b.abort();
  for (const result of await Promise.all([left, right])) expect(result).toHaveProperty("name", "AbortError");

  const replacement = api(path, { lane });
  const independent = api(path, { lane, dedupe: false });
  hub.answer(0);
  hub.answer(1);
  await Promise.all([first, second]);
  expect(hub.paths()).toEqual(["/background/first", "/background/second", path, path]);
  hub.answer(2);
  hub.answer(3);
  await Promise.all([replacement, independent]);
});

it.each([true, false])("holds a slot through retries and releases it on final failure (dedupe: %s)", async (dedupe) => {
  vi.useFakeTimers();
  vi.stubEnv("MODE", "production");
  const hub = holdFetch();
  const path = "/background/retrying";
  const failed = api(path, { lane, dedupe }).catch((error: unknown) => error);
  const second = api("/background/second", { lane });
  const next = api("/background/next", { lane });

  for (const [attempt, backoff] of [[0, 300], [2, 1000]] as const) {
    hub.calls[attempt]!.reject(new TypeError("Failed to fetch"));
    await vi.advanceTimersByTimeAsync(backoff - 1);
    expect(hub.calls).toHaveLength(attempt === 0 ? 2 : 3);
    await vi.advanceTimersByTimeAsync(1);
    expect(hub.paths().at(-1)).toBe(path);
  }
  hub.calls[3]!.reject(new TypeError("Failed to fetch"));
  expect(await failed).toBeInstanceOf(TypeError);
  expect(hub.paths().at(-1)).toBe("/background/next");
  hub.answer(1);
  hub.answer(4);
  await Promise.all([second, next]);
});

it("shares the same slots with blobs and holds a slot until the body reader completes", async () => {
  const hub = holdFetch();
  let finishBody!: (body: Blob) => void;
  const body = new Promise<Blob>((resolve) => { finishBody = resolve; });
  const readBlob = vi.fn(() => body);
  const blob = apiBlob("/background/blob", { lane, readBlob });
  const second = api("/background/second", { lane });
  const next = api("/background/next", { lane });

  hub.answer(0);
  await vi.waitFor(() => expect(readBlob).toHaveBeenCalledOnce());
  expect(hub.paths()).toEqual(["/background/blob", "/background/second"]);
  const value = new Blob(["done"]);
  finishBody(value);
  await expect(blob).resolves.toBe(value);
  expect(hub.paths().at(-1)).toBe("/background/next");
  hub.answer(1);
  hub.answer(2);
  await Promise.all([second, next]);
});

it.each([
  ["login token", () => setToken("next-test-token")],
  ["same-token login", () => setPairedToken("test-token")],
  ["manager selection", () => chooseManager("test-manager")],
  ["default manager", () => setRosterDefault("test-default")],
  ["conversation routing", () => pinManager("/assistant/conversations/chat", "test-manager")],
] as const)("rejects stale queued reads before fetch after a change to %s", async (_label, change) => {
  const hub = holdFetch();
  const [first, second] = fillSlots();
  const path = "/assistant/conversations/chat/topics";
  const shared = api(path, { lane }).catch((error: unknown) => error);
  const unshared = api(path, { lane, dedupe: false }).catch((error: unknown) => error);
  const undo = change();
  try {
    const fresh = api(path, { lane });
    hub.answer(0);
    await first;
    for (const result of await Promise.all([shared, unshared])) expect(result).toHaveProperty("name", "AbortError");
    expect(hub.paths()).toEqual(["/background/first", "/background/second", path]);
    const headers = new Headers(hub.calls[2]!.init?.headers);
    if (_label === "conversation routing") expect(headers.get(MANAGER_HEADER)).toBe("test-manager");
    if (_label === "login token") expect(headers.get("Authorization")).toBe("Bearer next-test-token");
    hub.answer(1);
    hub.answer(2);
    await Promise.all([second, fresh]);
  } finally {
    if (typeof undo === "function") undo();
  }
});

it("uses the caller's auth context fence at dequeue", async () => {
  const hub = holdFetch();
  const [first, second] = fillSlots();
  const isAuthContextCurrent = vi.fn(() => true);
  const fenced = api("/background/fenced", { lane, isAuthContextCurrent }).catch((error: unknown) => error);
  isAuthContextCurrent.mockReturnValue(false);
  hub.answer(0);
  hub.answer(1);
  await Promise.all([first, second]);
  expect(await fenced).toHaveProperty("name", "AbortError");
  expect(hub.paths()).toEqual(["/background/first", "/background/second"]);
});
