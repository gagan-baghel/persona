// @vitest-environment jsdom
import { afterEach, expect, it, vi } from "vitest";
import { api } from "../../lib/api";
import { watchCalls } from "./urgent-calls";

const listeners = vi.hoisted(() => new Map<string, (msg: Record<string, unknown>) => void>());
vi.mock("../../lib/store", () => ({
  onHubEvent(type: string, listener: (msg: Record<string, unknown>) => void) {
    listeners.set(type, listener);
    return () => { listeners.delete(type); };
  },
}));
vi.mock("../../lib/feed", () => ({ conversationHeaders: () => undefined }));

afterEach(() => {
  listeners.clear();
  vi.unstubAllGlobals();
});

it("queues conversation call history and cancels queued event refreshes when the view stops", async () => {
  const history = "/api/v1/assistant/calls?conversation=chat";
  const held: ((response: Response) => void)[] = [];
  const fetcher = vi.fn((url: string) => url === history
    ? Promise.resolve(Response.json({ calls: [{ id: "one", state: "ended", created_at: "2026-11-16T08:00:00Z" }] }))
    : new Promise<Response>((resolve) => { held.push(resolve); }));
  vi.stubGlobal("fetch", fetcher);

  const first = api("/first", { lane: "background" });
  const second = api("/second", { lane: "background" });
  const receive = vi.fn();
  const stop = watchCalls("chat", receive);
  expect(fetcher.mock.calls.map(([url]) => url)).toEqual(["/api/v1/first", "/api/v1/second"]);

  held[0]!(Response.json({}));
  await first;
  await vi.waitFor(() => expect(receive).toHaveBeenCalledExactlyOnceWith([expect.objectContaining({ id: "call-one" })]));

  const third = api("/third", { lane: "background" });
  listeners.get("urgent_call")?.({ conversation: "chat" });
  listeners.get("hello")?.({ resumed: false });
  expect(fetcher.mock.calls.map(([url]) => url)).toEqual(["/api/v1/first", "/api/v1/second", history, "/api/v1/third"]);
  stop();
  held[1]!(Response.json({}));
  held[2]!(Response.json({}));
  await Promise.all([second, third]);
  expect(fetcher.mock.calls.filter(([url]) => url === history)).toHaveLength(1);
  expect(listeners.size).toBe(0);
});
