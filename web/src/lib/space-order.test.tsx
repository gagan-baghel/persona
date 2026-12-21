// @vitest-environment jsdom
import { act } from "react";
import { createRoot } from "react-dom/client";
import { afterEach, expect, it, vi } from "vitest";
import { api } from "./api";
import { openFirstScreenGate } from "./first-screen-gate";
import { useSpaceOrder } from "./space-order";
import type { PageRider } from "./session-list";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const handlers = new Map<string, (msg?: { space_order?: boolean }) => void>();
vi.mock("./api", () => ({ api: vi.fn() }));
vi.mock("./store", () => {
  const state = { features: ["sessions_space_order"] };
  return {
    getState: () => state,
    useStore: (select: (s: typeof state) => unknown) => select(state),
    onHubEvent: (event: string, fn: (msg?: { space_order?: boolean }) => void) => {
      handlers.set(event, fn);
      return () => handlers.delete(event);
    },
  };
});

// the Agents list: not loaded unless a test says so, so the order is read on its own
const agents = vi.hoisted(() => ({ paged: false, snapshot: { loaded: false, error: null as string | null, supported: null as boolean | null }, rider: undefined as PageRider | undefined }));
vi.mock("./runtime-list", () => ({
  supportsPagedAgents: () => agents.paged,
  runtimeAgents: { getSnapshot: () => agents.snapshot, setRider: (rider?: PageRider) => { agents.rider = rider; } },
}));

function Probe() {
  const order = useSpaceOrder(true);
  return order?.get("machine/space") ?? "local";
}

afterEach(() => { vi.useRealTimers(); });

it("folds early list events into one read and keeps later event timing", async () => {
  vi.useFakeTimers();
  vi.mocked(api).mockResolvedValue({ space_order: [{ machine_id: "machine", id: "space" }] });
  const host = document.createElement("div");
  const root = createRoot(host);
  const advance = (ms: number) => act(async () => { await vi.advanceTimersByTimeAsync(ms); });
  const hintOrder = () => handlers.get("sessions_list")?.({ space_order: true });
  const hello = () => handlers.get("hello")?.();
  try {
    act(() => root.render(<Probe />));
    hello();
    hintOrder();
    await advance(1_500);
    expect(api).not.toHaveBeenCalled();
    expect(host.textContent).toBe("local");

    openFirstScreenGate();
    await advance(0);
    expect(api).toHaveBeenCalledExactlyOnceWith("/sessions?agents_only=1&summary=1&limit=1&with_space_order=1");
    expect(host.textContent).toBe("0");

    hello();
    await advance(0);
    expect(api).toHaveBeenCalledTimes(2);
    hintOrder();
    await advance(0);
    expect(api).toHaveBeenCalledTimes(3);
    handlers.get("sessions_delta")?.();
    await advance(1_499);
    expect(api).toHaveBeenCalledTimes(3);
    await advance(1);
    expect(api).toHaveBeenCalledTimes(4);
  } finally {
    act(() => root.unmount());
  }
});

it("takes the order from the loaded Agents list's own reads after a list hint, and reads it alone otherwise", async () => {
  vi.useFakeTimers();
  vi.mocked(api).mockReset().mockResolvedValue({ space_order: [{ machine_id: "machine", id: "space" }] });
  const host = document.createElement("div");
  const root = createRoot(host);
  const advance = (ms: number) => act(async () => { await vi.advanceTimersByTimeAsync(ms); });
  const hint = (msg?: { space_order?: boolean }) => handlers.get("sessions_list")?.(msg);
  try {
    openFirstScreenGate();
    act(() => root.render(<Probe />));
    await advance(0);
    expect(api).toHaveBeenCalledTimes(1); // on start
    expect(agents.rider?.query()).toEqual({ with_space_order: "1" });

    agents.paged = true;
    agents.snapshot = { loaded: true, error: null, supported: true };
    hint({});
    await advance(3_000);
    expect(api).toHaveBeenCalledTimes(1);
    act(() => agents.rider?.take({ space_order: [{ machine_id: "machine", id: "other" }, { machine_id: "machine", id: "space" }] }));
    expect(host.textContent).toBe("1");

    hint({ space_order: true }); // only the order moved: the list's revision did not, so it does not read
    await advance(0);
    expect(api).toHaveBeenCalledTimes(2);

    agents.snapshot = { loaded: true, error: "offline", supported: true };
    hint({});
    await advance(1_500);
    expect(api).toHaveBeenCalledTimes(3);
  } finally {
    act(() => root.unmount());
    agents.paged = false;
    agents.snapshot = { loaded: false, error: null, supported: null };
  }
  expect(agents.rider).toBeUndefined();
});
