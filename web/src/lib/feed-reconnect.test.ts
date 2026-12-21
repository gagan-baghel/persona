import { expect, it, vi } from "vitest";
import { getFeedState } from "./feed";
import { credentialOwner } from "./api";

const handlers = vi.hoisted(() => new Map<string, (event: Record<string, unknown>) => void>());
vi.mock("./store", async (original) => ({
  ...await original<typeof import("./store")>(),
  onHubEvent: (type: string, handler: (event: Record<string, unknown>) => void) => handlers.set(type, handler),
}));

it("limits simultaneous conversation catch-ups across repeated reconnects", async () => {
  const ids = Array.from({ length: 12 }, (_, index) => `demo-${index}`);
  credentialOwner();
  Object.assign(getFeedState(), { feeds: Object.fromEntries(ids.map(id => [id, []])) });
  const reads: string[] = [];
  let pending = 0, peak = 0;
  let resume!: () => void;
  const gate = new Promise<void>(resolve => { resume = resolve; });
  vi.stubGlobal("fetch", async (url: string) => {
    reads.push(url);
    peak = Math.max(peak, ++pending);
    await gate;
    pending--;
    return Response.json({ items: [] });
  });
  try {
    handlers.get("hello")!({ resumed: true });
    expect(reads).toHaveLength(0);
    handlers.get("hello")!({});
    handlers.get("hello")!({});
    await vi.waitFor(() => expect(pending).toBeGreaterThan(0));
    resume();
    await vi.waitFor(() => expect(new Set(reads).size).toBe(ids.length));
    expect(peak).toBeLessThanOrEqual(4);
  } finally {
    resume();
    vi.unstubAllGlobals();
  }
});
