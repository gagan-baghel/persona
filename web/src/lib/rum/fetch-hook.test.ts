import { describe, expect, it, vi } from "vitest";
import { hookFetch, type RequestHook } from "./fetch-hook";

const ORIGIN = "https://persona.example";

function harness(result: () => Promise<Response>) {
  const calls: { input: unknown; headers: Headers | undefined }[] = [];
  const original = vi.fn((input: RequestInfo | URL, init?: RequestInit) => {
    calls.push({ input, headers: init?.headers instanceof Headers ? init.headers : init?.headers ? new Headers(init.headers) : undefined });
    return result();
  });
  const scope = { fetch: original as unknown as typeof fetch };
  const seen: { method: string; path: string }[] = [];
  const ends: number[] = [];
  let give: RequestHook | null = { headers: { traceparent: "00-t-s-01", "X-Client-Request-Id": "s" }, end: (status) => ends.push(status) };
  const unhook = hookFetch(scope, {
    origin: ORIGIN,
    base: "/p",
    href: () => `${ORIGIN}/p/s/m/s`,
    now: () => 5,
    onRequest: (method, path) => {
      seen.push({ method, path });
      return give;
    },
  });
  return { scope, original, calls, seen, ends, unhook, setGive: (g: RequestHook | null) => (give = g) };
}

const settle = () => new Promise((r) => setTimeout(r, 0));

describe("the fetch wrapper", () => {
  it("adds an operation's headers to the page's own API requests and times them", async () => {
    const h = harness(async () => new Response("{}", { status: 202 }));
    await h.scope.fetch("/p/api/v1/sessions/m/s/messages", { method: "post", headers: new Headers({ "X-Persona-Op-Id": "op" }) });
    await settle();
    expect(h.seen).toEqual([{ method: "POST", path: "/sessions/m/s/messages" }]);
    expect(h.calls[0]!.headers!.get("traceparent")).toBe("00-t-s-01");
    expect(h.calls[0]!.headers!.get("X-Client-Request-Id")).toBe("s");
    expect(h.calls[0]!.headers!.get("X-Persona-Op-Id")).toBe("op");
    expect(h.ends).toEqual([202]);
  });

  it("never replaces a header the caller set", async () => {
    const h = harness(async () => new Response("{}"));
    await h.scope.fetch("/p/api/v1/x", { headers: { traceparent: "mine" } });
    expect(h.calls[0]!.headers!.get("traceparent")).toBe("mine");
  });

  it("leaves other origins, other paths and requests no operation takes as they are", async () => {
    const h = harness(async () => new Response("{}"));
    await h.scope.fetch("https://elsewhere.example/p/api/v1/x");
    await h.scope.fetch("/p/assets/app.js");
    expect(h.seen).toEqual([]);
    h.setGive(null);
    const init = { headers: { a: "b" } };
    await h.scope.fetch("/p/api/v1/x", init);
    expect(h.seen).toHaveLength(1);
    expect(h.original).toHaveBeenLastCalledWith("/p/api/v1/x", init);
  });

  it("tells a request that never got there from one that was aborted", async () => {
    const network = harness(() => Promise.reject(new TypeError("Failed to fetch")));
    await expect(network.scope.fetch("/p/api/v1/x")).rejects.toThrow("Failed to fetch");
    await settle();
    expect(network.ends).toEqual([0]);
    const aborted = harness(() => Promise.reject(new DOMException("aborted", "AbortError")));
    await expect(aborted.scope.fetch("/p/api/v1/x")).rejects.toThrow("aborted");
    await settle();
    expect(aborted.ends).toEqual([-1]);
  });

  it("puts the original back", () => {
    const h = harness(async () => new Response("{}"));
    h.unhook();
    expect(h.scope.fetch).toBe(h.original);
  });
});
